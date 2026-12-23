package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestPushQueueOrderLimitAndWake 验证推送队列先进先出、满时拒绝且不阻塞、push 会唤醒消费者。
func TestPushQueueOrderLimitAndWake(t *testing.T) {
	// q 是容量为 2 的推送队列。
	q := newPushQueue(2)
	if /* ok 表示是否取到帧 */ _, ok := q.tryPop(); ok {
		t.Fatal("空队列不应取到帧")
	}
	// i 是写入的帧序号。
	for i := 0; i < 2; i++ {
		if !q.push(incomingFrame{data: []byte(fmt.Sprint(i))}) {
			t.Fatalf("第 %d 帧应写入成功", i)
		}
	}
	if q.push(incomingFrame{data: []byte("overflow")}) {
		t.Fatal("满队列应拒绝写入")
	}
	select {
	case <-q.ready():
	default:
		t.Fatal("写入后应有唤醒信号")
	}
	// i 是期望取出的帧序号。
	for i := 0; i < 2; i++ {
		// frame、ok 是取出的帧及是否取到。
		frame, ok := q.tryPop()
		if !ok || string(frame.data) != fmt.Sprint(i) {
			t.Fatalf("第 %d 次取出=%q,%v", i, frame.data, ok)
		}
	}
	if /* ok 表示是否取到帧 */ _, ok := q.tryPop(); ok {
		t.Fatal("取空后不应再取到帧")
	}
}

// TestReadPumpKeepsServingResponsesWhilePushesBacklog 验证业务端不消费推送时，读循环仍能读到请求响应。
// 旧实现在 128 帧缓冲满后阻塞读循环，心跳回包读不到会导致连接被判超时。
func TestReadPumpKeepsServingResponsesWhilePushesBacklog(t *testing.T) {
	// backlog 是服务端在响应前连续推送的帧数，超过旧缓冲容量。
	const backlog = 300
	// srv 先推送大量业务帧，再回应客户端请求。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// c、err 是服务端 WebSocket 连接及握手错误。
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		// ctx、cancel 限定服务端处理时长。
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		// data、err 是客户端请求帧及读取错误。
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		// req 是解析后的客户端请求。
		var req map[string]any
		_ = json.Unmarshal(data, &req)
		// headers 是请求头，用于回填 mid。
		headers, _ := req["headers"].(map[string]any)
		// i 是推送序号。
		for i := 0; i < backlog; i++ {
			// pushRaw 是一条业务推送。
			pushRaw, _ := json.Marshal(map[string]any{"lwp": "/push/test", "headers": map[string]any{"mid": fmt.Sprint("push-", i)}})
			if c.Write(ctx, websocket.MessageText, pushRaw) != nil {
				return
			}
		}
		// response 是对客户端请求的回包。
		response, _ := json.Marshal(map[string]any{"code": 200, "headers": map[string]any{"mid": headers["mid"]}})
		_ = c.Write(ctx, websocket.MessageText, response)
		<-ctx.Done()
	}))
	t.Cleanup(srv.Close)

	// conn 是未启动 ReceiveLoop 的客户端连接。
	conn := dialLocal(t, srv, Config{})
	// ctx、cancel 限定请求等待时长。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// err 是请求结果；读循环被推送堵住时会超时。
	if _, err := conn.request(ctx, "/!", map[string]any{}, nil, 2*time.Second); err != nil {
		t.Fatalf("推送积压时请求应仍能收到响应: %v", err)
	}
}

// TestReadPumpClosesOnPushOverflow 验证推送积压超过上限时读循环主动断开并给出明确原因。
func TestReadPumpClosesOnPushOverflow(t *testing.T) {
	// srv 持续推送直到连接关闭。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// c、err 是服务端 WebSocket 连接及握手错误。
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		// ctx、cancel 限定服务端推送时长。
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		// i 是推送序号。
		for i := 0; ; i++ {
			// pushRaw 是一条业务推送。
			pushRaw, _ := json.Marshal(map[string]any{"lwp": "/push/test", "headers": map[string]any{"mid": fmt.Sprint("push-", i)}})
			if c.Write(ctx, websocket.MessageText, pushRaw) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	// conn 是未启动 ReceiveLoop 的客户端连接。
	conn := dialLocal(t, srv, Config{})
	select {
	case <-conn.readDone:
	case <-time.After(4 * time.Second):
		t.Fatal("推送积压超过上限后读循环应结束")
	}
	// err 是读循环记录的结束原因。
	if err := conn.connectionReadError(); !errors.Is(err, errPushQueueOverflow) {
		t.Fatalf("读循环结束原因=%v，期望积压溢出", err)
	}
}

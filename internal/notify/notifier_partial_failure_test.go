package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNotifyEventContinuesAfterChannelFailure 验证同步发送时首个渠道失败不影响后续渠道，并向调用方返回错误。
func TestNotifyEventContinuesAfterChannelFailure(t *testing.T) {
	// s、cleanup 是通知测试数据库及释放函数。
	s, cleanup := newNotifyStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// order 按到达顺序记录被请求的渠道路径。
	var order []string
	// srv 对首个收到的渠道请求返回失败，其余成功。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, r.URL.Path)
		if len(order) == 1 {
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	// path 是当前写入渠道的唯一地址路径。
	for _, path := range []string{"/a", "/b"} {
		// result、err 是渠道写入结果及错误。
		result, err := s.DB.ExecContext(ctx, `INSERT INTO notification_channels (name,type,config,event_types,enabled,user_id) VALUES (?,'webhook',?,'',1,1)`, path, `{"webhook_url":"`+srv.URL+path+`"}`)
		if err != nil {
			t.Fatal(err)
		}
		// id 是新渠道主键。
		id, _ := result.LastInsertId()
		// bindErr 是账号与渠道的绑定错误。
		if _, bindErr := s.DB.ExecContext(ctx, `INSERT INTO message_notifications (cookie_id,channel_id,enabled) VALUES ('cid',?,1)`, id); bindErr != nil {
			t.Fatal(bindErr)
		}
	}
	// err 汇总失败渠道的发送错误。
	err := New("cid", s, nil).notifyEvent(ctx, NotificationEvent{AccountID: "cid", Type: EventAccountOffline, Title: "掉线"}, "")
	if err == nil || len(order) != 2 || order[0] == order[1] {
		t.Fatalf("应继续发送其余渠道并返回错误，order=%v err=%v", order, err)
	}
}

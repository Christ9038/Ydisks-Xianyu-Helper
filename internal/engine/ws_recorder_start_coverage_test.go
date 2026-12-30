package engine

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"xianyu-go/internal/db"
)

// TestWSRecorderStartCoversCleanupQueueFlushAndCancellation 验证记录器启动后的清理、批量刷盘和取消收束路径。
func TestWSRecorderStartCoversCleanupQueueFlushAndCancellation(t *testing.T) {
	// account、store 和 cleanup 提供带真实 SQLite 存储的测试账号生命周期。
	account, _, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// ctx 和 cancel 控制记录器 worker 的可回收生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	// recorder 是绑定测试账号的 WebSocket 诊断记录器。
	recorder := newWSRecorder(store, account.CookieID, slog.Default())
	if recorder == nil {
		t.Fatal("应构造 WebSocket 记录器")
	}
	recorder.start(ctx)
	recorder.start(ctx)
	// message 是触发满批次刷盘的诊断报文。
	message := db.WSMessage{CookieID: account.CookieID, Direction: "in", RawText: "raw", ParseStatus: "ok"}
	// i 表示为触发整批刷盘而填充的诊断报文序号。
	for i := 0; i < WSRecordBatchSize; i++ {
		recorder.queue <- message
	}
	// deadline 限制异步 worker 的数据库刷盘等待时间，避免测试在异常时悬挂。
	deadline := time.Now().Add(2 * time.Second)
	for {
		// count 保存当前账号已经持久化的诊断报文数量。
		var count int
		// err 表示查询异步刷盘结果时遇到的数据库错误。
		if err := store.DB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM ws_messages WHERE cookie_id=?", account.CookieID).Scan(&count); err != nil {
			t.Fatalf("查询诊断报文数量失败: %v", err)
		}
		if count >= WSRecordBatchSize {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("批量刷盘未完成，当前数量=%d", count)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if !recorder.waitContext(context.Background()) {
		t.Fatal("取消后记录器应退出")
	}
}

// TestWSRecorderCallbackTruncatesOversizedFrames 验证回调对超长诊断文本按上限截断，避免大帧撑爆诊断表。
func TestWSRecorderCallbackTruncatesOversizedFrames(t *testing.T) {
	// account、store 和 cleanup 提供带真实 SQLite 存储的测试账号生命周期。
	account, _, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// ctx、cancel 控制记录器 worker 生命周期。
	ctx, cancel := context.WithCancel(context.Background())
	// recorder 是绑定测试账号的诊断记录器。
	recorder := newWSRecorder(store, account.CookieID, slog.Default())
	recorder.start(ctx)
	// 退出时先取消上下文再等待 worker，避免顺序颠倒导致阻塞。
	defer func() {
		cancel()
		recorder.waitContext(context.Background())
	}()
	// callback 是待验证的非阻塞诊断回调。
	callback := recorder.callback()
	// rawText 构造超过上限且末尾含多字节字符的诊断原文。
	rawText := strings.Repeat("a", WSRecordMaxRawText+32) + "中"
	// parsedJSON 构造超过上限的诊断解析文本。
	parsedJSON := strings.Repeat("b", WSRecordMaxParsedJSON+32)
	callback("in", rawText, parsedJSON, "decrypted", "")

	// deadline 限制异步刷盘等待时间。
	deadline := time.Now().Add(2 * time.Second)
	for {
		// raw、parsed 保存落库后的诊断原文与解析文本。
		var raw, parsed string
		// err 表示读取诊断记录失败。
		err := store.DB.QueryRowContext(context.Background(), "SELECT raw_text, parsed_json FROM ws_messages WHERE cookie_id=?", account.CookieID).Scan(&raw, &parsed)
		if err == nil {
			if !strings.HasSuffix(raw, "...[truncated]") || len(raw) > WSRecordMaxRawText+len("...[truncated]") {
				t.Fatalf("raw_text 未按上限截断: len=%d", len(raw))
			}
			if !utf8.ValidString(raw) {
				t.Fatal("raw_text 截断后不是合法 UTF-8")
			}
			if !strings.HasSuffix(parsed, "...[truncated]") || len(parsed) > WSRecordMaxParsedJSON+len("...[truncated]") {
				t.Fatalf("parsed_json 未按上限截断: len=%d", len(parsed))
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("诊断记录未落库: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

package agentevent

import (
	"errors"
	"testing"
	"time"
)

// TestSignVerify 覆盖签名往返、篡改、错误密钥、坏时间戳和过期重放。
func TestSignVerify(t *testing.T) {
	// secret、body、now 是固定的测试密钥、报文与接收时刻。
	secret, body, now := "0123456789abcdef", []byte(`{"version":1}`), time.Unix(1_800_000_000, 0)
	// signature 是对测试报文生成的合法签名。
	signature := Sign(secret, now.Unix(), body)
	// cases 列出各输入组合及期望错误。
	cases := []struct {
		// name 是用例名称。
		name string
		// secret、timestamp、signature 是验签输入。
		secret, timestamp, signature string
		// body 是接收到的报文。
		body []byte
		// now 是接收时刻。
		now time.Time
		// want 是期望错误。
		want error
	}{
		{"ok", secret, "1800000000", signature, body, now, nil},
		{"tampered", secret, "1800000000", signature, []byte(`{}`), now, ErrBadSignature},
		{"wrong secret", "x123456789abcdef", "1800000000", signature, body, now, ErrBadSignature},
		{"empty secret", "", "1800000000", signature, body, now, ErrBadSignature},
		{"bad timestamp", secret, "abc", signature, body, now, ErrBadSignature},
		{"stale", secret, "1800000000", signature, body, now.Add(time.Hour), ErrStaleTimestamp},
		{"future", secret, "1800000000", signature, body, now.Add(-time.Hour), ErrStaleTimestamp},
	}
	// item 是当前验签用例。
	for _, item := range cases {
		// err 是本用例的验签结果。
		err := Verify(item.secret, item.timestamp, item.signature, item.body, item.now, DefaultTolerance)
		if !errors.Is(err, item.want) {
			t.Errorf("%s: got %v want %v", item.name, err, item.want)
		}
	}
}

// TestTypeFor 覆盖已登记与未知类别映射。
func TestTypeFor(t *testing.T) {
	// got 是本次调用的实际结果。
	if got := TypeFor(" chat_unanswered "); got != "chat.unanswered" {
		t.Fatalf("got %s", got)
	}
	// got 是退款通知类别映射出的事件类型。
	if got := TypeFor("order_refund"); got != "order.refund" {
		t.Fatalf("got %s", got)
	}
	// got 是本次调用的实际结果。
	if got := TypeFor("nope"); got != "system.other" {
		t.Fatalf("got %s", got)
	}
}

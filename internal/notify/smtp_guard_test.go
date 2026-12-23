package notify

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/netguard"
)

// TestSendGuardedSMTPRejectsInvalidPortAndLoopback 验证无效端口被拒绝，且开启公网限制后不能连接内网邮件服务器。
func TestSendGuardedSMTPRejectsInvalidPortAndLoopback(t *testing.T) {
	// testDialer 用于本次流程后续判断的testDialer
	testDialer := dialSMTP
	dialSMTP = netguard.DialConfiguredContext
	netguard.SetDefaultPublicOnly(true)
	t.Cleanup(func() { dialSMTP = testDialer; netguard.SetDefaultPublicOnly(false) })
	if // err 用于本次流程后续判断的err
	err := sendGuardedSMTP(context.Background(), "smtp.example.com:not-a-port", "smtp.example.com", nil, "a@example.com", "b@example.com", nil); err == nil || !strings.Contains(err.Error(), "端口无效") {
		t.Fatalf("invalid port must be rejected, got %v", err)
	}
	if // err 用于本次流程后续判断的err
	err := sendGuardedSMTP(context.Background(), "127.0.0.1:25", "127.0.0.1", nil, "a@example.com", "b@example.com", nil); err == nil || !strings.Contains(err.Error(), "目标地址不被允许") {
		t.Fatalf("loopback SMTP must be rejected, got %v", err)
	}
}

// TestSendGuardedSMTPRequiresAdvertisedSTARTTLS 封装TestSendGuardedSMTPRequiresAdvertisedSTARTTLS业务协调。
func TestSendGuardedSMTPRequiresAdvertisedSTARTTLS(t *testing.T) {
	// original 用于本次流程后续判断的original
	original := dialSMTP
	dialSMTP = func(context.Context, string, string, time.Duration) (net.Conn, error) {
		// client、server 用于本次流程后续判断的client、server
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			// reader 用于本次流程后续判断的reader
			reader := bufio.NewReader(server)
			_, _ = server.Write([]byte("220 smtp.example.test ESMTP\r\n"))
			_, _ = reader.ReadString('\n')
			_, _ = server.Write([]byte("250 smtp.example.test\r\n"))
		}()
		return client, nil
	}
	t.Cleanup(func() { dialSMTP = original })
	// err 用于本次流程后续判断的err
	err := sendGuardedSMTP(context.Background(), "smtp.example.test:587", "smtp.example.test", nil,
		"a@example.test", "b@example.test", nil, smtpTransportOptions{UseSTARTTLS: true})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("missing STARTTLS must fail, got %v", err)
	}
}

// Package agentevent 定义推送给外部 AI Agent 的结构化事件协议（v1）。
//
// 服务端通知器用它构造和签名事件，ydxianyu-cli 用它验签；本包只做编解码，
// 不发起网络请求、不读写数据库。事件只携带标识与固定摘要，不携带消息正文、
// 卡密、收货信息或任何平台凭证，Agent 需要详情时应凭访问令牌另行读取。
package agentevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	// ChannelType 是 Agent 事件通知渠道在数据库与接口中的类型编码。
	ChannelType = "agent_event"
	// Version 是事件报文的协议版本号。
	Version = 1
	// SignatureHeader 是携带 HMAC-SHA256 签名的请求头名称。
	SignatureHeader = "X-Ydxianyu-Signature"
	// TimestampHeader 是携带签名时刻 Unix 秒数的请求头名称，参与签名以限制重放。
	TimestampHeader = "X-Ydxianyu-Timestamp"
	// MinSecretLength 是签名密钥允许的最短字节数。
	MinSecretLength = 16
	// DefaultTolerance 是验签时默认接受的时钟偏差与投递延迟上限。
	DefaultTolerance = 5 * time.Minute
	// signaturePrefix 标识签名算法，便于将来在同一请求头升级算法。
	signaturePrefix = "sha256="
)

var (
	// ErrBadSignature 表示签名与报文、时间戳或密钥不匹配。
	ErrBadSignature = errors.New("事件签名校验失败")
	// ErrStaleTimestamp 表示签名时间超出允许窗口，可能是重放请求。
	ErrStaleTimestamp = errors.New("事件时间戳超出允许范围")
)

// Event 是一条推送给 Agent 的事件报文。
type Event struct {
	// Version 是协议版本。
	Version int `json:"version"`
	// EventID 是事件稳定标识；同一业务事实的重试投递保持一致，供接收端去重。
	EventID string `json:"event_id"`
	// Type 是点分事件类型，例如 order.paid_processed。
	Type string `json:"type"`
	// OccurredAt 是事件发生时间（RFC 3339，UTC）。
	OccurredAt string `json:"occurred_at"`
	// AccountID 是事件所属的闲鱼账号标识。
	AccountID string `json:"account_id"`
	// Level 是事件严重级别（info、warn、critical 等）。
	Level string `json:"level,omitempty"`
	// Summary 是固定的非敏感摘要，不含买家消息正文。
	Summary string `json:"summary,omitempty"`
	// Ref 是用于回查详情的业务标识，例如 order_id、chat_id、run_id。
	Ref map[string]string `json:"ref,omitempty"`
}

// types 将通知类别编码映射为对外稳定的事件类型。
var types = map[string]string{
	"manual_intervention_required":      "automation.needs_review",
	"automation_order_created":          "order.created_processed",
	"automation_order_paid":             "order.paid_processed",
	"automation_buyer_reviewed":         "order.reviewed_processed",
	"automation_review_missing_timeout": "order.review_request_processed",
	"delivery_result":                   "order.delivery_result",
	"manual_delivery_result":            "order.manual_delivery",
	"chat_message_received":             "chat.message_received",
	"chat_manual_requested":             "chat.manual_requested",
	"chat_unanswered":                   "chat.unanswered",
	"security_verification":             "account.risk_blocked",
	"token_renewal":                     "account.credential_expired",
	"account_offline":                   "account.offline",
	"account_recovered":                 "account.recovered",
	"account_disabled":                  "account.disabled",
	"violation_detected":                "account.violation_detected",
	"order_refund":                      "order.refund",
	"publish_batch_finished":            "publish_batch.finished",
	"system_error":                      "system.error",
}

// TypeFor 返回通知类别 category 对应的事件类型；未登记类别归为 system.other。
func TypeFor(category string) string {
	// eventType、known 保存映射结果与类别是否已登记。
	if eventType, known := types[strings.TrimSpace(category)]; known {
		return eventType
	}
	return "system.other"
}

// Sign 用 secret 对“时间戳.报文”计算签名，返回带算法前缀的请求头值。secret 不得写入日志。
func Sign(secret string, timestamp int64, body []byte) string {
	// mac 是以渠道密钥初始化的 HMAC-SHA256 状态。
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return signaturePrefix + hex.EncodeToString(mac.Sum(nil))
}

// Verify 校验请求头 timestampHeader、signatureHeader 与原始报文 body。
// now 是接收时刻，tolerance 是允许偏差；返回 ErrStaleTimestamp 或 ErrBadSignature。
func Verify(secret, timestampHeader, signatureHeader string, body []byte, now time.Time, tolerance time.Duration) error {
	// timestamp、parseErr 保存请求头中的签名秒数及其格式错误。
	timestamp, parseErr := strconv.ParseInt(strings.TrimSpace(timestampHeader), 10, 64)
	if parseErr != nil || secret == "" {
		return ErrBadSignature
	}
	// expected 是按同一密钥和原始报文重新计算的签名。
	expected := Sign(secret, timestamp, body)
	if !hmac.Equal([]byte(expected), []byte(strings.TrimSpace(signatureHeader))) {
		return ErrBadSignature
	}
	// age 是签名时刻与接收时刻的绝对偏差。
	age := now.Sub(time.Unix(timestamp, 0))
	if age > tolerance || age < -tolerance {
		return ErrStaleTimestamp
	}
	return nil
}

// Package egress 提供账号级出站代理能力：代理端点模型与校验、按端点缓存的隧道 Transport、
// 内存路由表以及供 Chromium 使用的本地无认证中继。
//
// 本包不读写数据库，也不决定哪个账号应该使用哪个代理；路由由上层应用服务通过 Registry.Replace 注入。
// 代理不可用时一律返回 ErrProxyUnavailable，绝不回落直连，避免多个账号暴露同一出口 IP。
package egress

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	// SchemeHTTP 表示明文 HTTP 代理（通过 CONNECT 建立隧道）。
	SchemeHTTP = "http"
	// SchemeHTTPS 表示与代理之间使用 TLS 的 HTTP 代理。
	SchemeHTTPS = "https"
	// SchemeSOCKS5 表示 SOCKS5 代理；目标域名始终交给代理解析，避免本机 DNS 泄露。
	SchemeSOCKS5 = "socks5"

	// maxCredentialLength 是 SOCKS5 用户名/密码认证（RFC 1929）单字段的长度上限。
	maxCredentialLength = 255
)

// Endpoint 描述一个可用的代理端点。Password 是敏感明文，只存在于内存，禁止序列化到 HTTP、日志或通知。
type Endpoint struct {
	// ID 是代理在数据库中的主键，仅用于日志关联与缓存失效。
	ID int64
	// Scheme 是代理协议，取值为 SchemeHTTP、SchemeHTTPS 或 SchemeSOCKS5。
	Scheme string
	// Host 是代理主机名或 IP 地址（不含端口）；允许回环和局域网地址，以便使用本机代理客户端。
	Host string
	// Port 是代理监听端口，范围 1-65535。
	Port int
	// Username 是可选的代理认证用户名。
	Username string
	// Password 是可选的代理认证密码，敏感信息。
	Password string
}

// Validate 校验端点字段；不会发起任何网络访问。
func (e Endpoint) Validate() error {
	switch e.Scheme {
	case SchemeHTTP, SchemeHTTPS, SchemeSOCKS5:
	default:
		return fmt.Errorf("不支持的代理协议 %q，仅支持 http、https、socks5", e.Scheme)
	}
	// host 是去空白后的主机名，用于拒绝空值和含路径、用户信息等非法字符的输入。
	host := strings.TrimSpace(e.Host)
	if host == "" || host != e.Host {
		return errors.New("代理主机不能为空且不能包含首尾空白")
	}
	if strings.ContainsAny(host, "/\\@?#[] \t\r\n") {
		return errors.New("代理主机包含非法字符")
	}
	if e.Port < 1 || e.Port > 65535 {
		return errors.New("代理端口必须在 1-65535 之间")
	}
	if len(e.Username) > maxCredentialLength || len(e.Password) > maxCredentialLength {
		return errors.New("代理用户名和密码长度不能超过 255 字节")
	}
	if e.Password != "" && e.Username == "" {
		return errors.New("设置代理密码时必须同时设置用户名")
	}
	return nil
}

// Address 返回 host:port 形式的代理地址，IPv6 字面量会自动加方括号。
func (e Endpoint) Address() string {
	return net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}

// HasCredentials 报告端点是否配置了认证信息。
func (e Endpoint) HasCredentials() bool {
	return e.Username != ""
}

// Fingerprint 返回端点全部连接参数（含密码）的不可逆摘要，用于缓存键与变更检测；摘要不暴露明文。
func (e Endpoint) Fingerprint() string {
	// sum 是协议、地址与凭证拼接后的 SHA-256 摘要；使用 NUL 分隔避免字段拼接歧义。
	sum := sha256.Sum256([]byte(strings.Join([]string{e.Scheme, e.Host, strconv.Itoa(e.Port), e.Username, e.Password}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// String 返回脱敏后的端点描述（不含用户名与密码），可安全写入日志和告警。
func (e Endpoint) String() string {
	return (&url.URL{Scheme: e.Scheme, Host: e.Address()}).String()
}

// GoString 避免 %#v 打印出密码。
func (e Endpoint) GoString() string {
	return "egress.Endpoint(" + e.String() + ")"
}

// Route 把一个本地账号映射到代理端点；Blocked 非空表示该账号的路由无法使用，出站必须失败而不是直连。
type Route struct {
	// AccountID 是本地账号主键，MTOP、WebSocket、续期和浏览器都按它查找代理。
	AccountID string
	// Endpoint 是该账号绑定的代理；Blocked 非空时可为零值。
	Endpoint Endpoint
	// Blocked 是账号被隔离的固定原因类别（不含凭证）；为空表示路由可用。
	Blocked string
}

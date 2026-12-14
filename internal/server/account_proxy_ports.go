package server

import (
	"context"

	"xianyu-go/internal/application/accountproxy"
)

// AccountProxiesPort 定义账号级 IP 代理 HTTP transport 消费的用例。
type AccountProxiesPort interface {
	List(ctx context.Context, userID int64) ([]accountproxy.Proxy, error)
	Create(ctx context.Context, input accountproxy.Input, accountIDs []string) (accountproxy.Proxy, accountproxy.ChangeResult, error)
	Update(ctx context.Context, proxyID int64, input accountproxy.Input) (accountproxy.Proxy, accountproxy.ChangeResult, error)
	Delete(ctx context.Context, userID, proxyID int64) error
	Assign(ctx context.Context, userID int64, accountIDs []string, proxyID *int64) (accountproxy.ChangeResult, error)
	Test(ctx context.Context, userID, proxyID int64) (accountproxy.Proxy, error)
}

// QRLoginProxyPort 是二维码服务的可选能力：让会话的全部平台请求经指定代理出站，代理故障时失败而不回落直连。
type QRLoginProxyPort interface {
	GenerateQRCodeViaProxy(ctx context.Context, userID, proxyID int64) (string, string, error)
}

// QRSessionProxyRegistrar 是扫码会话服务的可选能力：登记会话发起时所在的代理标签页（0 表示直连）。
type QRSessionProxyRegistrar interface {
	RegisterQRSessionProxy(sessionID string, proxyID int64) bool
}

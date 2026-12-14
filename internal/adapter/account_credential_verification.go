package adapter

import (
	"context"
	"errors"
	"net/http"

	accountapp "xianyu-go/internal/application/account"
	"xianyu-go/internal/xianyu/cookierefresh"
)

// CredentialVerificationStarter 定义创建人工安全验证会话的平台能力，由 qrlogin.Manager 实现。
// cookieHeader 与 snapshot 是账号当前凭证（snapshot 为 nil 表示没有完整快照），返回验证会话标识。
type CredentialVerificationStarter interface {
	// StartCredentialVerification 用账号当前凭证和平台验证地址创建验证会话。
	StartCredentialVerification(ctx context.Context, cookieHeader string, snapshot []cookierefresh.BrowserCookie, verificationURL string) (string, error)
}

// CredentialVerificationAdapter 实现 accountapp.CredentialVerificationPort：
// 读取账号最新凭证窄视图并创建验证会话。明文 Cookie 只在本次调用内存在，不进入日志或返回值。
type CredentialVerificationAdapter struct {
	// repository 提供凭证锁与平台凭证窄视图，不读取登录密码。
	repository accountapp.CredentialRepository
	// starter 是创建验证会话的平台能力。
	starter CredentialVerificationStarter
	// egress 返回账号绑定代理的 HTTP 客户端；为空或账号未绑定时验证会话直连。
	egress func(accountID string) (*http.Client, bool)
}

// credentialVerificationViaStarter 是支持经指定客户端出站的验证会话创建能力，由 qrlogin.Manager 实现。
type credentialVerificationViaStarter interface {
	// StartCredentialVerificationVia 与 StartCredentialVerification 相同，但验证会话的全部请求经 client 出站。
	StartCredentialVerificationVia(ctx context.Context, client *http.Client, cookieHeader string, snapshot []cookierefresh.BrowserCookie, verificationURL string) (string, error)
}

// WithEgress 返回带账号代理解析器的适配器副本；绑定了代理的账号验证会话必须经代理，不能回落直连。
func (a *CredentialVerificationAdapter) WithEgress(resolver func(accountID string) (*http.Client, bool)) *CredentialVerificationAdapter {
	// clone 是适配器副本，只替换代理解析器，不改动原实例。
	clone := *a
	clone.egress = resolver
	return &clone
}

// NewCredentialVerificationAdapter 构造适配器并校验全部必需依赖。
func NewCredentialVerificationAdapter(repository accountapp.CredentialRepository, starter CredentialVerificationStarter) (*CredentialVerificationAdapter, error) {
	if repository == nil {
		return nil, errors.New("凭证验证凭证 repository 未初始化")
	}
	if starter == nil {
		return nil, errors.New("凭证验证会话创建能力未初始化")
	}
	return &CredentialVerificationAdapter{repository: repository, starter: starter}, nil
}

// StartCredentialVerification 在凭证锁内读取账号最新凭证，释放锁后创建验证会话。
// 续期响应的新 Cookie 已由调度器保存，这里读取的就是包含它们的最新凭证；会话创建不发网络请求，锁外执行以遵守锁规则。
func (a *CredentialVerificationAdapter) StartCredentialVerification(ctx context.Context, accountID, verificationURL string) (string, error) {
	if a == nil || a.repository == nil || a.starter == nil {
		return "", errors.New("凭证验证适配器未初始化")
	}
	// unlock 保护凭证读取与并发写回之间的一致性；会话创建在锁外进行。
	unlock := a.repository.LockCredentials(accountID)
	// detail、loadErr 是账号当前凭证窄视图及读取错误。
	detail, loadErr := a.repository.LoadPlatformDetail(ctx, accountID)
	unlock()
	if loadErr != nil {
		return "", loadErr
	}
	if detail == nil {
		return "", accountapp.ErrNotFound
	}
	// snapshot、complete 是账号完整 Cookie 快照及其是否完整；不完整时传 nil 让会话改用扁平 Cookie。
	snapshot, complete := cookierefresh.SnapshotFromMetadataOK(detail.MetadataJSON)
	if !complete {
		snapshot = nil
	}
	if a.egress != nil {
		// proxied、bound 是账号绑定代理的客户端及其是否存在。
		if proxied, bound := a.egress(accountID); bound {
			// via、supported 是验证服务的“经代理出站”能力及其是否存在；账号已绑定代理而服务不支持时必须拒绝，不能直连。
			via, supported := a.starter.(credentialVerificationViaStarter)
			if !supported {
				return "", errors.New("账号绑定了代理，但验证服务不支持经代理出站，已拒绝以免暴露本机 IP")
			}
			return via.StartCredentialVerificationVia(ctx, proxied, detail.Value, snapshot, verificationURL)
		}
	}
	return a.starter.StartCredentialVerification(ctx, detail.Value, snapshot, verificationURL)
}

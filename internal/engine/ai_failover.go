// ai_failover.go 主模型连续失败计数、备用模型实时降级与周期性回切状态机。
// 系统设置三元组 ai_backup_url / ai_backup_model / ai_backup_api_key（密钥走
// system-setting 信封加密）全部配置后，主模型发生可计失败且未被买家新消息顶替时
// 当次立即降级到备用模型兜底返回，连续 3 次可计失败自动切换到备用稳态，之后每
// 30 分钟探测回切主模型；未配置备用时行为与默认单模型路径完全一致。

package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/llmclient"
)

// aiFailoverThreshold 是主模型连续可切换失败次数阈值，达到后切换到备用三元组。
const aiFailoverThreshold = 3

// aiFailoverRetryPrimaryInterval 是切换到备用模型后尝试回切主模型的最小间隔。
const aiFailoverRetryPrimaryInterval = 30 * time.Minute

// aiEndpoint 是一次 chat completion 调用的目标模型三元组。
type aiEndpoint = llmclient.Endpoint

// aiEndpointAvailable 判断备用/主端点三元组是否已完整配置。
func aiEndpointAvailable(e aiEndpoint) bool {
	return strings.TrimSpace(e.APIKey) != "" && strings.TrimSpace(e.BaseURL) != "" && strings.TrimSpace(e.Model) != ""
}

// aiFailoverState 保存主模型连续失败计数与备用切换状态；零值即可用。
// 引擎可能并发处理多个买家消息，互斥锁保护计数与切换位的一致性。
type aiFailoverState struct {
	mu sync.Mutex
	// consecutiveFailures 是主模型连续可切换失败次数，任一次主模型成功即清零。
	consecutiveFailures int
	// usingBackup 表示当前请求是否路由到备用三元组。
	usingBackup bool
	// lastPrimaryProbe 是备用模式下最近一次回切主模型探测的时刻。
	lastPrimaryProbe time.Time
}

// selectEndpoint 返回本次请求应使用的端点；probe 为 true 表示这是备用模式下
// 已满足 30 分钟间隔的主模型回切探测请求。备用配置被移除时立即回退主模型。
func (f *aiFailoverState) selectEndpoint(primary, backup aiEndpoint, now time.Time) (endpoint aiEndpoint, probe bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.usingBackup {
		return primary, false
	}
	if !aiEndpointAvailable(backup) {
		f.usingBackup = false
		return primary, false
	}
	if now.Sub(f.lastPrimaryProbe) >= aiFailoverRetryPrimaryInterval {
		f.lastPrimaryProbe = now
		return primary, true
	}
	return backup, false
}

// recordPrimarySuccess 记录主模型请求成功并清零失败计数；
// 回切探测成功时退出备用模式并返回 true，由调用方发送「已回切」告警。
func (f *aiFailoverState) recordPrimarySuccess(probe bool) (recovered bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consecutiveFailures = 0
	if probe && f.usingBackup {
		f.usingBackup = false
		return true
	}
	return false
}

// recordPrimaryFailure 记录一次主模型可切换失败；达到阈值且备用可用时
// 切换到备用模式并返回 true，由调用方发送切换告警。
func (f *aiFailoverState) recordPrimaryFailure(backup aiEndpoint, now time.Time) (switched bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consecutiveFailures++
	if !f.usingBackup && f.consecutiveFailures >= aiFailoverThreshold && aiEndpointAvailable(backup) {
		f.usingBackup = true
		f.lastPrimaryProbe = now
		return true
	}
	return false
}

// failoverCountableError 判断主模型调用错误是否计入连续失败并允许当次实时降级：
// 超时/网络错误（无 HTTP 状态）与 5xx 计入；429 与其余 4xx、主动取消不计入
// （限流和请求构造问题换备用无意义，且 429 重试即可恢复）。
func failoverCountableError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	// status 提取 OpenAI 或 Anthropic 协议返回的上游 HTTP 状态码；0 表示网络或超时错误。
	status := llmclient.StatusCode(err)
	if status == 0 {
		return true
	}
	return status >= 500
}

// backupEndpoint 读取系统设置的备用模型三元组；地址或模型未配置时不再读取密钥，
// 直接返回不可用端点（避免未配置备用时每条消息都产生一次敏感读取审计）。
func (a *AIReplierImpl) backupEndpoint(ctx context.Context) aiEndpoint {
	// baseURL 保存备用服务地址设置；未配置时按整体未配置处理。
	baseURL, err := a.store.Settings.Get(ctx, "ai_backup_url")
	if err != nil {
		a.logger.Warn("读取备用 AI 地址失败，备用模型按未配置处理", "err", err)
		return aiEndpoint{}
	}
	// model 保存备用模型名称设置。
	model, err := a.store.Settings.Get(ctx, "ai_backup_model")
	if err != nil {
		a.logger.Warn("读取备用 AI 模型失败，备用模型按未配置处理", "err", err)
		return aiEndpoint{}
	}
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(model) == "" {
		return aiEndpoint{}
	}
	// apiKey 保存备用密钥的受控读取结果；读取失败按未配置处理。
	apiKey, err := a.store.ReadSensitiveSettingForAccount(ctx, a.cookieID, "ai_backup_api_key", "settings.use", "ai_reply")
	if err != nil {
		a.logger.Warn("读取备用 AI 密钥失败，备用模型按未配置处理", "err", err)
		return aiEndpoint{}
	}
	// rawProtocol 是可选的备用协议设置；留空或读取失败时返回空协议，由调用方沿用主模型协议。
	rawProtocol, protocolErr := a.store.Settings.Get(ctx, "ai_backup_protocol")
	if protocolErr != nil {
		a.logger.Warn("读取备用 AI 协议失败，沿用主模型协议", "err", protocolErr)
		rawProtocol = ""
	}
	// protocol 是规范化后的备用协议；无法识别的值按未配置处理。
	protocol := ""
	if strings.TrimSpace(rawProtocol) != "" {
		if // normalized、normalizeErr 是规范化后的协议名与无法识别时的错误。
		normalized, normalizeErr := llmclient.NormalizeProtocol(rawProtocol); normalizeErr == nil {
			protocol = normalized
		} else {
			a.logger.Warn("备用 AI 协议无效，沿用主模型协议", "protocol", rawProtocol)
		}
	}
	return aiEndpoint{
		APIKey:   strings.TrimSpace(apiKey),
		BaseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Model:    strings.TrimSpace(model),
		Protocol: protocol,
	}
}

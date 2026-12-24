package engine

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"xianyu-go/internal/llmclient"
)

// completeWithFailover 装配主备模型端点并执行调用：记录主模型成败驱动 3 次切换/30 分钟回切状态机，
// 主模型发生可计失败且未被买家新消息顶替时，当次立即降级到备用模型兜底返回。
func (a *AIReplierImpl) completeWithFailover(ctx context.Context, m ChatMessage, aiCtx context.Context, aiCfg *globalAIConfig, httpClient *http.Client, req llmclient.Request) (llmclient.Result, error) {
	// primary 是主模型端点；backup 是可选备用端点。
	primary := llmclient.Endpoint{
		Protocol: aiCfg.Protocol, BaseURL: aiCfg.BaseURL, APIKey: aiCfg.APIKey, Model: aiCfg.Model, HTTPClient: httpClient,
	}
	// backup 保存从系统设置读取的备用模型端点三元组。
	backup := a.backupEndpoint(ctx)
	if aiEndpointAvailable(backup) {
		// backupClient、backupClientErr 为备用端点独立构造受限 HTTP 客户端，避免内网主地址与公网备地址共用校验。
		backupClient, backupClientErr := newAIHTTPClient(backup.BaseURL)
		if backupClientErr != nil {
			a.logger.WarnContext(ctx, "备用 AI API 地址无效，已禁用备用切换", "err", backupClientErr)
			backup = llmclient.Endpoint{}
		} else {
			backup.HTTPClient = backupClient
			if backup.Protocol == "" {
				// 未单独配置备用协议时沿用主模型协议，兼容只填写地址、模型与密钥的配置。
				backup.Protocol = primary.Protocol
			}
		}
	}
	// endpoint、probePrimary 是故障切换状态机选出的本次端点及备用模式下的主模型回切探测。
	endpoint, probePrimary := a.failover.selectEndpoint(primary, backup, time.Now())
	// completion、err 保存模型结果与调用错误；端点拒绝图片时 llmclient 已自动降级为纯文字重试一次。
	completion, err := llmclient.Complete(aiCtx, endpoint, requestForEndpointProtocol(req, endpoint.Protocol))
	// againstPrimary 表示本次调用直接请求了主模型（常态或回切探测）。
	againstPrimary := probePrimary || endpoint == primary
	a.recordPrimaryOutcome(ctx, err, againstPrimary, probePrimary, primary, backup)
	if err != nil && againstPrimary && failoverCountableError(err) && aiEndpointAvailable(backup) && !m.Turn.Superseded() {
		a.logger.WarnContext(ctx, "AI 主模型调用失败，本次立即降级到备用模型",
			"primary_model", primary.Model, "backup_model", backup.Model, "probe", probePrimary, "err", err)
		// backupCtx 为当次实时降级提供独立超时预算，避免主模型超时后连带耗尽备用调用时间。
		backupCtx, backupCancel := context.WithTimeout(m.Turn.Context(ctx), llmclient.RequestTimeout)
		completion, err = llmclient.Complete(backupCtx, backup, requestForEndpointProtocol(req, backup.Protocol))
		backupCancel()
	}
	return completion, err
}

// recordPrimaryOutcome 在主模型调用结束后记账：可计失败达到阈值切换备用并在装配告警回调时发 warn 告警一次，
// 回切探测成功恢复主端点并发 info 告警一次。仅 againstPrimary 为真时参与计数，不因未装配告警回调而阻断切换。
func (a *AIReplierImpl) recordPrimaryOutcome(ctx context.Context, err error, againstPrimary, probePrimary bool, primary, backup llmclient.Endpoint) {
	if !againstPrimary {
		return
	}
	if err != nil {
		if failoverCountableError(err) && a.failover.recordPrimaryFailure(backup, time.Now()) && a.alert != nil {
			a.alert(ctx, AlertLevelWarn, "AI 已切换到备用模型",
				fmt.Sprintf("主模型 %s 连续 %d 次请求失败（超时、网络错误或 5xx），已自动切换到备用模型 %s；之后每 %d 分钟探测一次主模型，恢复后自动切回。",
					primary.Model, aiFailoverThreshold, backup.Model, int(aiFailoverRetryPrimaryInterval/time.Minute)))
		}
		return
	}
	if a.failover.recordPrimarySuccess(probePrimary) && a.alert != nil {
		a.alert(ctx, AlertLevelInfo, "AI 已切回主模型", fmt.Sprintf("主模型 %s 探测成功，已恢复使用主模型。", primary.Model))
	}
}

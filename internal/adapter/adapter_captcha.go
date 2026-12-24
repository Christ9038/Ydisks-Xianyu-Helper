package adapter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/browser"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/logsafe"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// finishCaptchaRiskLog 更新滑块处理日志 logID 的结果；日志仓储未装配或写入失败都不影响验证流程。
func (a *Adapter) finishCaptchaRiskLog(ctx context.Context, logID int64, entry db.RiskControlLog) {
	if a.store != nil && a.store.RiskLogs != nil {
		_ = a.store.RiskLogs.Update(ctx, logID, entry)
	}
}

// OnTokenCaptchaVerification 处理 token 刷新触发的闲鱼滑块风控。
func (a *Adapter) OnTokenCaptchaVerification(ctx context.Context, cookieID, cookieStr, verificationURL, deviceID string) (*mtop.RefreshResult, bool) {
	// start 用于本次流程后续判断的开始
	start := time.Now()
	// logID 是本次滑块处理的日志编号，未能记录时为零。
	logID := a.startCaptchaRiskLog(ctx, cookieID, verificationURL)
	// showBrowser 用于本次流程后续判断的show浏览器
	showBrowser := false
	// metadataJSON 用于本次流程后续判断的metadataJSON
	metadataJSON := ""
	// loadedCookies 是验证开始时数据库中的 Cookie，写回前用于识别凭证是否已被其他流程替换。
	loadedCookies := cookieStr
	if a.store == nil || a.store.Cookies == nil {
		a.OnAccountEvent(ctx, cookieID, engine.EventSecurityVerification, engine.AlertLevelWarn,
			"token 风控验证无法保存", "账号存储未初始化，无法保存验证后的 Cookie。")
		return nil, false
	}

	if // d、err 用于本次流程后续判断的d、err
	d, err := a.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID); err == nil {
		loadedCookies = d.Value
		showBrowser = d.ShowBrowser
		metadataJSON = d.MetadataJSON
	}

	// provider 用于本次流程后续判断的provider
	provider := func(runCtx context.Context, currentCookies string) (string, bool, string, error) {
		if a.captchaReq == nil {
			return "", false, "", nil
		}
		// res、err 用于本次流程后续判断的res、err
		res, err := a.captchaReq.RequestFreshCaptchaURLContext(runCtx, currentCookies, deviceID)
		if err != nil || res == nil {
			return "", false, "", err
		}
		return res.VerificationURL, res.TokenOK, res.UpdatedCookies, nil
	}

	// newCookies 用于本次流程后续判断的newCookies
	newCookies := ""
	// captchaEngine 用于本次流程后续判断的captchaEngine
	captchaEngine := "playwright"
	// remoteHandled 用于本次流程后续判断的remoteHandled
	remoteHandled := false
	// captchaHeadless 用于本次流程后续判断的captchaHeadless
	captchaHeadless := browser.ResolveHeadless(showBrowser)
	// err 用于本次流程后续判断的err
	var err error
	if // remoteConfig 用于本次流程后续判断的remote配置
	remoteConfig := a.loadRemoteCaptchaConfig(ctx, cookieID); remoteConfig != nil {
		newCookies, remoteHandled, err = solveRemoteCaptcha(
			ctx, newRemoteCaptchaHTTPClient(), *remoteConfig,
			cookieID, verificationURL, cookieStr, deviceID, provider,
		)
		if remoteHandled {
			captchaEngine = "remote"
		} else if err != nil {
			a.logger.Warn("远程过滑块不可用，回退本机逻辑", "account", cookieID, "err", err)
			err = nil
		}
	}
	if !remoteHandled {
		// br、ok 用于本次流程后续判断的br、ok
		br, ok := a.browser.(browserTokenCaptchaRecoverer)
		if a.browser == nil || !ok {
			a.OnAccountEvent(ctx, cookieID, engine.EventSecurityVerification, engine.AlertLevelWarn,
				"token 风控验证无法自动处理", "远程服务不可用且浏览器自动化未启用，无法自动完成 token 滑块验证。")
			return nil, false
		}
		if // withEngine、ok 用于本次流程后续判断的withEngine、ok
		withEngine, ok := a.browser.(browserTokenCaptchaEngineRecoverer); ok {
			newCookies, captchaEngine, err = withEngine.TokenCaptchaRecoverWithEngine(
				ctx, cookieID, cookieStr, verificationURL, captchaHeadless, provider,
			)
		} else {
			newCookies, err = br.TokenCaptchaRecover(
				ctx, cookieID, cookieStr, verificationURL, captchaHeadless, provider,
			)
		}
	}
	if err != nil {
		// manualURL 用于本次流程后续判断的manualURL
		manualURL := browser.TokenCaptchaManualVerificationURL(err)
		if strings.TrimSpace(manualURL) == "" {
			manualURL = verificationURL
		}
		a.logger.Warn("token 风控滑块处理失败", "account", cookieID, "err", logsafe.Error(err), "verification_url", logsafe.URL(manualURL))
		a.finishCaptchaRiskLog(ctx, logID, db.RiskControlLog{
			ProcessingStatus: "failed",
			ProcessingResult: fmt.Sprintf("token 风控滑块处理失败，耗时: %.2f秒", time.Since(start).Seconds()),
			CaptchaEngine:    captchaEngine,
			ErrorMessage:     err.Error(),
			DurationMS:       time.Since(start).Milliseconds(),
		})
		a.OnAccountEvent(ctx, cookieID, engine.EventSecurityVerification, engine.AlertLevelWarn,
			"token 风控验证失败", err.Error())
		return nil, false
	}
	if strings.TrimSpace(newCookies) == "" {
		return nil, false
	}
	// cookieSnapshot 用于本次流程后续判断的登录凭证Snapshot
	var cookieSnapshot []cookierefresh.BrowserCookie
	// snapshotComplete 用于本次流程后续判断的snapshotComplete
	snapshotComplete := false
	if !remoteHandled {
		if // reader、ok 用于本次流程后续判断的reader、ok
		reader, ok := a.browser.(browserTokenCaptchaSnapshotReader); ok {
			// profileCookies、profileSnapshot、readErr 用于本次流程后续判断的profileCookies、profileSnapshot、readErr
			profileCookies, profileSnapshot, readErr := reader.TokenCaptchaCookieSnapshot(ctx, cookieID, captchaHeadless)
			if readErr != nil {
				a.logger.Warn("读取滑块验证后完整 Cookie Jar 失败，回退 Go 快照合并", "account", cookieID, "err", readErr)
			} else {
				cookieSnapshot = cookierefresh.NormalizeSnapshot(profileSnapshot)
				if cookieSnapshot == nil {
					cookieSnapshot = []cookierefresh.BrowserCookie{}
				}
				snapshotComplete = true
				newCookies = profileCookies
			}
		}
	}
	if !snapshotComplete {
		if // existing、complete 用于本次流程后续判断的existing、complete
		existing, complete := cookierefresh.SnapshotFromMetadataOK(metadataJSON); complete {
			cookieSnapshot = cookierefresh.ReconcileSnapshotWithCookieString(existing, newCookies)
			snapshotComplete = true
		}
	}
	// updatedMetadata 用于本次流程后续判断的updatedMetadata
	updatedMetadata := cookierefresh.MetadataWithoutSnapshot(metadataJSON)
	if snapshotComplete {
		updatedMetadata = cookierefresh.MetadataWithSnapshot(metadataJSON, cookieSnapshot)
	}
	// currentCookies、superseded、err 是验证期间被扫码登录等流程替换的最新 Cookie、是否放弃写入及保存失败原因。
	currentCookies, superseded, err := a.saveCaptchaCookies(ctx, cookieID, cookieStr, loadedCookies, newCookies, updatedMetadata)
	if err == nil && superseded {
		a.logger.Info("滑块验证期间登录凭证已更新，放弃旧会话的验证结果", "account", cookieID)
		a.finishCaptchaRiskLog(ctx, logID, db.RiskControlLog{
			ProcessingStatus: "success", ProcessingResult: "验证期间登录凭证已更新，沿用最新凭证",
			CaptchaEngine: captchaEngine, DurationMS: time.Since(start).Milliseconds(),
		})
		return &mtop.RefreshResult{UpdatedCookies: currentCookies, CredentialSuperseded: true}, true
	}
	if err != nil {
		a.logger.Warn("保存 token 风控恢复 Cookie 失败", "account", cookieID, "err", err)
		a.finishCaptchaRiskLog(ctx, logID, db.RiskControlLog{
			ProcessingStatus: "error",
			ProcessingResult: "滑块完成但保存 Cookie 失败",
			CaptchaEngine:    captchaEngine,
			ErrorMessage:     err.Error(),
			DurationMS:       time.Since(start).Milliseconds(),
		})
		return nil, false
	}
	if a.store.Tokens != nil {
		_ = a.store.Tokens.Clear(ctx, cookieID)
	}
	a.finishCaptchaRiskLog(ctx, logID, db.RiskControlLog{
		ProcessingStatus: "success",
		ProcessingResult: fmt.Sprintf("token 风控滑块验证成功（%s），已更新登录凭证，耗时: %.2f秒", captchaEngine, time.Since(start).Seconds()),
		CaptchaEngine:    captchaEngine,
		DurationMS:       time.Since(start).Milliseconds(),
	})
	a.OnAccountEvent(ctx, cookieID, engine.EventSecurityVerification, engine.AlertLevelInfo,
		"token 风控验证已自动恢复", "系统已完成验证并更新登录凭证。")
	return &mtop.RefreshResult{
		UpdatedCookies:         newCookies,
		CookieSnapshot:         cookieSnapshot,
		CookieSnapshotComplete: snapshotComplete,
		CookieStateChanged:     newCookies != cookieStr || snapshotComplete,
	}, true
}

// saveCaptchaCookies 在账号凭证锁内保存滑块验证后的 Cookie。requestCookies、loadedCookies 是验证开始时运行时与数据库的凭证；
// 数据库凭证已不是其中任何一个时说明验证期间完成了重新登录，返回最新 Cookie 与 superseded=true 且不写入。
func (a *Adapter) saveCaptchaCookies(ctx context.Context, cookieID, requestCookies, loadedCookies, newCookies, metadataJSON string) (string, bool, error) {
	// unlock 释放账号凭证锁；临界区内只有本地数据库读写。
	unlock := a.store.LockAccountCredentials(cookieID)
	defer unlock()
	// latest、err 是锁内重读的最新 Cookie 及读取失败原因。
	latest, err := a.store.Cookies.GetValue(ctx, cookieID)
	if err != nil {
		return "", false, err
	}
	if latest != requestCookies && latest != loadedCookies {
		return latest, true, nil
	}
	return "", false, a.store.Cookies.UpdateRenewalCookie(ctx, cookieID, newCookies, metadataJSON, time.Now().Unix())
}

// startCaptchaRiskLog 记录一次滑块处理开始并返回日志编号；日志不可用时返回零，不影响验证流程。
func (a *Adapter) startCaptchaRiskLog(ctx context.Context, cookieID, verificationURL string) int64 {
	// logID 用于本次流程后续判断的logID
	var logID int64
	if a.store != nil && a.store.RiskLogs != nil {
		if // id、err 用于本次流程后续判断的id、err
		id, err := a.store.RiskLogs.Add(ctx, db.RiskControlLog{
			CookieID:  cookieID,
			EventType: "slider_captcha",
			// 验证地址的查询参数带有一次性会话凭证，落库前只保留源站与路径。
			EventDescription: "触发场景: Token刷新, URL: " + logsafe.URL(verificationURL),
			ProcessingStatus: "processing",
		}); err == nil {
			logID = id
		} else {
			a.logger.Warn("记录风控日志失败", "account", cookieID, "err", err)
		}
	}
	return logID
}

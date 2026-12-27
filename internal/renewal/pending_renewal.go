package renewal

import (
	"context"
	"errors"
	"time"

	"xianyu-go/internal/db"
	apirenew "xianyu-go/internal/xianyu/renew"
)

// watchPendingAPIRenew 封装watchPendingAPIRenew业务协调。
func (s *Scheduler) watchPendingAPIRenew(ctx context.Context, batchID, cookieID string, result *apirenew.Result, initialCookieValue, initialCookieMetadata string) {
	if result == nil || !result.HasPending() || s.store == nil || s.store.Cookies == nil {
		return
	}
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		// waitCtx、waitCancel 用于本次流程后续判断的waitCtx、wait取消
		waitCtx, waitCancel := context.WithTimeout(ctx, 35*time.Second)
		// late、waitErr 用于本次流程后续判断的late、waitErr
		late, waitErr := result.AwaitPending(waitCtx)
		waitCancel()
		if late == nil {
			if waitErr != nil {
				s.logger.Warn("等待定时静默续期底层响应失败", "account", cookieID, "err", waitErr)
				s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: cookieID, Status: "failed", ErrorMessage: waitErr.Error(), RenewMethod: "auto_login_plugin"})
			}
			return
		}
		// opCtx、opCancel 用于本次流程后续判断的opCtx、op取消
		opCtx, opCancel := context.WithTimeout(ctx, 30*time.Second)
		defer opCancel()
		// finalErr 用于本次流程后续判断的finalErr
		var finalErr error
		// changed 用于本次流程后续判断的changed
		changed := func() bool {
			// unlock 用于本次流程后续判断的unlock
			unlock := s.store.LockAccountCredentials(cookieID)
			defer unlock()
			detail, getErr := s.store.Cookies.GetCookiePlatformRuntimeData(opCtx, cookieID) // detail 只包含迟到 Cookie 合并所需的 Cookie 与 metadata。
			if getErr != nil {
				// 窄查询已统一把账号不存在转换为 ErrNotFound。
				// 这里继续在凭证锁内终止本次迟到响应合并。
				// 记录错误并保留原有异步任务终态语义。
				s.logger.Warn("保存定时静默续期迟到 Cookie 前读取账号失败", "account", cookieID, "err", getErr)
				finalErr = getErr
				return false
			}
			if apirenew.ResponseCookiesConflict(initialCookieValue, initialCookieMetadata, detail.Value, detail.MetadataJSON, late) {
				finalErr = errors.New("并发凭证更新，已拒绝迟到续期响应")
				s.logger.Warn("保存定时静默续期迟到 Cookie 时检测到并发凭证冲突", "account", cookieID)
				return false
			}
			// newCookies、metadata、changed 用于本次流程后续判断的newCookies、metadata、changed
			newCookies, metadata, changed := apirenew.RebaseResponseCookies(detail.Value, detail.MetadataJSON, late)
			if !changed {
				if late.Success {
					s.markSessionRenewed(opCtx, cookieID)
				}
				return false
			}
			if // saveErr 用于本次流程后续判断的saveErr
			saveErr := s.store.Cookies.UpdateRenewalCookie(opCtx, cookieID, newCookies, metadata, time.Now().Unix()); saveErr != nil {
				s.logger.Warn("保存定时静默续期迟到 Cookie 失败", "account", cookieID, "err", saveErr)
				finalErr = saveErr
				return false
			}
			// 新凭证落库后才算续期成功，否则会带着失效凭证解除阻断。
			if late.Success {
				s.markSessionRenewed(opCtx, cookieID)
			}
			if s.store.Tokens != nil {
				_ = s.store.Tokens.Clear(opCtx, cookieID)
			}
			return true
		}()
		if changed {
			s.logger.Info("已异步接收定时静默续期迟到 Cookie", "account", cookieID)
			// Promise 已超时，Cookie Jar 更新不等于 reload；不得重启健康 WS
			// 或据此宣布登录恢复。后续请求从持久化 Jar 获取最新凭证。
		}
		if waitErr != nil {
			s.logger.Warn("定时静默续期底层响应失败，已保存响应 Cookie", "account", cookieID, "err", waitErr)
			finalErr = errors.Join(finalErr, waitErr)
		}
		// status 用于本次流程后续判断的状态
		status := "failed"
		// errorMessage 用于本次流程后续判断的错误消息
		errorMessage := ""
		if finalErr != nil {
			errorMessage = finalErr.Error()
		} else if late.Success {
			if changed {
				status = "cookie_updated"
			} else {
				status = "success"
			}
		} else {
			errorMessage = late.Message
		}
		// stepDetails 仅在迟到响应要求人工安全验证时写入标记，其余保持原有空值。
		stepDetails := ""
		if late.VerificationRequired {
			stepDetails = "verification_required=true"
		}
		s.addAPILog(opCtx, db.RenewalLog{
			BatchID: batchID, CookieID: cookieID, Status: status, Message: late.Message,
			ErrorMessage: errorMessage, UpdatedCookieNames: late.UpdatedCookieNames,
			ResponseContent: late.ResponseText, RenewMethod: late.RenewMethod,
			RequestCount: late.RequestCount, StepDetails: stepDetails,
		})
		s.noteVerificationRequired(cookieID, late)
	}()
}

// markSessionRenewed 记录账号续期成功的时间，供登录失效阻断解除；它不属于凭证内容，不会引起重启，失败只记录日志。
func (s *Scheduler) markSessionRenewed(ctx context.Context, accountID string) {
	// err 是写入错误。
	if err := s.store.Cookies.MarkSessionRenewed(ctx, accountID); err != nil {
		s.logger.Warn("记录续期成功时间失败", "account", accountID, "err", err)
	}
}

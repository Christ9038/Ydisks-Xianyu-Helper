package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	accountapp "xianyu-go/internal/application/account"
	"xianyu-go/internal/auth"
)

// qrLoginGenerateTimeout 用于本次流程后续判断的qr登录GenerateTimeout
const qrLoginGenerateTimeout = 2 * time.Minute

// mountQRLoginReal 扫码登录端点（纯 HTTP，不需要浏览器）。
func (s *Server) mountQRLoginReal(r chi.Router) {
	r.Post("/qr-login/generate", s.generateQRLogin)
	r.Get("/qr-login/check/{session_id}", s.checkQRLoginStatus)
	r.Get("/qr-login/status/{session_id}", s.checkQRLoginStatusAndPersist)
	r.Post("/qr-login/complete-verification/{session_id}", s.completeQRVerification)
}

// generateQRLogin 生成扫码登录二维码。
func (s *Server) generateQRLogin(w http.ResponseWriter, r *http.Request) {
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	s.cleanupQRLoginSessions()
	// 风控后的闲鱼匿名 token 接口偶尔会明显变慢。二维码生成需要连续完成
	// token、登录参数和二维码请求，不能沿用前端通用接口的短超时。
	// generateCtx、cancel 用于本次流程后续判断的generateCtx、cancel
	generateCtx, cancel := context.WithTimeout(r.Context(), qrLoginGenerateTimeout)
	defer cancel()
	// qrService 是通过显式平台依赖边界取得的二维码服务；为空时拒绝执行平台调用。
	qrService := s.qrLoginApplication()
	if qrService == nil {
		writeErr(w, http.StatusInternalServerError, "二维码服务未初始化")
		return
	}
	// proxyChoice 是请求体声明的代理标签页：nil 表示未声明（不改变账号代理绑定），0 表示直连，>0 表示指定代理。
	proxyChoice, choiceErr := decodeQRLoginProxyChoice(r)
	if choiceErr != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效")
		return
	}
	// sessionID、qrCodeURL、err 用于本次流程后续判断的会话ID、qrCodeURL、err
	var sessionID, qrCodeURL string
	// err 是 error 类型的待填充变量，由后续流程写入。
	var err error
	if proxyChoice != nil && *proxyChoice > 0 {
		// 代理标签页：二维码会话的全部平台请求必须经该代理，不能回落直连。
		proxyQR, supported := qrService.(QRLoginProxyPort)
		if !supported {
			writeErr(w, http.StatusServiceUnavailable, "当前二维码服务不支持代理登录")
			return
		}
		sessionID, qrCodeURL, err = proxyQR.GenerateQRCodeViaProxy(generateCtx, sess.UserID, *proxyChoice)
	} else {
		sessionID, qrCodeURL, err = qrService.GenerateQRCode(generateCtx)
	}
	if err != nil {
		// message 用于本次流程后续判断的消息
		message := "生成二维码失败: " + err.Error()
		switch {
		case errors.Is(err, context.Canceled):
			s.Logger.Info("二维码生成请求已取消")
			message = "二维码生成请求已取消，请重新获取"
		case errors.Is(err, context.DeadlineExceeded):
			s.Logger.Error("生成二维码超时", "err", err)
			message = "闲鱼二维码接口响应超时，请稍后重新获取"
		default:
			s.Logger.Error("生成二维码失败", "err", err)
		}
		writeErrCode(
			w,
			http.StatusBadGateway, "qr_login_generate_failed",
			message, "")
		return
	}
	// qrSessions 保存扫码会话所有权；平台二维码服务只负责平台会话本身。
	accountLogin := s.accountLoginApplication()
	if accountLogin == nil {
		writeErr(w, http.StatusInternalServerError, "扫码会话服务未初始化")
		return
	}
	accountLogin.RegisterQRSession(sessionID, sess.UserID, time.Now().UTC())
	if proxyChoice != nil {
		// 登记会话所在代理标签页，登录成功时在运行时启动前完成绑定。
		registrar, supported := accountLogin.(QRSessionProxyRegistrar)
		if !supported || !registrar.RegisterQRSessionProxy(sessionID, *proxyChoice) {
			// 无法登记代理选择时不能继续：否则账号会在无代理绑定的情况下创建并从本机 IP 出站。
			writeErr(w, http.StatusServiceUnavailable, "扫码会话不支持代理绑定")
			return
		}
	}
	writeJSON(w, http.StatusOK, qrLoginGenerateResponse{
		Success: true, SessionID: sessionID, QRCodeURL: qrCodeURL,
		// 生成成功响应只暴露会话标识和二维码地址。
		// 服务端仍然保留二维码会话所有权校验。
	})
}

// checkQRLoginStatus 检查扫码登录状态。
func (s *Server) checkQRLoginStatus(w http.ResponseWriter, r *http.Request) {
	// sessionID 用于本次流程后续判断的会话ID
	sessionID := chi.URLParam(r, "session_id")
	if sessionID == "" {
		writeErr(w, http.StatusBadRequest, "缺少 session_id")
		return
	}
	if !s.requireQRSessionOwner(w, r, sessionID) {
		return
	}
	// qrService 是已完成平台依赖校验的二维码服务。
	qrService := s.qrLoginApplication()
	if qrService == nil {
		writeErr(w, http.StatusInternalServerError, "二维码服务未初始化")
		return
	}
	// result 用于本次流程后续判断的结果
	result := publicQRStatus(qrService.GetSessionStatus(sessionID))
	writeJSON(w, http.StatusOK, result)
}

// checkQRLoginStatusAndPersist 兼容上游 /status 语义：扫码成功后由后端幂等保存账号。
func (s *Server) checkQRLoginStatusAndPersist(w http.ResponseWriter, r *http.Request) {
	// sessionID 用于本次流程后续判断的会话ID
	sessionID := chi.URLParam(r, "session_id")
	if sessionID == "" {
		writeErr(w, http.StatusBadRequest, "缺少 session_id")
		return
	}
	if !s.requireQRSessionOwner(w, r, sessionID) {
		return
	}
	// qrService 是已完成平台依赖校验的二维码服务。
	qrService := s.qrLoginApplication()
	if qrService == nil {
		writeErr(w, http.StatusInternalServerError, "二维码服务未初始化")
		return
	}
	// result 用于本次流程后续判断的结果
	result := cloneQRStatus(qrService.GetSessionStatus(sessionID))
	if qrStatus(result) != "success" {
		writeJSON(w, http.StatusOK, publicQRStatus(result))
		return
	}
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// persisted、err 用于本次流程后续判断的persisted、err
	persisted, err := s.accountLoginApplication().PersistQRLoginSuccess(r.Context(), sess.UserID, sessionID, result, "")
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("保存扫码登录结果失败", "session_id", sessionID, "err", err)
		}
		writeErrCode(
			w,
			http.StatusInternalServerError, "qr_login_persist_failed",
			"保存扫码登录结果失败: "+err.Error(), "")
		return
	}
	result["success"] = true
	result["account_id"] = persisted.AccountID
	result["is_new_account"] = persisted.IsNew
	writeJSON(w, http.StatusOK, publicQRStatus(result))
}

// completeQRVerification 用户完成风控验证后调用，提取真实 cookie 并入库。
func (s *Server) completeQRVerification(w http.ResponseWriter, r *http.Request) {
	// sessionID 用于本次流程后续判断的会话ID
	sessionID := chi.URLParam(r, "session_id")
	if sessionID == "" {
		writeErr(w, http.StatusBadRequest, "缺少 session_id")
		return
	}
	if !s.requireQRSessionOwner(w, r, sessionID) {
		return
	}
	// qrService 是已完成平台依赖校验的二维码服务。
	qrService := s.qrLoginApplication()
	if qrService == nil {
		writeErr(w, http.StatusInternalServerError, "二维码服务未初始化")
		return
	}
	// cookies、unb、err 用于本次流程后续判断的cookies、unb、err
	cookies, unb, err := qrService.CompleteVerification(r.Context(), sessionID)
	if err != nil {
		s.Logger.Error("验证完成处理失败", "err", err)
		writeErrCode(
			w,
			http.StatusBadGateway, "qr_verification_failed",
			err.Error(), "")
		return
	}
	// req 保存具名扫码验证完成请求。
	var req qrVerificationRequestDTO
	if r.Body != nil && r.ContentLength != 0 {
		if // err 用于本次流程后续判断的err
		err := decodeJSON(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
	}
	req.TargetAccountID = strings.TrimSpace(req.TargetAccountID)
	if req.TargetAccountID != "" && req.TargetAccountID != unb {
		writeErrDetails(
			w, http.StatusConflict,
			"qr_account_mismatch",
			"扫码账号与待重新授权账号不一致，已拒绝覆盖；请使用正确账号重新扫码",
			"", map[string]any{"scanned_account_id": unb})
		return
	}
	// resp 用于本次流程后续判断的resp
	resp := qrLoginVerificationResponse{
		Success: true, UNB: unb,
		// 验证完成响应保留平台账号标识，兼容旧客户端。
	}
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	if sess != nil {
		// result 用于本次流程后续判断的结果
		result := map[string]any{
			"status":  "success",
			"cookies": cookies,
			"unb":     unb,
		}
		if // current 用于本次流程后续判断的current
		current := qrService.GetSessionStatus(sessionID); current != nil {
			if // snapshot、ok 用于本次流程后续判断的snapshot、ok
			snapshot, ok := current["cookie_snapshot"]; ok {
				result["cookie_snapshot"] = snapshot
			}
		}
		// persisted、persistErr 用于本次流程后续判断的persisted、persistErr
		persisted, persistErr := s.accountLoginApplication().PersistQRLoginSuccess(r.Context(), sess.UserID, sessionID, result, req.TargetAccountID)
		if persistErr != nil {
			if s.Logger != nil {
				s.Logger.Warn("保存扫码验证结果失败", "session_id", sessionID, "err", persistErr)
			}
			writeErrCode(
				w, http.StatusInternalServerError, "qr_login_persist_failed",
				"保存扫码登录结果失败: "+persistErr.Error(), "")
			return
		}
		resp.AccountID = persisted.AccountID
		resp.IsNewAccount = persisted.IsNew
	}
	writeJSON(w, http.StatusOK, resp)
}

// requireQRSessionOwner 封装requireQR会话所有者业务协调。
func (s *Server) requireQRSessionOwner(w http.ResponseWriter, r *http.Request, sessionID string) bool {
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return false
	}
	// qrSessions 负责所有权、过期判断和幂等状态清理，HTTP 层不再持有可变会话表。
	accountLogin := s.accountLoginApplication()
	if accountLogin == nil {
		writeErr(w, http.StatusInternalServerError, "扫码会话服务未初始化")
		return false
	}
	// err 保存扫码会话所有权校验结果。
	if err := accountLogin.AuthorizeQRSession(sessionID, sess.UserID); err != nil {
		if errors.Is(err, accountapp.ErrQRLoginSessionNotFound) {
			// cleaner、cleanable 分别表示平台会话清理器及其接口是否可用。
			if qrService := s.qrLoginApplication(); qrService != nil {
				qrService.DeleteSession(sessionID)
			}
		}
		writeErr(w, http.StatusNotFound, "扫码会话不存在或已过期")
		return false
	}
	return true
}

// cleanupQRLoginSessions 封装cleanupQR登录Sessions业务协调。
func (s *Server) cleanupQRLoginSessions() {
	// qrSessions 提供应用层扫码会话过期清理能力。
	accountLogin := s.accountLoginApplication()
	if accountLogin == nil {
		return
	}
	// expired 保存应用层报告的过期扫码会话标识。
	expired := accountLogin.CleanupQRSessions(time.Now().UTC())
	// cleaner 是可选二维码平台会话清理 Port，仅用于释放已确认过期的远端会话。
	if cleaner := s.qrLoginApplication(); cleaner != nil {
		// id 表示当前遍历过程中的标识
		for _, id := range expired {
			cleaner.DeleteSession(id)
		}
	}
}

// cloneQRStatus 封装cloneQR状态业务协调。
func cloneQRStatus(src map[string]any) map[string]any {
	// dst 用于本次流程后续判断的dst
	dst := make(map[string]any, len(src))
	// k、v 表示当前遍历过程中的k、v
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// publicQRStatus 返回可暴露给浏览器的扫码状态。闲鱼 Cookie 只在服务端持久化，
// 永远不进入前端、浏览器日志或代理响应。
// publicQRStatus 封装publicQR状态业务协调。
func publicQRStatus(src map[string]any) qrLoginStatusResponse {
	// status 保存允许传输到浏览器的扫码状态；Cookie 和快照字段刻意不映射。
	status := qrLoginStatusResponse{Status: qrStatus(src)}
	// success 表示上游是否报告扫码流程成功；ok 表示字段类型确实为布尔值。
	if success, ok := src["success"].(bool); ok {
		status.Success = success
	}
	// message 保存上游返回的用户提示文本；ok 表示字段类型确实为字符串。
	if message, ok := src["message"].(string); ok {
		status.Message = message
	}
	// verificationScreenshot 保存风控页面截图兜底地址；ok 表示字段类型确实为字符串。
	if verificationScreenshot, ok := src["verification_screenshot"].(string); ok {
		status.VerificationScreenshot = verificationScreenshot
	}
	// faceQRURL 保存人脸风控二维码地址；ok 表示字段类型确实为字符串。
	if faceQRURL, ok := src["face_qr_url"].(string); ok {
		status.FaceQRURL = faceQRURL
	}
	// sessionID 保存扫码会话标识；ok 表示字段类型确实为字符串。
	if sessionID, ok := src["session_id"].(string); ok {
		status.SessionID = sessionID
	}
	// accountID 保存扫码成功后关联的本地账号标识；ok 表示字段类型确实为字符串。
	if accountID, ok := src["account_id"].(string); ok {
		status.AccountID = accountID
	}
	// isNew 表示是否新建本地账号；ok 表示字段类型确实为布尔值。
	if isNew, ok := src["is_new_account"].(bool); ok {
		status.IsNewAccount = isNew
	}
	return status
}

// qrStatus 封装qr状态业务协调。
func qrStatus(result map[string]any) string {
	// status 用于本次流程后续判断的状态
	status, _ := result["status"].(string)
	return status
}

// qrLoginGenerateRequest 是二维码生成的可选请求体。
type qrLoginGenerateRequest struct {
	// ProxyID 是扫码所在的代理标签页；0 表示直连，省略表示不改变账号现有代理绑定。
	ProxyID *int64 `json:"proxy_id"`
}

// decodeQRLoginProxyChoice 读取可选请求体中的代理选择；空请求体返回 nil，负数视为非法。
func decodeQRLoginProxyChoice(r *http.Request) (*int64, error) {
	if r.Body == nil || r.ContentLength == 0 {
		return nil, nil
	}
	// req 是 qrLoginGenerateRequest 类型的待填充变量，由后续流程写入。
	var req qrLoginGenerateRequest
	// err 保存其失败原因，非空表示 decodeJSON 调用失败。
	if err := decodeJSON(r, &req); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, err
	}
	if req.ProxyID != nil && *req.ProxyID < 0 {
		return nil, errors.New("proxy_id 无效")
	}
	return req.ProxyID, nil
}

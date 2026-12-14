package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/application/accountproxy"
	"xianyu-go/internal/auth"
)

// accountProxyCheckDTO 是代理最近一次连通性检测结果。
type accountProxyCheckDTO struct {
	// OK 表示最近一次检测是否成功。
	OK bool `json:"ok"`
	// IP 是检测到的出口 IP。
	IP string `json:"ip"`
	// LatencyMS 是检测耗时，单位毫秒。
	LatencyMS int `json:"latency_ms"`
	// Error 是失败原因，已脱敏。
	Error string `json:"error"`
	// CheckedAt 是检测时间 Unix 秒，0 表示从未检测。
	CheckedAt int64 `json:"checked_at"`
}

// accountProxyDTO 是代理响应 DTO；永远不含密码。
type accountProxyDTO struct {
	// ID 是代理标识。
	ID int64 `json:"id"`
	// Name 是代理名称，即标签页标题。
	Name string `json:"name"`
	// Scheme 是代理协议：http、https 或 socks5。
	Scheme string `json:"scheme"`
	// Host 是代理主机。
	Host string `json:"host"`
	// Port 是代理端口。
	Port int `json:"port"`
	// Username 是代理认证用户名。
	Username string `json:"username"`
	// HasPassword 表示是否已保存密码，不返回密码本身。
	HasPassword bool `json:"has_password"`
	// AccountCount 是绑定账号数。
	AccountCount int `json:"account_count"`
	// AccountIDs 是绑定到该代理的账号 ID。
	AccountIDs []string `json:"account_ids"`
	// LastCheck 是最近一次连通性检测结果。
	LastCheck accountProxyCheckDTO `json:"last_check"`
}

// accountProxyRequest 是代理更新请求 DTO。
type accountProxyRequest struct {
	// Name 是代理名称。
	Name string `json:"name"`
	// Scheme 是代理协议。
	Scheme string `json:"scheme"`
	// Host 是代理主机。
	Host string `json:"host"`
	// Port 是代理端口。
	Port int `json:"port"`
	// Username 是认证用户名。
	Username string `json:"username"`
	// Password 为空指针表示保持原密码。
	Password *string `json:"password"`
	// ClearPassword 为 true 时清空密码。
	ClearPassword bool `json:"clear_password"`
}

// accountProxyCreateRequest 是代理创建请求 DTO，可同时转入账号。
type accountProxyCreateRequest struct {
	accountProxyRequest
	// AccountIDs 是创建后立即转入的账号。
	AccountIDs []string `json:"account_ids"`
}

// accountProxyRestartFailureDTO 描述变更后重启失败的账号。
type accountProxyRestartFailureDTO struct {
	// AccountID 是重启失败的账号。
	AccountID string `json:"account_id"`
	// Message 是失败原因。
	Message string `json:"message"`
}

// accountProxyListResponse 是代理列表响应。
type accountProxyListResponse struct {
	// Success 表示查询成功。
	Success bool `json:"success"`
	// Data 是代理列表。
	Data []accountProxyDTO `json:"data"`
}

// accountProxyMutationResponse 是代理创建与更新响应。
type accountProxyMutationResponse struct {
	// Success 表示变更成功。
	Success bool `json:"success"`
	// Data 是变更后的代理。
	Data accountProxyDTO `json:"data"`
	// AffectedAccountIDs 是受影响的账号。
	AffectedAccountIDs []string `json:"affected_account_ids"`
	// RestartFailures 是重启失败的账号。
	RestartFailures []accountProxyRestartFailureDTO `json:"restart_failures"`
	// RoutesPending 为 true 表示变更已保存但出站路由刷新失败：受影响账号已暂停出站，后台会自动重试。
	RoutesPending bool `json:"routes_pending"`
}

// accountProxyDeleteResponse 是代理删除响应。
type accountProxyDeleteResponse struct {
	// Success 表示删除成功。
	Success bool `json:"success"`
}

// accountProxyTestResponse 是连通性测试响应。
type accountProxyTestResponse struct {
	// Success 表示请求已处理（检测失败也是成功响应，结果见 data.last_check）。
	Success bool `json:"success"`
	// Data 是带最新检测结果的代理。
	Data accountProxyDTO `json:"data"`
}

// accountProxyAssignmentRequest 是账号转移请求 DTO。
type accountProxyAssignmentRequest struct {
	// AccountIDs 是要转移的账号。
	AccountIDs []string `json:"account_ids"`
	// ProxyID 是目标代理，null 表示转回直连。
	ProxyID *int64 `json:"proxy_id"`
}

// accountProxyAssignmentResponse 是账号转移响应。
type accountProxyAssignmentResponse struct {
	// Success 表示转移已提交。
	Success bool `json:"success"`
	// AffectedAccountIDs 是实际变化的账号。
	AffectedAccountIDs []string `json:"affected_account_ids"`
	// RestartFailures 是重启失败的账号。
	RestartFailures []accountProxyRestartFailureDTO `json:"restart_failures"`
	// RoutesPending 为 true 表示变更已保存但出站路由刷新失败：受影响账号已暂停出站，后台会自动重试。
	RoutesPending bool `json:"routes_pending"`
}

// accountProxyDTOFrom 把应用层代理转换为响应 DTO。
func accountProxyDTOFrom(item accountproxy.Proxy) accountProxyDTO {
	// ids 是该代理绑定的账号 ID；为空时规整为空切片，保证响应是 [] 而不是 null。
	ids := item.AccountIDs
	if ids == nil {
		ids = []string{}
	}
	return accountProxyDTO{
		ID: item.ID, Name: item.Name, Scheme: item.Scheme, Host: item.Host, Port: item.Port, Username: item.Username,
		HasPassword: item.HasPassword, AccountCount: item.AccountCount, AccountIDs: ids,
		LastCheck: accountProxyCheckDTO{OK: item.LastCheck.OK, IP: item.LastCheck.IP, LatencyMS: item.LastCheck.LatencyMS, Error: item.LastCheck.Error, CheckedAt: item.LastCheckAt},
	}
}

// accountProxyChangeParts 把变更结果拆为响应字段，保证切片不为 null。
func accountProxyChangeParts(result accountproxy.ChangeResult) ([]string, []accountProxyRestartFailureDTO) {
	// affected 是实际变化的账号 ID；为空时规整为空切片，保证响应是 [] 而不是 null。
	affected := result.Affected
	if affected == nil {
		affected = []string{}
	}
	// failures 保存 make 的返回值。
	failures := make([]accountProxyRestartFailureDTO, 0, len(result.RestartFailures))
	// failure 是遍历 result.RestartFailures 时的当前元素，只在本次循环体内使用。
	for _, failure := range result.RestartFailures {
		failures = append(failures, accountProxyRestartFailureDTO{AccountID: failure.AccountID, Message: failure.Message})
	}
	return affected, failures
}

// writeAccountProxyError 把应用层稳定错误映射为 HTTP 状态；未知错误按内部错误处理且不回显细节。
func writeAccountProxyError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, accountproxy.ErrNotFound):
		writeErr(w, http.StatusNotFound, "代理或账号不存在")
	case errors.Is(err, accountproxy.ErrForbidden):
		writeErr(w, http.StatusForbidden, "无权操作该账号")
	case errors.Is(err, accountproxy.ErrInUse):
		writeErr(w, http.StatusConflict, "代理下仍有账号，请先转移")
	case errors.Is(err, accountproxy.ErrNameTaken):
		writeErr(w, http.StatusConflict, "代理名称已存在")
	case errors.Is(err, accountproxy.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, fallback, err)
	}
}

// accountProxiesOrFail 取得代理用例；未装配时写 503 并返回 false。
func (s *Server) accountProxiesOrFail(w http.ResponseWriter) (AccountProxiesPort, bool) {
	// port 保存 s.accountProxiesApplication 的返回值。
	port := s.accountProxiesApplication()
	if port == nil {
		writeErrCode(w, http.StatusServiceUnavailable, "account_proxy_unavailable", "账号代理功能未启用", "")
		return nil, false
	}
	return port, true
}

// parseAccountProxyID 解析路径中的代理标识。
func parseAccountProxyID(r *http.Request) (int64, error) {
	// id 保存 strconv.ParseInt 的返回值；err 保存其失败原因，非空表示 strconv.ParseInt 调用失败。
	id, err := strconv.ParseInt(strings.TrimSpace(chi.URLParam(r, "proxy_id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("代理标识无效")
	}
	return id, nil
}

// accountProxyInput 把请求 DTO 转换为应用层输入。
func accountProxyInput(userID int64, req accountProxyRequest) accountproxy.Input {
	return accountproxy.Input{UserID: userID, Name: req.Name, Scheme: req.Scheme, Host: req.Host, Port: req.Port, Username: req.Username, Password: req.Password, ClearPassword: req.ClearPassword}
}

// listAccountProxies 列出当前用户的代理及其绑定账号。
func (s *Server) listAccountProxies(w http.ResponseWriter, r *http.Request) {
	// ok、port 保存 s.accountProxiesOrFail 的返回值。
	port, ok := s.accountProxiesOrFail(w)
	if !ok {
		return
	}
	// session 保存 auth.SessionFromContext 的返回值。
	session := auth.SessionFromContext(r.Context())
	// items 保存 port.List 的返回值；err 保存其失败原因，非空表示 port.List 调用失败。
	items, err := port.List(r.Context(), session.UserID)
	if err != nil {
		writeAccountProxyError(w, r, err, "查询代理失败")
		return
	}
	// data 保存 make 的返回值。
	data := make([]accountProxyDTO, 0, len(items))
	// item 是遍历 items 时的当前元素，只在本次循环体内使用。
	for _, item := range items {
		data = append(data, accountProxyDTOFrom(item))
	}
	writeJSON(w, http.StatusOK, accountProxyListResponse{Success: true, Data: data})
}

// createAccountProxy 新建代理，并可同时转入账号。
func (s *Server) createAccountProxy(w http.ResponseWriter, r *http.Request) {
	// ok、port 保存 s.accountProxiesOrFail 的返回值。
	port, ok := s.accountProxiesOrFail(w)
	if !ok {
		return
	}
	// session 保存 auth.SessionFromContext 的返回值。
	session := auth.SessionFromContext(r.Context())
	// req 是 accountProxyCreateRequest 类型的待填充变量，由后续流程写入。
	var req accountProxyCreateRequest
	// err 保存其失败原因，非空表示 decodeJSON 调用失败。
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效")
		return
	}
	// item、result 保存 port.Create 的返回值；err 保存其失败原因，非空表示 port.Create 调用失败。
	item, result, err := port.Create(r.Context(), accountProxyInput(session.UserID, req.accountProxyRequest), req.AccountIDs)
	if err != nil {
		writeAccountProxyError(w, r, err, "创建代理失败")
		return
	}
	// affected、failures 保存 accountProxyChangeParts 的返回值。
	affected, failures := accountProxyChangeParts(result)
	writeJSON(w, http.StatusOK, accountProxyMutationResponse{Success: true, Data: accountProxyDTOFrom(item), AffectedAccountIDs: affected, RestartFailures: failures, RoutesPending: result.RoutesPending})
}

// updateAccountProxy 更新代理参数；绑定账号会被重启以使用新参数。
func (s *Server) updateAccountProxy(w http.ResponseWriter, r *http.Request) {
	// ok、port 保存 s.accountProxiesOrFail 的返回值。
	port, ok := s.accountProxiesOrFail(w)
	if !ok {
		return
	}
	// proxyID 保存 parseAccountProxyID 的返回值；err 保存其失败原因，非空表示 parseAccountProxyID 调用失败。
	proxyID, err := parseAccountProxyID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// session 保存 auth.SessionFromContext 的返回值。
	session := auth.SessionFromContext(r.Context())
	// req 是 accountProxyRequest 类型的待填充变量，由后续流程写入。
	var req accountProxyRequest
	// err 保存其失败原因，非空表示 decodeJSON 调用失败。
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体无效")
		return
	}
	// item、result 保存 port.Update 的返回值；err 保存其失败原因，非空表示 port.Update 调用失败。
	item, result, err := port.Update(r.Context(), proxyID, accountProxyInput(session.UserID, req))
	if err != nil {
		writeAccountProxyError(w, r, err, "更新代理失败")
		return
	}
	// affected、failures 保存 accountProxyChangeParts 的返回值。
	affected, failures := accountProxyChangeParts(result)
	writeJSON(w, http.StatusOK, accountProxyMutationResponse{Success: true, Data: accountProxyDTOFrom(item), AffectedAccountIDs: affected, RestartFailures: failures, RoutesPending: result.RoutesPending})
}

// deleteAccountProxy 删除没有账号的代理。
func (s *Server) deleteAccountProxy(w http.ResponseWriter, r *http.Request) {
	// ok、port 保存 s.accountProxiesOrFail 的返回值。
	port, ok := s.accountProxiesOrFail(w)
	if !ok {
		return
	}
	// proxyID 保存 parseAccountProxyID 的返回值；err 保存其失败原因，非空表示 parseAccountProxyID 调用失败。
	proxyID, err := parseAccountProxyID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// session 保存 auth.SessionFromContext 的返回值。
	session := auth.SessionFromContext(r.Context())
	// err 保存其失败原因，非空表示 port.Delete 调用失败。
	if err := port.Delete(r.Context(), session.UserID, proxyID); err != nil {
		writeAccountProxyError(w, r, err, "删除代理失败")
		return
	}
	writeJSON(w, http.StatusOK, accountProxyDeleteResponse{Success: true})
}

// testAccountProxy 手动触发一次代理连通性检测。
func (s *Server) testAccountProxy(w http.ResponseWriter, r *http.Request) {
	// ok、port 保存 s.accountProxiesOrFail 的返回值。
	port, ok := s.accountProxiesOrFail(w)
	if !ok {
		return
	}
	// proxyID 保存 parseAccountProxyID 的返回值；err 保存其失败原因，非空表示 parseAccountProxyID 调用失败。
	proxyID, err := parseAccountProxyID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// session 保存 auth.SessionFromContext 的返回值。
	session := auth.SessionFromContext(r.Context())
	// item 保存 port.Test 的返回值；err 保存其失败原因，非空表示 port.Test 调用失败。
	item, err := port.Test(r.Context(), session.UserID, proxyID)
	if err != nil {
		writeAccountProxyError(w, r, err, "检测代理失败")
		return
	}
	writeJSON(w, http.StatusOK, accountProxyTestResponse{Success: true, Data: accountProxyDTOFrom(item)})
}

// assignAccountProxy 批量把账号转移到代理或转回直连。
func (s *Server) assignAccountProxy(w http.ResponseWriter, r *http.Request) {
	// ok、port 保存 s.accountProxiesOrFail 的返回值。
	port, ok := s.accountProxiesOrFail(w)
	if !ok {
		return
	}
	// session 保存 auth.SessionFromContext 的返回值。
	session := auth.SessionFromContext(r.Context())
	// req 是 accountProxyAssignmentRequest 类型的待填充变量，由后续流程写入。
	var req accountProxyAssignmentRequest
	// err 保存其失败原因，非空表示 decodeJSON 调用失败。
	if err := decodeJSON(r, &req); err != nil || len(req.AccountIDs) == 0 {
		writeErr(w, http.StatusBadRequest, "请求体无效：account_ids 不能为空")
		return
	}
	// result 保存 port.Assign 的返回值；err 保存其失败原因，非空表示 port.Assign 调用失败。
	result, err := port.Assign(r.Context(), session.UserID, req.AccountIDs, req.ProxyID)
	if err != nil {
		writeAccountProxyError(w, r, err, "转移账号失败")
		return
	}
	// affected、failures 保存 accountProxyChangeParts 的返回值。
	affected, failures := accountProxyChangeParts(result)
	writeJSON(w, http.StatusOK, accountProxyAssignmentResponse{Success: true, AffectedAccountIDs: affected, RestartFailures: failures, RoutesPending: result.RoutesPending})
}

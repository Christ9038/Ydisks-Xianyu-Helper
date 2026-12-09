package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	automationapp "xianyu-go/internal/application/automation"
)

// mountAccountTasks 封装mount账号任务列表业务协调。
func (s *Server) mountAccountTasks(r chi.Router) {
	r.Get("/api/account-tasks/{cid}", s.getAccountTaskSettings)
	r.Put("/api/account-tasks/{cid}", s.updateAccountTaskSettings)
	r.Get("/api/account-tasks/{cid}/runs", s.listAccountTaskRuns)
	r.Post("/api/account-tasks/{cid}/run", s.runAccountTask)
}

// getAccountTaskSettings 封装get账号任务设置业务协调。
func (s *Server) getAccountTaskSettings(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cid")
	if !s.ownsAccount(r, cid) {
		writeErr(w, http.StatusForbidden, "无权访问该账号")
		return
	}
	// settings、err 用于本次流程后续判断的settings、err
	settings, err := s.accountTaskApplication().GetSettings(r.Context(), cid)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "读取账号任务配置失败", err)
		return
	}
	writeJSON(w, http.StatusOK, newApplicationAccountTaskSettingsResponse(settings))
}

// updateAccountTaskSettings 封装update账号任务设置业务协调。
func (s *Server) updateAccountTaskSettings(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cid")
	if !s.ownsAccount(r, cid) {
		writeErr(w, http.StatusForbidden, "无权操作该账号")
		return
	}
	// request 是账号任务设置更新的具名请求 DTO。
	var request accountTaskSettingsUpdateRequest
	if decodeJSON(r, &request) != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// input 是转换后的应用层账号任务设置。
	input := request.settings(cid)
	if request.AutoFlowerEnabled == nil {
		// 兼容未携带求小红花开关的旧客户端：省略该字段时保留当前值，避免整表保存时把已开启的开关静默关闭。
		// current、currentErr 保存当前账号任务设置及读取错误。
		current, currentErr := s.accountTaskApplication().GetSettings(r.Context(), cid)
		if currentErr != nil {
			writeInternalErr(w, r, http.StatusInternalServerError, "读取账号任务配置失败", currentErr)
			return
		}
		input.AutoFlowerEnabled = current.AutoFlowerEnabled
	}
	// stored、err 保存应用服务规范化后的设置及写入错误。
	stored, err := s.accountTaskApplication().UpdateSettings(r.Context(), input)
	if err != nil {
		if strings.Contains(err.Error(), "不能为空") || strings.Contains(err.Error(), "不能超过") || strings.Contains(err.Error(), "格式必须") {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeInternalErr(w, r, http.StatusInternalServerError, "保存账号任务配置失败", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, newApplicationAccountTaskSettingsResponse(stored))
}

// listAccountTaskRuns 封装list账号任务运行记录业务协调。
func (s *Server) listAccountTaskRuns(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cid")
	if !s.ownsAccount(r, cid) {
		writeErr(w, http.StatusForbidden, "无权访问该账号")
		return
	}
	// runs、err 用于本次流程后续判断的runs、err
	runs, err := s.accountTaskApplication().ListRuns(r.Context(), cid, parsePositiveInt(r.URL.Query().Get("limit"), 20))
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "读取任务记录失败", err)
		return
	}
	writeJSON(w, http.StatusOK, accountTaskRunsResponse{Runs: newApplicationAccountTaskRunResponses(runs)})
}

// runAccountTask 封装运行账号任务业务协调。
func (s *Server) runAccountTask(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cid")
	if !s.ownsAccount(r, cid) {
		writeErr(w, http.StatusForbidden, "无权操作该账号")
		return
	}
	// input 用于本次流程后续判断的input
	var input accountTaskRunRequest
	if decodeJSON(r, &input) != nil || !automationapp.IsAccountTaskType(input.TaskType) {
		writeErr(w, http.StatusBadRequest, "不支持的任务类型")
		return
	}
	// summary、err 用于本次流程后续判断的summary、err
	summary, err := s.accountTaskApplication().Run(r.Context(), cid, input.TaskType)
	if err != nil {
		if errors.Is(err, automationapp.ErrUnavailable) {
			writeInternalErr(w, r, http.StatusServiceUnavailable, "自动化中心未启用", err)
			return
		}
		writeInternalErr(w, r, http.StatusBadGateway, err.Error(), err)
		return
	}
	writeJSON(w, http.StatusOK, accountTaskRunResponseEnvelope{Success: true, Summary: newApplicationAccountTaskSummaryResponse(summary)})
}

// accountTaskSettingsUpdateRequest 是保存账号任务设置的具名 HTTP 请求 DTO。
// AutoFlowerEnabled 使用指针区分“未携带”与“明确关闭”，以兼容在该字段加入前编写的客户端。
type accountTaskSettingsUpdateRequest struct {
	// AccountID 是旧客户端可能回传的账号 ID；账号始终以路径参数为准，该值被忽略。
	AccountID string `json:"account_id"`
	// AutoRateEnabled 表示是否启用自动评价。
	AutoRateEnabled bool `json:"auto_rate_enabled"`
	// RateContent 是自动评价文案。
	RateContent string `json:"rate_content"`
	// AutoPolishEnabled 表示是否启用每日擦亮。
	AutoPolishEnabled bool `json:"auto_polish_enabled"`
	// PolishTime 是每日擦亮的本地时间（HH:mm）。
	PolishTime string `json:"polish_time"`
	// AutoFlowerEnabled 表示是否在买家确认收货后自动求小红花；nil 表示请求未携带，保留当前值。
	AutoFlowerEnabled *bool `json:"auto_flower_enabled"`
	// LastRateScanAt 是客户端回传的最近一次评价扫描时间；仅首次创建设置时写入。
	LastRateScanAt int64 `json:"last_rate_scan_at"`
	// LastPolishDate 是客户端回传的最近一次擦亮日期；仅首次创建设置时写入。
	LastPolishDate string `json:"last_polish_date"`
	// LastPolishAt 是客户端回传的最近一次擦亮时间；仅首次创建设置时写入。
	LastPolishAt int64 `json:"last_polish_at"`
}

// settings 将请求 DTO 转换为账号 accountID 的应用层设置；未携带的求花开关先按关闭填充，由调用方决定是否沿用当前值。
func (request accountTaskSettingsUpdateRequest) settings(accountID string) automationapp.AccountTaskSettings {
	// flowerEnabled 是请求中明确携带的求花开关值。
	flowerEnabled := request.AutoFlowerEnabled != nil && *request.AutoFlowerEnabled
	return automationapp.AccountTaskSettings{
		CookieID: accountID, AutoRateEnabled: request.AutoRateEnabled, RateContent: request.RateContent,
		AutoPolishEnabled: request.AutoPolishEnabled, PolishTime: request.PolishTime, AutoFlowerEnabled: flowerEnabled,
		LastRateScanAt: request.LastRateScanAt, LastPolishDate: request.LastPolishDate, LastPolishAt: request.LastPolishAt,
	}
}

// accountTaskRunRequest 是手动执行账号任务的具名 HTTP 请求 DTO。
type accountTaskRunRequest struct {
	// TaskType 是要求执行的账号任务类型。
	TaskType string `json:"task_type"`
}

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/logging"
)

// systemSettingSecretChangeRequest 是 HTTP 层接收的敏感设置变更命令。
type systemSettingSecretChangeRequest struct {
	// Action 是 retain、replace 或 clear。
	Action string `json:"action"`
	// Value 是 replace 操作要保存的新秘密。
	Value string `json:"value,omitempty"`
}

// systemSettingUpdateRequest 是保存普通或敏感系统设置的 HTTP 请求 DTO。
type systemSettingUpdateRequest struct {
	// Value 是普通设置值或 replace 操作的新秘密。
	Value string `json:"value"`
	// Action 是敏感设置的 retain、replace 或 clear 命令。
	Action string `json:"action"`
}

// aiReplySettingsUpdateRequest 是保存账号 AI 回复策略的 HTTP 请求 DTO。
type aiReplySettingsUpdateRequest struct {
	// AIEnabled 是账号 AI 自动回复开关。
	AIEnabled bool `json:"ai_enabled"`
	// AutoAdjustPriceEnabled 是把 AI 有效报价自动应用到待付款订单的显式开关。
	AutoAdjustPriceEnabled bool `json:"auto_adjust_price_enabled"`
	// MaxDiscountPercent 是允许自动接受的最大折扣百分比。
	MaxDiscountPercent int `json:"max_discount_percent"`
	// MaxDiscountAmount 是允许自动让价的最大金额。
	MaxDiscountAmount int `json:"max_discount_amount"`
	// MaxBargainRounds 是自动砍价允许的最大轮次。
	MaxBargainRounds int `json:"max_bargain_rounds"`
	// CustomPrompts 是账号专用的补充提示词或客服规则。
	CustomPrompts string `json:"custom_prompts"`
	// AIMode 是 AI 工作模式：bargain_only 或 full_service。
	AIMode string `json:"ai_mode"`
	// OrderContextEnabled 是“向 AI 提供买家订单阶段”开关；省略（nil）时保留已保存的值，兼容尚未携带该字段的旧客户端。
	OrderContextEnabled *bool `json:"order_context_enabled"`
	// HandoffEnabled 是“AI 判断需要人工时通知人工客服”开关；省略（nil）时保留已保存的值，兼容旧客户端。
	HandoffEnabled *bool `json:"handoff_enabled"`
}

// aiModelListRequest 是读取指定 AI 服务模型目录的 HTTP 请求 DTO。
type aiModelListRequest struct {
	// BaseURL 是目标 AI 服务的基础地址。
	BaseURL string `json:"base_url"`
	// APIKey 是仅在请求作用域内转交给模型目录适配器的访问密钥。
	APIKey string `json:"api_key"`
	// Protocol 是模型协议 openai 或 anthropic；省略时使用系统设置 ai_api_protocol。
	Protocol string `json:"protocol"`
}

// aiConnectionTestRequest 是 AI 连接测试的 HTTP 请求 DTO。
type aiConnectionTestRequest struct {
	// BaseURL 是目标 AI 服务的基础地址。
	BaseURL string `json:"base_url"`
	// APIKey 是仅在请求作用域内转交给适配器的访问密钥。
	APIKey string `json:"api_key"`
	// Model 是要测试的模型名称，为空时使用系统设置中的 ai_model。
	Model string `json:"model"`
	// Protocol 是模型协议 openai 或 anthropic；省略时使用系统设置 ai_api_protocol。
	Protocol string `json:"protocol"`
}

// userSettingUpdateRequest 是保存用户范围设置的 HTTP 请求 DTO。
type userSettingUpdateRequest struct {
	// Value 是需要持久化的用户设置值。
	Value string `json:"value"`
}

// mountSettingsReal 系统设置端点（管理员专用）。public 单独挂载在顶层。
func (s *Server) mountSettingsReal(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAdmin)
		r.Get("/system-settings", s.allSettings)
		r.Put("/system-settings", s.setSettings)
		r.Put("/system-settings/{key}", s.setSetting)
		r.Post("/ai-models", s.listAIModels)
		r.Post("/ai-test", s.testAIConnection)
	})
}

// setSettings 封装set设置业务协调。
func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	// raw 保存兼容旧客户端和显式 DTO 的原始请求字段。
	var raw map[string]json.RawMessage
	// err 是设置请求 JSON 解析错误。
	if err := decodeJSON(r, &raw); err != nil || len(raw) == 0 {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// values 保存普通设置值。
	values := make(map[string]string, len(raw))
	// secrets 保存敏感设置的显式变更命令。
	secrets := make(map[string]settingsapp.SecretChange)
	// valuesRaw 是普通设置对象的原始 JSON；ok 表示请求是否包含该对象。
	if valuesRaw, ok := raw["values"]; ok {
		// explicitValues 是显式请求中的普通设置字段。
		var explicitValues map[string]json.RawMessage
		// err 是普通设置对象解析错误。
		if err := json.Unmarshal(valuesRaw, &explicitValues); err != nil {
			writeErr(w, http.StatusBadRequest, "普通设置格式错误")
			return
		}
		// key 是显式普通设置中的字段名。
		for key := range explicitValues {
			if s.settingsApplication().IsSensitiveSettingKey(key) {
				writeErr(w, http.StatusBadRequest, "敏感设置必须放入 secrets 命令")
				return
			}
		}
		// err 是普通设置字段校验错误。
		if err := collectSystemSettingValues(explicitValues, values, s.settingsApplication().IsSensitiveSettingKey); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	// secretsRaw 是敏感设置命令对象的原始 JSON；ok 表示请求是否包含该对象。
	if secretsRaw, ok := raw["secrets"]; ok {
		// explicitSecrets 是显式请求中的敏感设置命令。
		var explicitSecrets map[string]systemSettingSecretChangeRequest
		// err 是敏感设置命令对象解析错误。
		if err := json.Unmarshal(secretsRaw, &explicitSecrets); err != nil {
			writeErr(w, http.StatusBadRequest, "敏感设置命令格式错误")
			return
		}
		// key 是敏感设置键；change 是对应的三态命令。
		for key, change := range explicitSecrets {
			key = strings.TrimSpace(key)
			if !s.settingsApplication().IsSensitiveSettingKey(key) || !validSecretSettingAction(change.Action) || change.Action == "replace" && strings.TrimSpace(change.Value) == "" {
				writeErr(w, http.StatusBadRequest, "敏感设置命令无效")
				return
			}
			secrets[key] = settingsapp.SecretChange{Action: change.Action, Value: change.Value}
		}
	}
	// legacy 保存旧版顶层普通设置字段，确保兼容接口可以渐进迁移。
	legacy := make(map[string]json.RawMessage, len(raw))
	// key 是兼容顶层字段名；value 是其原始 JSON 值。
	for key, value := range raw {
		if key != "values" && key != "secrets" {
			if s.settingsApplication().IsSensitiveSettingKey(key) {
				writeErr(w, http.StatusBadRequest, "敏感设置必须放入 secrets 命令")
				return
			}
			legacy[key] = value
		}
	}
	// err 是兼容顶层字段校验错误。
	if err := collectSystemSettingValues(legacy, values, s.settingsApplication().IsSensitiveSettingKey); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(values) == 0 && len(secrets) == 0 {
		writeErr(w, http.StatusBadRequest, "设置不能为空")
		return
	}
	// err 是普通设置业务校验错误。
	if err := validateSystemSettingValues(values); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// sess 保存当前管理员会话，用于应用服务执行用户范围校验和敏感写入审计。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusInternalServerError, "审计失败")
		return
	}
	// err 是普通设置与敏感命令原子保存错误。
	if err := s.settingsApplication().ApplySystemChanges(r.Context(), sess.UserID, values, secrets); err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "保存失败", err)
		return
	}
	// level 是待应用的日志级别；ok 表示请求是否更新日志级别。
	if level, ok := values["log_level"]; ok {
		s.applyLogLevel(r, level)
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// collectSystemSettingValues 解析普通设置字段并拒绝敏感明文。
func collectSystemSettingValues(raw map[string]json.RawMessage, values map[string]string, isSensitive func(string) bool) error {
	// key 是当前设置键；rawValue 是尚未转换的 JSON 值。
	for key, rawValue := range raw {
		key = strings.TrimSpace(key)
		if key == "" || len(key) > 100 {
			return errors.New("设置键无效")
		}
		if settingsapp.IsReservedSettingKey(key) {
			return settingsapp.ErrReservedSettingKey
		}
		if isSensitive(key) {
			return fmt.Errorf("敏感设置 %q 必须使用 secrets 命令", key)
		}
		// value 是普通设置转换后的任意 JSON 值。
		var value any
		// err 是普通设置值 JSON 解析错误。
		if err := json.Unmarshal(rawValue, &value); err != nil || value == nil {
			return errors.New("设置值无效")
		}
		values[key] = stringFromAny(value)
	}
	return nil
}

// validateSystemSettingValues 校验批量更新中的普通设置值。
func validateSystemSettingValues(values map[string]string) error {
	// level 是待校验的日志级别；ok 表示普通设置中包含该字段。
	if level, ok := values["log_level"]; ok {
		// err 是日志级别解析错误。
		// 支持“info,mtop=debug”形式的模块等级覆盖。
		_, _, err := logging.ParseLevelSpec(level)
		if err != nil {
			return err
		}
	}
	// raw、ok 保存公网限制设置的原始值及是否包含该字段。
	if raw, ok := values["outbound_http_public_only"]; ok {
		if !strings.EqualFold(strings.TrimSpace(raw), "true") && !strings.EqualFold(strings.TrimSpace(raw), "false") {
			return errors.New("outbound_http_public_only 必须是布尔值")
		}
	}
	return nil
}

// validSecretSettingAction 判断敏感设置命令是否属于受支持的三态语义。
func validSecretSettingAction(action string) bool {
	switch action {
	case "retain", "replace", "clear":
		return true
	default:
		return false
	}
}

// publicSettings 封装public设置业务协调。
func (s *Server) publicSettings(w http.ResponseWriter, r *http.Request) {
	// m、err 用于本次流程后续判断的m、err
	m, err := s.settingsApplication().PublicSystem(r.Context())
	if err != nil {
		writeInternalErrRequest(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	writeJSON(w, http.StatusOK, newSettingsResponse(m))
}

// allSettings 封装all设置业务协调。
func (s *Server) allSettings(w http.ResponseWriter, r *http.Request) {
	// sess 保存当前管理员会话，用于应用服务执行敏感配置读取审计。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusInternalServerError, "审计失败")
		return
	}
	// m、err 保存脱敏设置及应用服务查询错误。
	m, err := s.settingsApplication().GetSystem(r.Context(), sess.UserID)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	writeJSON(w, http.StatusOK, newSettingsResponse(m))
}

// setSetting 封装set设置业务协调。
func (s *Server) setSetting(w http.ResponseWriter, r *http.Request) {
	// key 用于本次流程后续判断的key
	key := chi.URLParam(r, "key")
	if settingsapp.IsReservedSettingKey(key) {
		writeErr(w, http.StatusBadRequest, settingsapp.ErrReservedSettingKey.Error())
		return
	}
	// req 用于本次流程后续判断的req
	var req systemSettingUpdateRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if s.settingsApplication().IsSensitiveSettingKey(key) {
		// action 是最终采用的敏感设置命令。
		action := req.Action
		if !validSecretSettingAction(action) {
			writeErr(w, http.StatusBadRequest, "敏感设置命令无效")
			return
		}
		// sess 保存当前管理员会话，用于应用服务执行单项敏感设置写入审计。
		sess := authSess(r)
		if sess == nil {
			writeErr(w, http.StatusInternalServerError, "审计失败")
			return
		}
		// err 是单项敏感设置原子保存或审计错误。
		if err := s.settingsApplication().SetSystem(r.Context(), sess.UserID, key, req.Value, action); err != nil {
			writeInternalErr(w, r, http.StatusInternalServerError, "保存失败", err)
			return
		}
		writeJSON(w, http.StatusOK, operationResponse{Success: true})
		return
	}
	if key == "log_level" {
		// err 表示单项日志级别校验错误。
		if _, _, err := logging.ParseLevelSpec(req.Value); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if key == "outbound_http_public_only" && !strings.EqualFold(strings.TrimSpace(req.Value), "true") && !strings.EqualFold(strings.TrimSpace(req.Value), "false") {
		writeErr(w, http.StatusBadRequest, "outbound_http_public_only 必须是布尔值")
		return
	}
	// sess 保存当前管理员会话，用于应用服务执行普通设置写入。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusInternalServerError, "保存失败")
		return
	}
	// err 表示普通设置保存或应用服务校验失败。
	if err := s.settingsApplication().SetSystem(r.Context(), sess.UserID, key, req.Value, ""); err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "保存失败", err)
		return
	}
	if key == "log_level" {
		s.applyLogLevel(r, req.Value)
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// ---- AI 回复设置 ----

// mountAIReplyReal 封装mountAI回复Real业务协调。
func (s *Server) mountAIReplyReal(r chi.Router) {
	r.Get("/ai-reply-settings", s.listAIReply)
	r.Get("/ai-reply-settings/{cookie_id}", s.getAIReply)
	r.Put("/ai-reply-settings/{cookie_id}", s.setAIReply)
}

// listAIReply 封装listAI回复业务协调。
func (s *Server) listAIReply(w http.ResponseWriter, r *http.Request) {
	// sess 保存当前认证会话，用于应用服务执行用户范围查询。
	sess := authSess(r)
	// rows、err 保存应用层 AI 设置摘要及查询错误。
	rows, err := s.settingsApplication().ListAIReply(r.Context(), sess.UserID)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	// result 用于本次流程后续判断的结果
	result := make(map[string]aiReplySettingsResponse)
	// row 表示当前遍历过程中的row
	for _, row := range rows {
		result[row.CookieID] = aiReplySettingsResponse{
			CookieID: row.CookieID, AIEnabled: row.AIEnabled, AutoAdjustPriceEnabled: row.AutoAdjustPriceEnabled, MaxDiscountPercent: row.MaxDiscountPercent,
			MaxDiscountAmount: row.MaxDiscountAmount, MaxBargainRounds: row.MaxBargainRounds, CustomPrompts: row.CustomPrompts, AIMode: row.AIMode,
			OrderContextEnabled: row.OrderContextEnabled, HandoffEnabled: row.HandoffEnabled,
			// 账号标识和五项配置字段保持旧 JSON 名称。
			// 布尔值继续由数据库整数转换得到。
			// 自定义提示词不做额外格式化。
			// DTO 转换不改变查询失败处理。
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// getAIReply 封装getAI回复业务协调。
func (s *Server) getAIReply(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	// sess 保存当前认证会话，用于应用服务执行账号归属校验。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// cfg、err 用于本次流程后续判断的cfg、err
	cfg, err := s.settingsApplication().GetAIReply(r.Context(), sess.UserID, cid)
	if err != nil {
		if errors.Is(err, settingsapp.ErrConfigNotFound) {
			// 未保存配置使用与旧接口一致的默认值。
			writeJSON(w, http.StatusOK, aiReplySettingsResponse{AIEnabled: false, AutoAdjustPriceEnabled: false, MaxDiscountPercent: 10, MaxDiscountAmount: 100, MaxBargainRounds: 3, CustomPrompts: "", AIMode: "bargain_only"})
			return
		}
		if writeSettingsAccountError(w, err) {
			return
		}
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	// 已保存配置返回账号标识，客户端可据此区分账号级设置。
	// AIEnabled 表示账号 AI 回复开关。
	// 折扣上限字段保持原有数值类型和命名。
	// 砍价轮次字段保持原有校验范围。
	// CustomPrompts 仍返回原始提示词文本。
	// 该响应仅静态化 JSON 结构，不改变存储或校验逻辑。
	// 旧客户端可以继续直接读取这些字段。
	writeJSON(w, http.StatusOK, aiReplySettingsResponse{CookieID: cfg.CookieID, AIEnabled: cfg.AIEnabled, AutoAdjustPriceEnabled: cfg.AutoAdjustPriceEnabled, MaxDiscountPercent: cfg.MaxDiscountPercent, MaxDiscountAmount: cfg.MaxDiscountAmount, MaxBargainRounds: cfg.MaxBargainRounds, CustomPrompts: cfg.CustomPrompts, AIMode: cfg.AIMode, OrderContextEnabled: cfg.OrderContextEnabled, HandoffEnabled: cfg.HandoffEnabled})
}

// setAIReply 封装setAI回复业务协调。
func (s *Server) setAIReply(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	// req 用于本次流程后续判断的req
	var req aiReplySettingsUpdateRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// sess 保存当前认证会话，用于在字段校验前复用旧接口的账号归属错误优先级。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusUnauthorized, "未授权访问")
		return
	}
	// existing、ownershipErr 保存已保存的 AI 设置，以及账号不存在、跨用户或数据库归属查询失败的结果；未配置 AI 设置不是账号错误。
	existing, ownershipErr := s.settingsApplication().GetAIReply(r.Context(), sess.UserID, cid)
	if ownershipErr != nil && !errors.Is(ownershipErr, settingsapp.ErrConfigNotFound) {
		if writeSettingsAccountError(w, ownershipErr) {
			return
		}
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", ownershipErr)
		return
	}
	if req.MaxDiscountPercent < 0 || req.MaxDiscountPercent > 100 {
		writeErr(w, http.StatusBadRequest, "最大折扣比例必须在 0 到 100 之间")
		return
	}
	if req.MaxDiscountAmount < 0 {
		writeErr(w, http.StatusBadRequest, "最大折扣金额不能小于 0")
		return
	}
	if req.MaxBargainRounds < 1 || req.MaxBargainRounds > 10 {
		writeErr(w, http.StatusBadRequest, "最大砍价轮次必须在 1 到 10 之间")
		return
	}
	// requestedMode 是请求中去除首尾空白后的 AI 工作模式；空值表示沿用默认的仅砍价模式，其余取值必须是已支持的模式。
	if requestedMode := strings.TrimSpace(req.AIMode); requestedMode != "" && requestedMode != "bargain_only" && requestedMode != "full_service" {
		writeErr(w, http.StatusBadRequest, "AI 模式无效，仅支持 bargain_only 或 full_service")
		return
	}
	if req.AutoAdjustPriceEnabled && !req.AIEnabled {
		writeErr(w, http.StatusBadRequest, "开启 AI 自动改价前必须先启用 AI 议价")
		return
	}
	// orderContextEnabled 是最终保存的订单阶段开关：请求省略该字段时沿用已保存的值，未保存过则为关闭。
	orderContextEnabled := existing.OrderContextEnabled
	if req.OrderContextEnabled != nil {
		orderContextEnabled = *req.OrderContextEnabled
	}
	// handoffEnabled 是最终保存的 AI 转人工通知开关：请求省略该字段时沿用已保存的值，未保存过则为关闭。
	handoffEnabled := existing.HandoffEnabled
	if req.HandoffEnabled != nil {
		handoffEnabled = *req.HandoffEnabled
	}
	// err 是 AI 回复配置写入错误。
	err := s.settingsApplication().UpsertAIReply(r.Context(), sess.UserID, cid, settingsapp.AIReplySettings{
		CookieID: cid, AIEnabled: req.AIEnabled, AutoAdjustPriceEnabled: req.AutoAdjustPriceEnabled, MaxDiscountPercent: req.MaxDiscountPercent,
		MaxDiscountAmount: req.MaxDiscountAmount, MaxBargainRounds: req.MaxBargainRounds,
		CustomPrompts: req.CustomPrompts, AIMode: req.AIMode, OrderContextEnabled: orderContextEnabled, HandoffEnabled: handoffEnabled,
	})
	if err != nil {
		if errors.Is(err, settingsapp.ErrPricingModeConflict) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		if writeSettingsAccountError(w, err) {
			return
		}
		writeInternalErr(w, r, http.StatusInternalServerError, "保存失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// writeSettingsAccountError 将应用层账号归属错误映射为旧接口兼容的 HTTP 状态。
func writeSettingsAccountError(w http.ResponseWriter, err error) bool {
	if errors.Is(err, settingsapp.ErrAccountNotFound) {
		writeErr(w, http.StatusNotFound, "账号不存在")
		return true
	}
	if errors.Is(err, settingsapp.ErrForbidden) {
		writeErr(w, http.StatusForbidden, "无权限操作该账号")
		return true
	}
	return false
}

// writeAIModelCallErr 按错误来源归类 AI 模型调用失败：地址、模型等输入问题返回 400 并透出原因；
// 远端 AI 服务调用失败返回 502 并透出原因；
// 本地设置读取、审计写入等内部故障返回 500 和固定文案 internalMessage，底层错误只写日志。
func writeAIModelCallErr(w http.ResponseWriter, r *http.Request, internalMessage string, err error) {
	// input 接收应用层标记的输入问题。
	var input *settingsapp.AIInputError
	if errors.As(err, &input) {
		writeErr(w, http.StatusBadRequest, input.Error())
		return
	}
	// upstream 接收应用层标记的上游调用错误。
	var upstream *settingsapp.AIUpstreamError
	if errors.As(err, &upstream) {
		writeInternalErr(w, r, http.StatusBadGateway, upstream.Error(), err)
		return
	}
	writeInternalErr(w, r, http.StatusInternalServerError, internalMessage, err)
}

// listAIModels 封装listAI模型列表业务协调。
func (s *Server) listAIModels(w http.ResponseWriter, r *http.Request) {
	// req 保存 HTTP 层接收的模型目录查询参数。
	var req aiModelListRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// sess 保存当前管理员会话，用于应用服务执行 AI 密钥审计和读取。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusInternalServerError, "审计失败")
		return
	}
	// models、err 保存应用服务读取的模型名称及错误。
	models, err := s.settingsApplication().ListAIModels(r.Context(), sess.UserID, req.BaseURL, req.APIKey, req.Protocol)
	if errors.Is(err, settingsapp.ErrInvalidAIProtocol) || errors.Is(err, settingsapp.ErrAIKeyReentryRequired) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeAIModelCallErr(w, r, "读取模型失败", err)
		return
	}
	writeJSON(w, http.StatusOK, aiModelsResponse{Models: models})
}

// testAIConnection 发送一次最小对话请求验证 AI API 地址、密钥和模型的组合是否可用。
func (s *Server) testAIConnection(w http.ResponseWriter, r *http.Request) {
	// req 保存仅在本次 HTTP 请求作用域使用的 AI 连接测试参数。
	var req aiConnectionTestRequest
	// decodeErr 表示请求正文无法解析为具名连接测试 DTO 的错误。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// sess 保存已通过管理员中间件验证的会话，用于受控读取或审计 API Key。
	sess := authSess(r)
	if sess == nil {
		writeErr(w, http.StatusInternalServerError, "审计失败")
		return
	}
	// result、testErr 分别保存非敏感诊断结果和应用服务或上游请求错误。
	result, testErr := s.settingsApplication().TestAIConnection(r.Context(), sess.UserID, req.BaseURL, req.APIKey, req.Model, req.Protocol)
	if errors.Is(testErr, settingsapp.ErrInvalidAIProtocol) || errors.Is(testErr, settingsapp.ErrAIKeyReentryRequired) {
		writeErr(w, http.StatusBadRequest, testErr.Error())
		return
	}
	if testErr != nil {
		writeAIModelCallErr(w, r, "连接测试失败", testErr)
		return
	}
	writeJSON(w, http.StatusOK, aiConnectionTestResponse{
		Success:   true,
		Model:     result.Model,
		LatencyMS: result.LatencyMS,
		Reply:     result.Reply,
	})
}

// ---- 用户设置 ----

// mountUserReal 封装mount用户Real业务协调。
func (s *Server) mountUserReal(r chi.Router) {
	r.Get("/user-settings", s.listUserSettings)
	r.Put("/user-settings/{key}", s.setUserSetting)
	r.Get("/user-settings/{key}", s.getUserSetting)
}

// listUserSettings 封装list用户设置业务协调。
func (s *Server) listUserSettings(w http.ResponseWriter, r *http.Request) {
	// sess 保存当前认证会话，用于应用服务执行用户范围查询。
	sess := authSess(r)
	// settings、err 保存用户设置及查询错误。
	settings, err := s.settingsApplication().ListUser(r.Context(), sess.UserID)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	writeJSON(w, http.StatusOK, newSettingsResponse(settings))
}

// getUserSetting 封装get用户设置业务协调。
func (s *Server) getUserSetting(w http.ResponseWriter, r *http.Request) {
	// sess 保存当前认证会话，用于应用服务执行用户范围查询。
	sess := authSess(r)
	// key 用于本次流程后续判断的key
	key := chi.URLParam(r, "key")
	// v、err 保存用户设置值及查询错误。
	v, err := s.settingsApplication().GetUser(r.Context(), sess.UserID, key)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	writeJSON(w, http.StatusOK, userSettingResponse{Value: v})
}

// setUserSetting 封装set用户设置业务协调。
func (s *Server) setUserSetting(w http.ResponseWriter, r *http.Request) {
	// sess 用于本次流程后续判断的sess
	sess := authSess(r)
	// key 用于本次流程后续判断的key
	key := chi.URLParam(r, "key")
	// req 用于本次流程后续判断的req
	var req userSettingUpdateRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 是用户设置写入错误。
	err := s.settingsApplication().SetUser(r.Context(), sess.UserID, key, req.Value)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "保存失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// applyLogLevel 在设置保存成功后应用新的日志等级配置，并留下一条含新旧值的审计日志。
// level 已通过 ParseLevelSpec 校验；审计日志在切换之前按旧等级输出，避免新等级把这条记录自己过滤掉。
// 应用失败时保留现有等级（SetLevel 不会产生部分结果）。
func (s *Server) applyLogLevel(r *http.Request, level string) {
	// previous 是变更前的全局日志等级文本，仅用于审计。
	previous := logging.Level.Level().String()
	// err 是日志等级配置的解析错误，非空时拒绝应用。
	if _, _, err := logging.ParseLevelSpec(level); err != nil {
		s.Logger.WarnContext(r.Context(), "应用日志等级失败，保留现有等级", "level", level, "err", err)
		return
	}
	s.Logger.InfoContext(r.Context(), "日志等级即将更新", "from", previous, "to", level)
	// err 是应用等级配置的失败原因；SetLevel 失败时不会产生部分结果。
	if err := logging.SetLevel(level); err != nil {
		s.Logger.WarnContext(r.Context(), "应用日志等级失败，保留现有等级", "level", level, "err", err)
	}
}

package db

// AutomationRunIssue 是需要人工处理的自动化运行非敏感摘要。
type AutomationRunIssue struct {
	// ID 是运行记录主键。
	ID int64 `json:"id"`
	// CookieID 是运行所属账号标识。
	CookieID string `json:"cookie_id"`
	// OrderID 是关联订单号，可能为空。
	OrderID string `json:"order_id"`
	// TriggerType 是触发规则的事件类型。
	TriggerType string `json:"trigger_type"`
	// ErrorMessage 是脱敏的失败或隔离原因。
	ErrorMessage string `json:"error_message"`
	// IssueKind 是异常类别。
	IssueKind string `json:"issue_kind"`
	// AllowedResolutions 是当前异常允许的人工处理动作。
	AllowedResolutions []string `json:"allowed_resolutions"`
	// ActionCursor 是下一步动作在冻结计划中的位置。
	ActionCursor int `json:"action_cursor"`
	// SentCount 是已确认发送数量。
	SentCount int `json:"sent_count"`
	// UpdatedAt 是运行最后更新时间。
	UpdatedAt string `json:"updated_at"`
	// RuleDeleted 表示规则已随商品删除，此时只允许终止。
	RuleDeleted bool `json:"rule_deleted"`
}

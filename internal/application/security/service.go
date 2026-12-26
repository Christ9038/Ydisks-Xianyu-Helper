// Package security 实现安全中心（闲气值与违规记录）只读查询用例。
package security

import (
	"context"
	"errors"
	"strings"
)

var (
	// ErrInvalidUser 表示请求缺少有效的当前用户身份。
	ErrInvalidUser = errors.New("安全中心用户无效")
	// ErrInvalidCookie 表示请求缺少有效的账号标识。
	ErrInvalidCookie = errors.New("安全中心账号无效")
	// ErrInvalidPunishID 表示请求缺少有效的违规编号。
	ErrInvalidPunishID = errors.New("安全中心违规编号无效")
	// ErrNotOwned 表示当前用户无权访问指定账号。
	ErrNotOwned = errors.New("无权限操作该账号")
	// ErrPlatform 表示平台接口调用失败（含 Session 失效、风控与业务错误）。
	ErrPlatform = errors.New("安全中心平台请求失败")
)

// Query 描述一次违规列表查询的业务参数。
type Query struct {
	// UserID 是当前认证用户的本地标识。
	UserID int64
	// CookieID 是平台账号的稳定标识。
	CookieID string
	// PageNumber 是平台页码（从 1 开始）。
	PageNumber int
	// PageSize 是平台单页大小。
	PageSize int
	// StatusList 是处罚状态过滤：""=全部，"0"=处罚中，"10"=待处罚。
	StatusList string
}

// Violation 是违规记录的应用层视图（对齐卖家工作台「安全中心」表格列）。
type Violation struct {
	// PunishID 是违规编号。
	PunishID string `json:"punish_id"`
	// Title 是违规名称。
	Title string `json:"title"`
	// Reason 是违规原因。
	Reason string `json:"reason"`
	// Impact 是违规影响。
	Impact string `json:"impact"`
	// Point 是闲气值扣分。
	Point int `json:"point"`
	// PunishTime 是违规时间的 Unix 毫秒时间戳。
	PunishTime int64 `json:"punish_time"`
	// PunishEndTime 是处罚结束时间的 Unix 毫秒时间戳（处罚中记录才有意义）。
	PunishEndTime int64 `json:"punish_end_time"`
	// Status 是处罚状态：0=处罚中，1=处罚完结，10=待处罚。
	Status int `json:"status"`
	// StatusText 是处罚状态中文展示。
	StatusText string `json:"status_text"`
	// RuleCode 是平台规则码。
	RuleCode string `json:"rule_code"`
}

// Page 是违规列表查询结果，附带当前账号闲气值。
type Page struct {
	// Score 是当前账号闲气值；读取失败时为 nil（页面据此显示“读取失败”而不是 0 分）。
	Score *int `json:"score"`
	// Violations 是本页违规记录。
	Violations []Violation `json:"violations"`
	// Total 是平台提供的违规全集条数。
	Total int `json:"total"`
	// Page 是当前页码。
	Page int `json:"page"`
	// PageSize 是实际单页大小。
	PageSize int `json:"page_size"`
	// HasNext 表示是否还有下一页。
	HasNext bool `json:"has_next"`
}

// DetailQuery 描述一次违规详情查询的业务参数。
type DetailQuery struct {
	// UserID 是当前认证用户的本地标识。
	UserID int64
	// CookieID 是平台账号的稳定标识。
	CookieID string
	// PunishID 是平台违规编号，必须为正整数。
	PunishID int64
}

// ViolationDetail 是违规详情中的应用层视图，只暴露定位违规商品所需的字段。
type ViolationDetail struct {
	// PunishID 是违规编号。
	PunishID string `json:"punish_id"`
	// ItemID 是违规关联的商品 ID；无关联商品时为空串。
	ItemID string `json:"item_id"`
	// ItemTitle 是违规关联的商品名称；无关联对象时为空串。
	ItemTitle string `json:"item_title"`
}

// Repository 是安全中心用例所需的最小基础设施 Port。
type Repository interface {
	// OwnsAccount 判断当前用户是否拥有指定平台账号，不读取或解密凭证。
	OwnsAccount(context.Context, int64, string) (bool, error)
	// FetchViolations 从平台读取指定账号的一页违规记录并附带闲气值。
	FetchViolations(context.Context, Query) (Page, error)
	// FetchViolationDetail 从平台读取指定账号某条违规的关联商品名称与商品 ID。
	FetchViolationDetail(context.Context, DetailQuery) (ViolationDetail, error)
}

// Service 编排安全中心只读查询用例，不依赖 HTTP、数据库或平台 SDK。
type Service struct {
	// repository 提供安全中心使用的窄基础设施 Port。
	repository Repository
}

// NewService 构造安全中心应用服务。
func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

const (
	// DefaultPageSize 是未指定单页大小时使用的平台页大小。
	DefaultPageSize = 20
	// MaxPageSize 是单页大小硬上限。
	MaxPageSize = 100
)

// boundQuery 将客户端分页参数收敛到硬上限内。
func boundQuery(query Query) Query {
	if query.PageSize <= 0 {
		query.PageSize = DefaultPageSize
	} else if query.PageSize > MaxPageSize {
		query.PageSize = MaxPageSize
	}
	if query.PageNumber < 1 {
		query.PageNumber = 1
	}
	return query
}

// FetchViolations 校验用户输入后执行违规列表查询。
func (s *Service) FetchViolations(ctx context.Context, query Query) (Page, error) {
	if query.UserID <= 0 {
		return Page{}, ErrInvalidUser
	}
	if strings.TrimSpace(query.CookieID) == "" {
		return Page{}, ErrInvalidCookie
	}
	if s == nil || s.repository == nil {
		return Page{}, errors.New("安全中心 repository 未初始化")
	}
	// owned、ownershipErr 保存当前用户的非敏感账号归属判断结果。
	owned, ownershipErr := s.repository.OwnsAccount(ctx, query.UserID, query.CookieID)
	if ownershipErr != nil {
		return Page{}, ownershipErr
	}
	if !owned {
		return Page{}, ErrNotOwned
	}
	return s.repository.FetchViolations(ctx, boundQuery(query))
}

// FetchViolationDetail 校验用户输入后执行违规详情查询，返回关联商品名称与商品 ID。
func (s *Service) FetchViolationDetail(ctx context.Context, query DetailQuery) (ViolationDetail, error) {
	if query.UserID <= 0 {
		return ViolationDetail{}, ErrInvalidUser
	}
	if strings.TrimSpace(query.CookieID) == "" {
		return ViolationDetail{}, ErrInvalidCookie
	}
	if query.PunishID <= 0 {
		return ViolationDetail{}, ErrInvalidPunishID
	}
	if s == nil || s.repository == nil {
		return ViolationDetail{}, errors.New("安全中心 repository 未初始化")
	}
	// owned、ownershipErr 保存当前用户的非敏感账号归属判断结果。
	owned, ownershipErr := s.repository.OwnsAccount(ctx, query.UserID, query.CookieID)
	if ownershipErr != nil {
		return ViolationDetail{}, ownershipErr
	}
	if !owned {
		return ViolationDetail{}, ErrNotOwned
	}
	return s.repository.FetchViolationDetail(ctx, query)
}

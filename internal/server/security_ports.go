package server

import (
	"context"

	securityapp "xianyu-go/internal/application/security"
)

// SecurityPort 定义安全中心（闲气值 + 违规记录）只读查询能力。
type SecurityPort interface {
	FetchViolations(context.Context, securityapp.Query) (securityapp.Page, error)
	FetchViolationDetail(context.Context, securityapp.DetailQuery) (securityapp.ViolationDetail, error)
}

// securityApplication 返回安全中心只读查询用例。
func (server *Server) securityApplication() SecurityPort {
	return server.applicationServiceSet().security
}

package agentreply

import (
	"context"
	"strconv"
)

// NewServiceWithGlobal 在生产构造阶段注入两个独立范围的仓储，账号和个人共用同一配置业务工作流与 Tester。
func NewServiceWithGlobal(repository Repository, globalRepository ConfigurationRepository, tester Tester) *Service {
	return &Service{repository: repository, tester: tester, global: &configurationService{repository: globalRepository, tester: tester}}
}

// GetGlobal 仅按认证后的 userID 读取个人摘要；没有配置时关闭，CookieID 留空以免把用户标识误当账号。
func (s *Service) GetGlobal(ctx context.Context, userID int64) (Settings, error) {
	if userID <= 0 {
		return Settings{}, ErrInvalidUser
	}
	if s.global == nil {
		return Settings{}, ErrUnavailable
	}
	// settings、err 是本用户的非敏感配置和持久化错误。
	settings, err := s.global.Get(ctx, strconv.FormatInt(userID, 10))
	settings.CookieID = ""
	return settings, err
}

// UpdateGlobal 为认证后的 userID 保存个人 draft，默认不开启，不复制旧模型或其他账号配置。
func (s *Service) UpdateGlobal(ctx context.Context, userID int64, draft Draft) (Settings, error) {
	if userID <= 0 {
		return Settings{}, ErrInvalidUser
	}
	if s.global == nil {
		return Settings{}, ErrUnavailable
	}
	// settings、err 是共用工作流确认的配置与保存错误。
	settings, err := s.global.Update(ctx, strconv.FormatInt(userID, 10), draft)
	settings.CookieID = ""
	return settings, err
}

// TestGlobal 只使用认证后的 userID 保存的 Agent 令牌，input 不会触发任何买家消息发送。
func (s *Service) TestGlobal(ctx context.Context, userID int64, input TestInput) (TestResult, error) {
	if userID <= 0 {
		return TestResult{}, ErrInvalidUser
	}
	if s.global == nil {
		return TestResult{}, ErrUnavailable
	}
	return s.global.Test(ctx, strconv.FormatInt(userID, 10), input)
}

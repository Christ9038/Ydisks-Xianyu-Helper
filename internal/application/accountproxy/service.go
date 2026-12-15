// Package accountproxy 编排账号级 IP 代理用例：代理的增删改查、账号在代理间转移、连通性测试，
// 以及变更后的路由刷新、浏览器缓存驱逐和受影响账号的运行时重启。
//
// 本包不依赖 net/http、chi 或数据库模型；持久化、路由表、浏览器和运行时都通过消费方接口注入。
package accountproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/netguard"
)

var (
	// ErrNotFound 表示代理或账号不存在，或不属于当前用户（两者对调用方不可区分）。
	ErrNotFound = errors.New("代理或账号不存在")
	// ErrInUse 表示代理下仍有账号，需要先转移。
	ErrInUse = errors.New("代理下仍有账号，请先转移")
	// ErrNameTaken 表示代理名称重复。
	ErrNameTaken = errors.New("代理名称已存在")
	// ErrInvalid 表示输入不合法；错误文本可直接展示给用户。
	ErrInvalid = errors.New("代理参数不合法")
)

const (
	// maxNameRunes 是代理名称的最大字符数，名称用作 tab 标题。
	maxNameRunes = 64
	// maxCredentialBytes 是代理用户名和密码的最大字节数（SOCKS5 认证协议的单字段上限）。
	maxCredentialBytes = 255
	// maxBatchAccounts 是一次转移的账号数量上限，防止异常请求触发大量运行时重启。
	maxBatchAccounts = 200
	// maxRestartsPerChange 是一次代理变更最多同步重启的账号数；超出部分只报告“未重启”，遵守 MTOP 低频约束。
	maxRestartsPerChange = 20
	// maxConsecutiveRestartFailures 是连续重启失败多少次后放弃本批剩余账号（异常或风控时不再继续请求）。
	maxConsecutiveRestartFailures = 3
	// qrBindHoldTTL 是扫码绑定窗口内账号隔离的最长时间；任何提前返回的路径到期后都会自动失效。
	qrBindHoldTTL = 2 * time.Minute
)

// Proxy 是代理的非敏感视图，永不包含密码。
type Proxy struct {
	// ID 是代理主键。
	ID int64
	// Name 是代理名称，同一用户下唯一。
	Name string
	// Scheme 是协议：http、https 或 socks5。
	Scheme string
	// Host 是代理主机。
	Host string
	// Port 是代理端口。
	Port int
	// Username 是认证用户名。
	Username string
	// HasPassword 表示已设置密码。
	HasPassword bool
	// AccountCount 是绑定到该代理的账号数。
	AccountCount int
	// AccountIDs 是绑定到该代理的账号 ID（仅列表返回）。
	AccountIDs []string
	// LastCheck 是最近一次连通性测试结果；LastCheckAt 为 0 表示从未测试。
	LastCheck CheckResult
	// LastCheckAt 是最近一次测试的 Unix 秒。
	LastCheckAt int64
}

// Input 是创建或更新代理的输入。
type Input struct {
	// UserID 是当前管理员。
	UserID int64
	// Name、Scheme、Host、Port、Username 描述代理。
	Name string
	// Scheme 是协议。
	Scheme string
	// Host 是主机。
	Host string
	// Port 是端口。
	Port int
	// Username 是认证用户名。
	Username string
	// Password 为 nil 表示保持原密码（更新）或不设密码（创建）。
	Password *string
	// ClearPassword 为 true 时清空已有密码。
	ClearPassword bool
}

// Endpoint 是代理的完整连接参数，含密码明文，只在连通性测试时在内存中传递，禁止序列化或记录。
type Endpoint struct {
	// Scheme、Host、Port 是代理地址。
	Scheme string
	// Host 是代理主机。
	Host string
	// Port 是代理端口。
	Port int
	// Username 是认证用户名。
	Username string
	// Password 是认证密码，敏感。
	Password string
}

// CheckResult 是一次连通性测试的结果。
type CheckResult struct {
	// OK 表示测试成功。
	OK bool
	// IP 是成功时观察到的出口 IP。
	IP string
	// LatencyMS 是耗时毫秒数。
	LatencyMS int
	// Error 是失败的脱敏原因。
	Error string
}

// RestartFailure 记录某个账号在变更后重启失败；该账号已被补偿为停用。
type RestartFailure struct {
	// AccountID 是重启失败的账号。
	AccountID string
	// Message 是可展示的失败原因，不含凭证。
	Message string
}

// ChangeResult 是一次会影响账号的变更结果。
type ChangeResult struct {
	// Affected 是绑定关系或代理参数发生变化的账号。
	Affected []string
	// RestartFailures 是重启失败的账号。
	RestartFailures []RestartFailure
	// RoutesPending 为 true 表示变更已保存，但出站路由刷新失败：受影响账号已被暂停出站（失败即停），后台会自动重试。
	RoutesPending bool
}

// Repository 是持久化端口。
type Repository interface {
	// List 返回用户的全部代理。
	List(ctx context.Context, userID int64) ([]Proxy, error)
	// Create 新建代理并在同一事务内转入 accountIDs。
	Create(ctx context.Context, input Input, accountIDs []string) (Proxy, error)
	// Update 更新代理。
	Update(ctx context.Context, proxyID int64, input Input) (Proxy, error)
	// Delete 删除代理，仍有账号时返回 ErrInUse。
	Delete(ctx context.Context, userID, proxyID int64) error
	// AssignAccounts 批量绑定账号，proxyID 为 nil 表示转回直连，返回实际变化的账号。
	AssignAccounts(ctx context.Context, userID int64, accountIDs []string, proxyID *int64) ([]string, error)
	// AccountIDsForProxy 返回绑定在代理上的账号。
	AccountIDsForProxy(ctx context.Context, userID, proxyID int64) ([]string, error)
	// Endpoint 返回含密码的连接参数。
	Endpoint(ctx context.Context, userID, proxyID int64) (Endpoint, error)
	// RecordCheck 保存测试结果并返回更新后的代理。
	RecordCheck(ctx context.Context, userID, proxyID int64, check CheckResult) (Proxy, error)
	// ProxyIDForAccount 返回账号绑定的代理；直连返回 nil。不读取任何凭证。
	ProxyIDForAccount(ctx context.Context, userID int64, accountID string) (*int64, error)
}

// RouteReloader 把数据库中的代理绑定整体刷新到进程内路由表。
type RouteReloader interface {
	// Reload 重新加载路由。
	Reload(ctx context.Context) error
	// Block 立即隔离这些账号的出站并安排后台重试恢复路由；刷新失败时用它保证过期路由不会让账号直连。
	Block(accountIDs []string, reason string)
	// Hold 立即隔离账号并让隔离在 ttl 内抵御路由刷新；Release 解除。用于扫码绑定生效前的窗口。
	Hold(accountIDs []string, ttl time.Duration)
	// Release 解除 Hold，下一次成功的 Reload 放行账号。
	Release(accountIDs []string)
}

// BrowserEvictor 驱逐账号对应的浏览器缓存，使下一次浏览器操作使用新代理。
type BrowserEvictor interface {
	// EvictAccounts 关闭并移除这些账号的缓存浏览器实例。
	EvictAccounts(accountIDs []string)
}

// AccountRestarter 重启已启用的账号运行时，使新的代理绑定生效。
type AccountRestarter interface {
	// RestartEnabled 在账号转换锁内重启已启用账号；失败时账号被补偿为停用。
	RestartEnabled(ctx context.Context, userID int64, accountID string) error
}

// ConnectivityChecker 通过代理做一次出口 IP 探测，不访问闲鱼接口。
type ConnectivityChecker interface {
	// Check 通过 endpoint 发起探测，失败信息必须已脱敏。
	Check(ctx context.Context, endpoint Endpoint) CheckResult
}

// Service 是账号代理用例入口。
//
// 并发：mu 只串行化“写库”和“刷新路由”两个短临界区，不覆盖账号重启等慢操作；
// 重启在锁外逐账号进行，由 AccountRestarter 内部的账号转换锁保证同一账号不并发。mu 不与其他锁嵌套。
type Service struct {
	// repository 是持久化端口。
	repository Repository
	// routes 刷新内存路由表。
	routes RouteReloader
	// browsers 驱逐浏览器缓存，可为空。
	browsers BrowserEvictor
	// restarter 重启账号运行时，可为空（无运行时的场景）。
	restarter AccountRestarter
	// checker 执行连通性探测。
	checker ConnectivityChecker
	// mu 串行化写库与路由刷新。
	mu sync.Mutex
}

// restartInterval 是同一批次相邻账号重启之间的间隔；测试可缩短。
var restartInterval = 2 * time.Second

// NewService 构造服务；repository、routes、checker 为必需依赖，browsers 与 restarter 可选。
func NewService(repository Repository, routes RouteReloader, browsers BrowserEvictor, restarter AccountRestarter, checker ConnectivityChecker) (*Service, error) {
	if repository == nil || routes == nil || checker == nil {
		return nil, errors.New("账号代理服务缺少必需依赖")
	}
	return &Service{repository: repository, routes: routes, browsers: browsers, restarter: restarter, checker: checker}, nil
}

// List 返回用户的全部代理。
func (s *Service) List(ctx context.Context, userID int64) ([]Proxy, error) {
	return s.repository.List(ctx, userID)
}

// Create 新建代理，可同时转入账号；转入的账号会被重启以使用新代理。
func (s *Service) Create(ctx context.Context, input Input, accountIDs []string) (Proxy, ChangeResult, error) {
	// err 保存其失败原因，非空表示 validateInput 调用失败。
	if err := validateInput(input, true); err != nil {
		return Proxy{}, ChangeResult{}, err
	}
	if len(accountIDs) > maxBatchAccounts {
		return Proxy{}, ChangeResult{}, fmt.Errorf("%w: 一次最多转入 %d 个账号", ErrInvalid, maxBatchAccounts)
	}
	if hasBlankID(accountIDs) {
		return Proxy{}, ChangeResult{}, fmt.Errorf("%w: 账号标识不能为空", ErrInvalid)
	}
	s.mu.Lock()
	// proxy 保存 s.repository.Create 的返回值；err 保存其失败原因，非空表示 s.repository.Create 调用失败。
	proxy, err := s.repository.Create(ctx, input, accountIDs)
	s.mu.Unlock()
	if err != nil {
		return Proxy{}, ChangeResult{}, err
	}
	// 创建时转入的账号即为受影响账号；未转入账号时没有账号需要重启，但仍刷新路由。
	return proxy, s.applyChange(ctx, input.UserID, accountIDs), nil
}

// Update 更新代理参数；绑定在该代理上的账号会被重启以使用新参数。
func (s *Service) Update(ctx context.Context, proxyID int64, input Input) (Proxy, ChangeResult, error) {
	// err 保存其失败原因，非空表示 validateInput 调用失败。
	if err := validateInput(input, false); err != nil {
		return Proxy{}, ChangeResult{}, err
	}
	s.mu.Lock()
	// before 是更新前的连接参数；读取失败时 beforeErr 非空，按“已变化”保守处理。
	before, beforeErr := s.repository.Endpoint(ctx, input.UserID, proxyID)
	// proxy 保存 s.repository.Update 的返回值；err 保存其失败原因，非空表示 s.repository.Update 调用失败。
	proxy, err := s.repository.Update(ctx, proxyID, input)
	if err != nil {
		s.mu.Unlock()
		return Proxy{}, ChangeResult{}, err
	}
	// accountIDs 保存 s.repository.AccountIDsForProxy 的返回值；err 保存其失败原因，非空表示其调用失败。
	accountIDs, err := s.repository.AccountIDsForProxy(ctx, input.UserID, proxyID)
	s.mu.Unlock()
	if err != nil {
		// 参数已保存但无法确定受影响账号：整体重载路由，账号保持旧运行时直到下次重启，同时提示路由待确认。
		result := s.applyChange(ctx, input.UserID, nil)
		result.RoutesPending = true
		return proxy, result, nil
	}
	// after 是更新后的连接参数；只改名称等不影响出站的字段时不重启账号，避免无谓的批量重连与 MTOP 请求。
	after, afterErr := s.repository.Endpoint(ctx, input.UserID, proxyID)
	if beforeErr == nil && afterErr == nil && before == after {
		accountIDs = nil
	}
	return proxy, s.applyChange(ctx, input.UserID, accountIDs), nil
}

// Delete 删除空代理；仍有账号时返回 ErrInUse。
func (s *Service) Delete(ctx context.Context, userID, proxyID int64) error {
	s.mu.Lock()
	// err 保存其失败原因，非空表示 s.repository.Delete 调用失败。
	err := s.repository.Delete(ctx, userID, proxyID)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// 被删除的代理没有账号，路由刷新失败也没有账号需要隔离，后台重试会补齐。
	s.applyChange(ctx, userID, nil)
	return nil
}

// hasBlankID 报告列表里是否有空白账号标识；空标识若被静默跳过，调用方会误以为转移成功。
func hasBlankID(ids []string) bool {
	// id 是遍历列表时的当前账号标识。
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return true
		}
	}
	return false
}

// Assign 把账号批量转入代理（proxyID 为 nil 表示转回直连）；实际变化的账号会被重启。
func (s *Service) Assign(ctx context.Context, userID int64, accountIDs []string, proxyID *int64) (ChangeResult, error) {
	if len(accountIDs) == 0 {
		return ChangeResult{}, fmt.Errorf("%w: 请选择要转移的账号", ErrInvalid)
	}
	if len(accountIDs) > maxBatchAccounts {
		return ChangeResult{}, fmt.Errorf("%w: 一次最多转移 %d 个账号", ErrInvalid, maxBatchAccounts)
	}
	if hasBlankID(accountIDs) {
		return ChangeResult{}, fmt.Errorf("%w: 账号标识不能为空", ErrInvalid)
	}
	s.mu.Lock()
	// changed 保存 s.repository.AssignAccounts 的返回值；err 保存其失败原因，非空表示其调用失败。
	changed, err := s.repository.AssignAccounts(ctx, userID, accountIDs, proxyID)
	s.mu.Unlock()
	if err != nil {
		return ChangeResult{}, err
	}
	return s.applyChange(ctx, userID, changed), nil
}

// BlockAccount 在扫码凭证写入之前立即隔离账号：从此刻到新绑定经 Bind 生效之间，该账号的任何出站都会失败而不是直连。
func (s *Service) BlockAccount(accountID string) {
	s.routes.Hold([]string{accountID}, qrBindHoldTTL)
}

// ReleaseAccount 解除 BlockAccount 的隔离并刷新路由；刷新失败时转为后台自动重试的普通隔离。
func (s *Service) ReleaseAccount(accountID string) {
	s.routes.Release([]string{accountID})
	s.mu.Lock()
	defer s.mu.Unlock()
	// err 保存路由刷新错误；失败时账号保持隔离并由后台重试恢复。
	if err := s.routes.Reload(context.Background()); err != nil {
		s.routes.Block([]string{accountID}, "出站路由刷新失败")
	}
}

// Bind 把单个账号绑定到代理（proxyID 为 nil 表示直连）并让出站路由生效，但不重启账号运行时。
//
// 供扫码登录在启动运行时之前调用：账号随后由登录后续动作启动或重启，届时已使用新路由；
// 路由刷新失败时返回错误并保持账号被隔离，调用方必须放弃启动，避免账号以本机 IP 连接。
func (s *Service) Bind(ctx context.Context, userID int64, accountID string, proxyID *int64) error {
	if strings.TrimSpace(accountID) == "" {
		// 空标识不对应任何账号：仓储不会绑定任何东西，却会返回成功，调用方会误以为绑定生效。
		return fmt.Errorf("%w: 账号标识不能为空", ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// changed 保存 s.repository.AssignAccounts 的返回值；err 保存其失败原因，非空表示其调用失败。
	changed, err := s.repository.AssignAccounts(ctx, userID, []string{accountID}, proxyID)
	if err != nil {
		// 绑定未能写入：转为可自动恢复的普通隔离，后台重试后按账号原有绑定放行（不会直连新选择）。
		s.routes.Release([]string{accountID})
		s.routes.Block([]string{accountID}, "代理绑定写入失败")
		return err
	}
	// 绑定已提交：解除窗口隔离后刷新，新路由表不再带隔离。
	s.routes.Release([]string{accountID})
	// err 保存其失败原因，非空表示 s.routes.Reload 调用失败。
	if err := s.routes.Reload(ctx); err != nil {
		s.routes.Block([]string{accountID}, "出站路由刷新失败")
		return fmt.Errorf("刷新出站路由失败: %w", err)
	}
	if len(changed) > 0 && s.browsers != nil {
		s.browsers.EvictAccounts(changed)
	}
	return nil
}

// Endpoint 返回代理的完整连接参数（含密码），仅供构造扫码会话出站客户端的组合层使用，禁止序列化或记录。
func (s *Service) Endpoint(ctx context.Context, userID, proxyID int64) (Endpoint, error) {
	return s.repository.Endpoint(ctx, userID, proxyID)
}

// ProxyIDForAccount 返回账号绑定的代理；直连返回 nil。
func (s *Service) ProxyIDForAccount(ctx context.Context, userID int64, accountID string) (*int64, error) {
	return s.repository.ProxyIDForAccount(ctx, userID, accountID)
}

// Test 通过代理做一次连通性探测并保存结果；不访问闲鱼接口。
func (s *Service) Test(ctx context.Context, userID, proxyID int64) (Proxy, error) {
	// endpoint 保存 s.repository.Endpoint 的返回值；err 保存其失败原因，非空表示 s.repository.Endpoint 调用失败。
	endpoint, err := s.repository.Endpoint(ctx, userID, proxyID)
	if err != nil {
		return Proxy{}, err
	}
	return s.repository.RecordCheck(ctx, userID, proxyID, s.checker.Check(ctx, endpoint))
}

// applyChange 在数据库提交后让变更生效：刷新路由 → 驱逐浏览器 → 在锁外逐个重启受影响账号；变更本身已提交，因此从不返回错误。
//
// 路由刷新失败时受影响账号被隔离（出站失败即停）并由后台重试恢复，结果带 RoutesPending；账号仍会重启，
// 重启后的连接会因隔离而以“代理不可用”告警，不会使用过期路由直连。
func (s *Service) applyChange(ctx context.Context, userID int64, accountIDs []string) ChangeResult {
	// result 是构造出的 ChangeResult 值，供后续调用与断言使用。
	result := ChangeResult{Affected: append([]string(nil), accountIDs...)}
	s.mu.Lock()
	// err 保存路由刷新错误；刷新与隔离在同一临界区内，避免被另一次变更交错。
	if err := s.routes.Reload(ctx); err != nil {
		s.routes.Block(accountIDs, "出站路由刷新失败")
		result.RoutesPending = true
	}
	s.mu.Unlock()
	if len(accountIDs) == 0 {
		return result
	}
	if s.browsers != nil {
		s.browsers.EvictAccounts(accountIDs)
	}
	if s.restarter == nil {
		return result
	}
	// consecutive 是连续重启失败次数；达到 maxConsecutiveRestartFailures 说明账号/平台状态异常（含风控），停止本批剩余重启。
	consecutive := 0
	// index 是账号在批次中的序号，accountID 是当前账号。
	for index, accountID := range accountIDs {
		// 单次变更的重启数量与失败都有硬上限：超出部分不重启，留待用户之后手动处理，避免批量 MTOP 扇出。
		if index >= maxRestartsPerChange || consecutive >= maxConsecutiveRestartFailures {
			result.RestartFailures = append(result.RestartFailures, RestartFailure{AccountID: accountID, Message: "未重启：单次变更的重启已达上限或连续失败，请稍后在账号管理中重启该账号"})
			continue
		}
		if index > 0 {
			time.Sleep(restartInterval) // 账号之间错开重连，避免同一新出口 IP 同时涌入大量连接
		}
		// 变更已提交，重启必须跑完：脱离请求取消（客户端断开不应让账号留在旧出口），但保留 Context 取值。
		if err := s.restarter.RestartEnabled(context.WithoutCancel(ctx), userID, accountID); err != nil {
			consecutive++
			result.RestartFailures = append(result.RestartFailures, RestartFailure{AccountID: accountID, Message: err.Error()})
			continue
		}
		consecutive = 0
	}
	return result
}

// validateInput 校验代理输入；create 为 true 时按新建规则（密码可选）处理。
func validateInput(input Input, create bool) error {
	// name 是去空白后的名称。
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > maxNameRunes {
		return fmt.Errorf("%w: 名称不能为空且不能超过 %d 个字符", ErrInvalid, maxNameRunes)
	}
	switch input.Scheme {
	case "http", "https", "socks5":
	default:
		return fmt.Errorf("%w: 协议仅支持 http、https、socks5", ErrInvalid)
	}
	if len(input.Host) > 255 {
		return fmt.Errorf("%w: 主机名过长", ErrInvalid)
	}
	if input.Host == "" || input.Host != strings.TrimSpace(input.Host) || strings.ContainsAny(input.Host, "/\\@?#[] \t\r\n") {
		return fmt.Errorf("%w: 主机地址格式不正确", ErrInvalid)
	}
	if input.Port < 1 || input.Port > 65535 {
		return fmt.Errorf("%w: 端口必须在 1-65535 之间", ErrInvalid)
	}
	if len(input.Username) > maxCredentialBytes || (input.Password != nil && len(*input.Password) > maxCredentialBytes) {
		return fmt.Errorf("%w: 用户名和密码不能超过 %d 字节", ErrInvalid, maxCredentialBytes)
	}
	if input.ClearPassword && input.Password != nil && *input.Password != "" {
		return fmt.Errorf("%w: 不能同时设置并清空密码", ErrInvalid)
	}
	if input.Password != nil && *input.Password != "" && input.Username == "" && create {
		return fmt.Errorf("%w: 设置密码时必须同时设置用户名", ErrInvalid)
	}
	// literalIP 是主机为 IP 字面量时的解析结果；链路本地、云元数据等始终被拒绝的地址在保存时就拒绝，拨号时仍会再次校验。
	if literalIP := net.ParseIP(input.Host); literalIP != nil && netguard.ProxyHostAlwaysDenied(literalIP) {
		return fmt.Errorf("%w: 代理地址不被允许（链路本地、云元数据、未指定、组播或保留地址）", ErrInvalid)
	}
	if net.ParseIP(input.Host) == nil && strings.Contains(input.Host, ":") {
		return fmt.Errorf("%w: 主机地址不应包含端口，请在端口栏填写", ErrInvalid)
	}
	return nil
}

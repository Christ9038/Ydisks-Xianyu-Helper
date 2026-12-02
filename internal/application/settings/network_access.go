package settings

import (
	"context"
	"errors"
	"net"
	"strings"
)

// AllowLANAccessKey 是“允许局域网访问”开关的系统设置键。
// 该键只能经专用的网络访问用例读写，通用系统设置接口不读出也不写入它。
const AllowLANAccessKey = "allow_lan_access"

// ErrNetworkAccessNotConfigurable 表示当前部署方式不支持切换监听范围（例如 Docker 或命令行启动）。
var ErrNetworkAccessNotConfigurable = errors.New("当前部署方式不支持切换局域网访问")

// ErrReservedSettingKey 表示调用方试图经通用系统设置接口写入专用设置键。
var ErrReservedSettingKey = errors.New("allow_lan_access 只能通过局域网访问设置修改")

// IsReservedSettingKey 判断设置键是否由专用用例独占；首尾空白不能绕过判断。
func IsReservedSettingKey(key string) bool {
	return strings.EqualFold(strings.TrimSpace(key), AllowLANAccessKey)
}

// IsLoopbackListenAddress 判断监听地址是否只接收本机连接；空主机、通配地址和无法解析的地址都视为否。
func IsLoopbackListenAddress(address string) bool {
	// host、splitErr 是监听地址的主机部分与解析错误。
	host, _, splitErr := net.SplitHostPort(strings.TrimSpace(address))
	if splitErr != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	// ip 是可判断 loopback 属性的地址；主机名解析为 nil。
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ResolveListenAddress 按已保存的开关值决定实际监听地址。
// 只有原地址仅限本机且 stored 为 true 时才改为监听全部网卡（Go 对 0.0.0.0 使用双栈通配监听），端口保持不变；其余情况原样返回。
func ResolveListenAddress(address, stored string) string {
	if !isEnabledValue(stored) || !IsLoopbackListenAddress(address) {
		return address
	}
	// port、splitErr 是原监听端口与解析错误；能通过 loopback 判断的地址一定可解析。
	_, port, splitErr := net.SplitHostPort(strings.TrimSpace(address))
	if splitErr != nil {
		return address
	}
	return net.JoinHostPort("0.0.0.0", port)
}

// isEnabledValue 判断持久化的开关文本是否为开启。
func isEnabledValue(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "true")
}

// NetworkAccessRepository 是局域网访问用例所需的最小持久化能力。
type NetworkAccessRepository interface {
	// GetSystem 读取指定系统设置；不存在时返回空字符串。
	GetSystem(ctx context.Context, key string) (string, error)
	// SetSystem 保存一项普通系统设置。
	SetSystem(ctx context.Context, key, value string) error
}

// NetworkAccessRuntime 是进程启动时确定、运行期间不变的监听事实。
type NetworkAccessRuntime struct {
	// Configurable 表示本部署由桌面安装包启动且允许用户切换监听范围。
	Configurable bool
	// ListenAddress 是本进程实际使用的监听地址。
	ListenAddress string
}

// NetworkAccess 是局域网访问设置的应用层视图。
type NetworkAccess struct {
	// Configurable 为 false 时界面不得展示开关，写入会被拒绝。
	Configurable bool
	// AllowLANAccess 是已保存、下次启动生效的开关值；不可配置时恒为 false。
	AllowLANAccess bool
	// ListenAddress 是当前实际监听地址。
	ListenAddress string
	// RestartRequired 表示已保存的值与当前监听范围不一致，需要重启服务。
	RestartRequired bool
}

// NetworkAccessService 编排局域网访问开关的读取与保存。
type NetworkAccessService struct {
	// repository 保存开关值。
	repository NetworkAccessRepository
	// runtime 是构造后只读的监听事实。
	runtime NetworkAccessRuntime
}

// NewNetworkAccessService 构造局域网访问用例；持久化能力缺失时失败。
func NewNetworkAccessService(repository NetworkAccessRepository, runtime NetworkAccessRuntime) (*NetworkAccessService, error) {
	if repository == nil {
		return nil, errors.New("局域网访问设置仓储不能为空")
	}
	return &NetworkAccessService{repository: repository, runtime: runtime}, nil
}

// Get 返回当前部署的局域网访问状态；不可配置的部署不读取数据库。
func (s *NetworkAccessService) Get(ctx context.Context) (NetworkAccess, error) {
	// view 先填入与持久化无关的运行事实。
	view := NetworkAccess{Configurable: s.runtime.Configurable, ListenAddress: s.runtime.ListenAddress}
	if !s.runtime.Configurable {
		return view, nil
	}
	// stored、err 是已保存的开关文本与读取错误。
	stored, err := s.repository.GetSystem(ctx, AllowLANAccessKey)
	if err != nil {
		return NetworkAccess{}, err
	}
	view.AllowLANAccess = isEnabledValue(stored)
	view.RestartRequired = view.AllowLANAccess == IsLoopbackListenAddress(s.runtime.ListenAddress)
	return view, nil
}

// Set 保存开关值并返回保存后的状态；新的监听范围在服务重启后生效。
func (s *NetworkAccessService) Set(ctx context.Context, allow bool) (NetworkAccess, error) {
	if !s.runtime.Configurable {
		return NetworkAccess{}, ErrNetworkAccessNotConfigurable
	}
	// value 是持久化使用的布尔文本。
	value := "false"
	if allow {
		value = "true"
	}
	// err 是开关写入错误。
	if err := s.repository.SetSystem(ctx, AllowLANAccessKey, value); err != nil {
		return NetworkAccess{}, err
	}
	return NetworkAccess{
		Configurable: true, AllowLANAccess: allow, ListenAddress: s.runtime.ListenAddress,
		RestartRequired: allow == IsLoopbackListenAddress(s.runtime.ListenAddress),
	}, nil
}

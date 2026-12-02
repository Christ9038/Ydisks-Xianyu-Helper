package settings

import (
	"context"
	"errors"
	"testing"
)

// networkAccessRepositoryStub 是可注入读写错误的内存开关仓储。
type networkAccessRepositoryStub struct {
	// value 是当前保存的开关文本。
	value string
	// getErr、setErr 分别是读取与写入要返回的错误。
	getErr, setErr error
}

// GetSystem 返回预置值或读取错误。
func (s *networkAccessRepositoryStub) GetSystem(context.Context, string) (string, error) {
	return s.value, s.getErr
}

// SetSystem 记录写入值或返回写入错误。
func (s *networkAccessRepositoryStub) SetSystem(_ context.Context, _, value string) error {
	if s.setErr != nil {
		return s.setErr
	}
	s.value = value
	return nil
}

// TestResolveListenAddressLAN 验证只有仅本机地址且开关开启时才改为监听全部网卡。
func TestResolveListenAddressLAN(t *testing.T) {
	// testCase 是原地址、保存值与期望地址的组合。
	for _, testCase := range []struct{ address, stored, want string }{
		{"127.0.0.1:59188", "true", "0.0.0.0:59188"},
		{"localhost:59188", " TRUE ", "0.0.0.0:59188"},
		{"[::1]:59188", "true", "0.0.0.0:59188"},
		{"127.0.0.1:59188", "false", "127.0.0.1:59188"},
		{"127.0.0.1:59188", "", "127.0.0.1:59188"},
		{":59188", "false", ":59188"},
		{"192.168.1.2:59188", "true", "192.168.1.2:59188"},
		{"invalid", "true", "invalid"},
	} {
		// got 是实际决定的监听地址。
		if got := ResolveListenAddress(testCase.address, testCase.stored); got != testCase.want {
			t.Errorf("ResolveListenAddress(%q,%q)=%q want %q", testCase.address, testCase.stored, got, testCase.want)
		}
	}
}

// TestNetworkAccessServiceLAN 覆盖可配置与不可配置部署的读写、重启提示和仓储错误。
func TestNetworkAccessServiceLAN(t *testing.T) {
	// ctx 是测试调用上下文。
	ctx := context.Background()
	// err 是缺少仓储时应返回的构造错误。
	if _, err := NewNetworkAccessService(nil, NetworkAccessRuntime{}); err == nil {
		t.Fatal("缺少仓储时应构造失败")
	}
	// repository 预置已开启，用于证明不可配置部署不会读出该值。
	repository := &networkAccessRepositoryStub{value: "true"}
	// docker 模拟 Docker 与命令行部署。
	docker, _ := NewNetworkAccessService(repository, NetworkAccessRuntime{ListenAddress: ":59188"})
	// view、err 是不可配置部署的读取结果。
	view, err := docker.Get(ctx)
	if err != nil || view.Configurable || view.AllowLANAccess || view.RestartRequired {
		t.Fatalf("docker view=%+v err=%v", view, err)
	}
	if _, err = docker.Set(ctx, false); !errors.Is(err, ErrNetworkAccessNotConfigurable) || repository.value != "true" {
		t.Fatalf("docker set err=%v value=%q", err, repository.value)
	}

	repository.value = ""
	// desktop 模拟仅本机监听启动的桌面服务。
	desktop, _ := NewNetworkAccessService(repository, NetworkAccessRuntime{Configurable: true, ListenAddress: "127.0.0.1:59188"})
	view, err = desktop.Get(ctx)
	if err != nil || !view.Configurable || view.AllowLANAccess || view.RestartRequired {
		t.Fatalf("desktop default=%+v err=%v", view, err)
	}
	view, err = desktop.Set(ctx, true)
	if err != nil || !view.AllowLANAccess || !view.RestartRequired || repository.value != "true" {
		t.Fatalf("desktop enable=%+v err=%v", view, err)
	}
	view, err = desktop.Set(ctx, false)
	if err != nil || view.RestartRequired || repository.value != "false" {
		t.Fatalf("desktop disable=%+v err=%v", view, err)
	}
	// opened 模拟重启后已监听全部网卡的桌面服务。
	opened, _ := NewNetworkAccessService(repository, NetworkAccessRuntime{Configurable: true, ListenAddress: "0.0.0.0:59188"})
	view, err = opened.Get(ctx)
	if err != nil || !view.RestartRequired {
		t.Fatalf("关闭后未重启应提示重启: %+v err=%v", view, err)
	}

	repository.getErr, repository.setErr = errors.New("read"), errors.New("write")
	if _, err = desktop.Get(ctx); err == nil {
		t.Fatal("读取错误应返回")
	}
	if _, err = desktop.Set(ctx, true); err == nil {
		t.Fatal("写入错误应返回")
	}
}

// TestReservedLANSettingKey 验证通用写入口不能绕过专用用例修改开关。
func TestReservedLANSettingKey(t *testing.T) {
	if !IsReservedSettingKey(" Allow_LAN_Access ") || IsReservedSettingKey("log_level") {
		t.Fatal("保留键判断错误")
	}
}

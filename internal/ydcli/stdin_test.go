package ydcli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInterruptedStdinReturns 验证等待标准输入时取消能结束命令且不写配置。
func TestInterruptedStdinReturns(t *testing.T) {
	// args 是会读取标准输入的命令。
	for _, args := range [][]string{{"auth", "login"}, {"events", "verify"}, {"api", "POST", "/api/v1/x", "--file", "-"}} {
		// reader、writer 构造永不结束的输入。
		reader, writer := io.Pipe()
		// ctx、cancel 模拟中断信号。
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		// config 是不应被创建的配置文件路径。
		config := filepath.Join(t.TempDir(), "config.json")
		// errOut 收集错误输出。
		var errOut bytes.Buffer
		// code 是退出码。
		code := Run(ctx, args, Environment{
			Stdin: reader, Stdout: io.Discard, Stderr: &errOut,
			// Getenv 提供配置路径与验签密钥。
			Getenv: func(key string) string { return map[string]string{EnvConfig: config, EnvEventSecret: "s"}[key] },
		})
		_ = writer.Close()
		if code == ExitOK || !strings.Contains(errOut.String(), errInterrupted.Error()) {
			t.Fatalf("%v: code=%d stderr=%s", args, code, errOut.String())
		}
		// err 应表明配置文件不存在。
		if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%v: 取消后写出了配置: %v", args, err)
		}
	}
}

// TestInteractiveLogin 验证终端登录的提示、保存、取消与地址预校验。
func TestInteractiveLogin(t *testing.T) {
	// config 是临时配置文件路径。
	config := filepath.Join(t.TempDir(), "config.json")
	// attempt 以给定隐藏输入结果执行登录，返回退出码、标准错误和读取次数。
	attempt := func(content string, readErr error, args ...string) (int, string, int) {
		// errOut 收集提示与错误。
		var errOut bytes.Buffer
		// reads 是隐藏输入的调用次数。
		reads := 0
		// code 是退出码。
		code := Run(context.Background(), append([]string{"auth", "login"}, args...), Environment{
			Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &errOut,
			// Getenv 只提供配置路径。
			Getenv: func(key string) string { return map[string]string{EnvConfig: config}[key] },
			// ReadSecret 模拟终端隐藏输入。
			ReadSecret: func(context.Context) ([]byte, error) { reads++; return []byte(content), readErr },
		})
		if strings.Contains(errOut.String(), testToken) {
			t.Fatal("访问令牌泄漏到输出")
		}
		return code, errOut.String(), reads
	}
	// code、output 是取消场景的退出码与错误输出。
	if code, output, _ := attempt("", errInterrupted); code != ExitFailure || !strings.Contains(output, errInterrupted.Error()) {
		t.Fatalf("cancel: %d %s", code, output)
	}
	// code、reads 是非法地址场景的退出码与读取次数。
	if code, _, reads := attempt(testToken, nil, "--url", "nope"); code != ExitUsage || reads != 0 {
		t.Fatalf("bad url: %d reads=%d", code, reads)
	}
	// code、output、reads 是成功场景的退出码、提示与读取次数。
	if code, output, reads := attempt(testToken, nil); code != ExitOK || reads != 1 || !strings.Contains(output, DefaultURL) {
		t.Fatalf("login: %d %s", code, output)
	}
	// stored、err 保存写入的配置及读取错误。
	stored, err := readConfigFile(config)
	if err != nil || stored.Token != testToken || stored.URL != DefaultURL {
		t.Fatalf("config: url=%s err=%v", stored.URL, err)
	}
}

// TestTerminalSecretReaderRejectsFile 验证非终端输入不启用隐藏读取。
func TestTerminalSecretReaderRejectsFile(t *testing.T) {
	// file、err 是普通文件输入及创建错误。
	file, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if TerminalSecretReader(file) != nil {
		t.Fatal("普通文件不应按终端处理")
	}
}

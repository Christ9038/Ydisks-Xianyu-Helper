// Command ydxianyu-cli 是面向 AI Agent 与运维脚本的管理 API 命令行客户端。
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"xianyu-go/internal/ydcli"
)

// version 是发布构建经 -ldflags "-X main.version=..." 注入的 CLI 版本号。
var version = "dev"

// main 绑定进程信号与标准流后执行一条命令，并以其退出码结束进程。
func main() {
	// ctx、stop 在收到中断或终止信号时取消正在进行的请求。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// code 是命令退出码。
	code := ydcli.Run(ctx, os.Args[1:], ydcli.Environment{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv, Version: version, ReadSecret: ydcli.TerminalSecretReader(os.Stdin)})
	stop()
	os.Exit(code)
}

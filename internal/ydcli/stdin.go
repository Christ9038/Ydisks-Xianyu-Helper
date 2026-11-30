package ydcli

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/term"
)

// errInterrupted 表示等待输入期间收到中断或终止信号。
var errInterrupted = errors.New("已取消")

// readOutcome 是一次后台读取的结果。
type readOutcome struct {
	// content 是读到的字节，可能是敏感的访问令牌。
	content []byte
	// err 是读取错误。
	err error
}

// awaitRead 在后台执行阻塞读取 read，ctx 取消时立即返回 errInterrupted。
// 被放弃的读取 goroutine 无法中断，只随进程退出结束；命令行进程取消后即退出。
func awaitRead(ctx context.Context, read func() ([]byte, error)) ([]byte, error) {
	// done 带缓冲，保证放弃读取后后台 goroutine 的发送不会阻塞。
	done := make(chan readOutcome, 1)
	go func() {
		// content、err 是本次读取结果。
		content, err := read()
		done <- readOutcome{content: content, err: err}
	}()
	select {
	case <-ctx.Done():
		return nil, errInterrupted
	// outcome 是后台读取完成后交回的结果。
	case outcome := <-done:
		return outcome.content, outcome.err
	}
}

// cancellableReader 让标准输入的阻塞读取响应命令的取消信号。
type cancellableReader struct {
	// ctx 是本次命令的生命周期。
	ctx context.Context
	// source 是底层输入流。
	source io.Reader
}

// Read 从底层输入读取到 buffer；取消后返回 errInterrupted 且不再写 buffer。
func (r cancellableReader) Read(buffer []byte) (int, error) {
	// chunk 是后台读取专用缓冲，避免被放弃的读取继续写调用方内存。
	chunk := make([]byte, len(buffer))
	// content、err 保存读到的内容及错误。
	content, err := awaitRead(r.ctx, func() ([]byte, error) {
		// count、readErr 是底层读取的字节数及错误。
		count, readErr := r.source.Read(chunk)
		return chunk[:count], readErr
	})
	return copy(buffer, content), err
}

// TerminalSecretReader 在 input 是交互终端时返回不回显的单行读取函数，否则返回 nil。
// 返回的函数在 ctx 取消时恢复终端回显后返回错误。
func TerminalSecretReader(input *os.File) func(ctx context.Context) ([]byte, error) {
	// descriptor 是输入流的文件描述符。
	descriptor := int(input.Fd())
	if !term.IsTerminal(descriptor) {
		return nil
	}
	// 返回的函数读取一行敏感输入；ctx 是本次命令的生命周期。
	return func(ctx context.Context) ([]byte, error) {
		// state、err 保存读取前的终端状态及查询错误。
		state, err := term.GetState(descriptor)
		if err != nil {
			return nil, err
		}
		// content、readErr 保存输入内容及读取错误。
		content, readErr := awaitRead(ctx, func() ([]byte, error) { return term.ReadPassword(descriptor) })
		if errors.Is(readErr, errInterrupted) {
			// 被放弃的读取仍处于关闭回显状态，必须在退出前恢复。
			_ = term.Restore(descriptor, state)
		}
		return content, readErr
	}
}

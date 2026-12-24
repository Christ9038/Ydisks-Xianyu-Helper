package mtop

import (
	"context"
	"time"
	"unicode/utf8"
)

// truncate 封装truncate业务协调。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// 截断点退回到完整字符边界，避免把中文切成无效 UTF-8 后写入日志、响应或 PostgreSQL 时失败。
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

// sleepCtx 封装sleepCtx业务协调。
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	// t 用于本次流程后续判断的t
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

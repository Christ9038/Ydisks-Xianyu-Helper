package server

import "time"

// allow 只读检查 ip 与 principal 是否未达上限，供测试断言计数状态。
func (l *loginFailureLimiter) allow(ip, principal string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.allowedLocked(ip, principal, now)
}

// failure 直接记录一次失败，供测试构造计数状态。
func (l *loginFailureLimiter) failure(ip, principal string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.countLocked(ip, principal, now)
}

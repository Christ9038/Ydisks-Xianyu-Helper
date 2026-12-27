package egress

import "testing"

// TestPoolTransportKeepsIdleConnections 验证代理传输放宽了单主机空闲连接数并保留空闲超时，连续上传可复用长连接。
func TestPoolTransportKeepsIdleConnections(t *testing.T) {
	// pool 是新建的隧道 Transport 缓存。
	pool := NewPool()
	// ep 是一个合法的 SOCKS5 端点，用于取出缓存的 Transport。
	ep := Endpoint{Scheme: SchemeSOCKS5, Host: "127.0.0.1", Port: 1080}
	// transport 是该端点对应的 Transport。
	transport := pool.Transport(ep)
	if transport.MaxIdleConnsPerHost != idleConnsPerHost {
		t.Fatalf("单主机空闲连接数=%d 期望 %d", transport.MaxIdleConnsPerHost, idleConnsPerHost)
	}
	if transport.IdleConnTimeout <= 0 {
		t.Fatalf("空闲连接超时必须为正数: %v", transport.IdleConnTimeout)
	}
	// again 是同一端点第二次取出的 Transport，必须与首次相同才能保持连接池。
	again := pool.Transport(ep)
	if again != transport {
		t.Fatal("同一端点必须复用同一个 Transport 才能保持连接池")
	}
	if idleConnsPerHost < 4 {
		t.Fatalf("单主机空闲连接数过低会导致连接随用随关: %d", idleConnsPerHost)
	}
}

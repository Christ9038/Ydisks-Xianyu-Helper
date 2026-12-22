package netguard

import (
	"fmt"
	"net/netip"
	"strings"
)

// ParseTrustedProxies 解析逗号分隔的 IP 或 CIDR 列表；空文本返回空列表，任一项无效时整体报错，避免静默放宽或失效。
func ParseTrustedProxies(raw string) ([]netip.Prefix, error) {
	// prefixes 是按输入顺序解析的网段。
	var prefixes []netip.Prefix
	// field 是当前一项配置。
	for _, field := range strings.Split(raw, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		// addr、addrErr 尝试按单个 IP 解析。
		if addr, addrErr := netip.ParseAddr(field); addrErr == nil {
			addr = addr.Unmap().WithZone("")
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		// prefix、prefixErr 按 CIDR 解析。
		prefix, prefixErr := netip.ParsePrefix(field)
		if prefixErr != nil {
			return nil, fmt.Errorf("可信代理地址 %q 不是有效的 IP 或 CIDR", field)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

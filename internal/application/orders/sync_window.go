package orders

import "time"

const (
	// SoldOrderSyncMaxAge 是订单列表同步处理订单的最长下单距今时间。卖家订单接口不返回全量历史，
	// 超出范围的订单同步时既不写入也不更新，两条平台接口路径规则一致。
	SoldOrderSyncMaxAge = 60 * 24 * time.Hour
	// soldOrderCleanupMaxAge 是缺失订单清理覆盖的最长下单距今时间；比同步范围少一天，
	// 避免边界时刻、时区与时间文本格式差异让同步范围外的本地订单被误删。
	soldOrderCleanupMaxAge = SoldOrderSyncMaxAge - 24*time.Hour
)

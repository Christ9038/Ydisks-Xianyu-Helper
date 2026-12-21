package automation

import (
	"context"
	"strings"
)

// itemTitleSummary 返回去首尾空白后的本地商品标题，供自动发货成功通知展示。
// 仅读取商品标题而不读取默认展示价，避免多规格商品将默认价误展示为成交价；
// 查询失败或字段为空时返回空串，调用方回退到默认通知格式，不阻塞通知链路。
func (c *Center) itemTitleSummary(ctx context.Context, accountID, itemID string) string {
	if c == nil || c.store == nil || c.store.Items == nil {
		return ""
	}
	// row、err 保存本地商品记录及其查询错误；通知属于附加链路，查询失败时静默降级。
	row, err := c.store.Items.GetByCookieItem(ctx, accountID, itemID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(row.ItemTitle)
}

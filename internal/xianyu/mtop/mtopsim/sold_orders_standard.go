package mtopsim

import "strconv"

// handleSoldOrdersStandard 模拟个人号通用已售订单接口（mtop.taobao.idle.trade.sold.get），
// 按 offsetRow 分页返回平铺订单列表，支持状态码、退款中标记与完成时间 endTime 映射测试。
func (g *Gateway) handleSoldOrdersStandard(acct *account, data map[string]any) ([]string, any) {
	// sold 保存当前卖家的全部订单，按创建时间倒序。
	var sold []*Order
	// index 从最新订单向最早订单遍历。
	for index := len(g.orderSeq) - 1; index >= 0; index-- {
		// order 是当前遍历到的订单。
		if order := g.orders[g.orderSeq[index]]; order.SellerID == acct.UserID {
			sold = append(sold, order)
		}
	}
	// pageSize 是单页条数；standard 平台固定上限 10 条，测试显式传更小值时按更小值分页。
	pageSize := dataInt(data, "rowsPerPage", 10)
	if pageSize < 1 || pageSize > 10 {
		pageSize = 10
	}
	// offsetRow 是平铺接口优先采用的起始偏移量。
	offsetRow := dataInt(data, "offsetRow", 0)
	if offsetRow < 0 {
		offsetRow = 0
	}
	if offsetRow > len(sold) {
		offsetRow = len(sold)
	}
	// end 是本页切片的结束下标。
	end := offsetRow + pageSize
	if end > len(sold) {
		end = len(sold)
	}
	// items 保存本页序列化后的平铺订单条目。
	items := make([]any, 0, end-offsetRow)
	// order 是本页中的单笔订单。
	for _, order := range sold[offsetRow:end] {
		// row 是通用接口单条平铺订单对象。
		row := map[string]any{
			"bizOrderId":     order.ID,
			"auctionId":      order.ItemID,
			"buyerId":        order.BuyerID,
			"orderStatus":    order.Status.detailCode(),
			"orderStatusMsg": order.Status.soldLabel(),
			"fastRefund":     order.InRefund,
			"totalFee":       order.Amount,
			"buyAmount":      order.Quantity,
			"createTime":     strconv.FormatInt(order.CreatedAt.UnixMilli(), 10),
		}
		if !order.CompletedAt.IsZero() {
			row["endTime"] = strconv.FormatInt(order.CompletedAt.UnixMilli(), 10)
		}
		if order.Bargain {
			row["idleTradeType"] = "BARGAIN"
		}
		items = append(items, row)
	}
	return success(map[string]any{
		"items":      items,
		"nextPage":   end < len(sold),
		"totalCount": len(sold),
	})
}

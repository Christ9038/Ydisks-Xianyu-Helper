package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/textenc"
)

var (
	// ErrSaleAlreadyRecorded 表示该卡密已不在库存，且本卡密组台账中已有记录（已售或待核对），不得重复补录。
	ErrSaleAlreadyRecorded = errors.New("该卡密已有售出记录")
	// ErrSaleNotInStock 表示待补录的卡密不在当前库存中，且调用方未允许只补录台账。
	ErrSaleNotInStock = errors.New("该卡密不在当前库存中")
	// ErrSaleCardNotData 表示卡密组不是有本地库存的 data 类型，不能补录售出。
	ErrSaleCardNotData = errors.New("只有批量数据卡密组支持补录售出")
	// ErrSaleOrderNotFound 表示关联订单不存在、已删除或不属于当前用户。
	ErrSaleOrderNotFound = errors.New("关联订单不存在")
	// ErrSaleOrderStatus 表示关联订单的状态不在允许范围内。
	ErrSaleOrderStatus = errors.New("关联订单尚未发货或已取消")
	// ErrSaleCostChanged 表示批量修正提交时的范围与预览结果不一致，未做任何修改。
	ErrSaleCostChanged = errors.New("售出记录已变化")
)

// saleCorrectionChunk 是单条批量语句携带的记录标识上限，避免超过各方言的占位符限制。
const saleCorrectionChunk = 500

// ManualSale 描述一次手动补录；账号、商品和买家由订单读取，不接受调用方传入。
type ManualSale struct {
	// UserID、CardID 是卡密组所有者与卡密组标识，两者必须匹配。
	UserID, CardID int64
	// Content 是去除首尾空白后的单行卡密，不得写入日志。
	Content string
	// OrderID 是可选的关联订单号；为空时记录不计入销售统计。
	OrderID string
	// OrderStatuses 是允许关联的订单状态原始值集合。
	OrderStatuses []string
	// SoldAt 是售出时刻（Unix 秒）。
	SoldAt int64
	// CostCents 是成本快照（分）；为 nil 时取卡密组当前单位成本。
	CostCents *int64
	// AllowMissingStock 为 true 时，卡密不在库存中也写入台账。
	AllowMissingStock bool
}

// SaleCostFilter 描述批量成本修正的范围，只命中关联订单属于该用户、未删除且状态允许的记录。
type SaleCostFilter struct {
	// UserID、CardID 是必填的所有者与卡密组标识。
	UserID, CardID int64
	// SoldFrom、SoldBefore 是售出时间的左闭右开范围（Unix 秒），零表示不限；待核对记录按扣库存时间判断。
	SoldFrom, SoldBefore int64
	// OnlyZero 为 true 时只包含成本为 0 的记录。
	OnlyZero bool
	// OrderStatuses 是计入销售额的订单状态原始值集合。
	OrderStatuses []string
}

// SaleCostSummary 是批量修正范围的汇总，提交时用于确认范围没有变化。
type SaleCostSummary struct {
	// Records、Orders 是命中的记录数与去重后的订单数。
	Records, Orders int
	// OldCostCents 是这些记录当前成本的合计（分）。
	OldCostCents int64
	// Fingerprint 是命中记录标识与当前成本的摘要，任何一条记录增减或成本变化都会改变它。
	Fingerprint string
}

// saleCostRow 是批量修正命中的一条记录。
type saleCostRow struct {
	// id、costCents 是记录标识与当前成本（分）。
	id, costCents int64
	// orderID 是关联订单号，用于统计订单数。
	orderID string
}

// rowQuerier 是连接与事务共有的多行查询能力。
type rowQuerier interface {
	// QueryContext 执行返回多行的查询，结果集由调用方关闭。
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// lockOwnedCard 在 tx 内锁定 userID 拥有的卡密组行；不存在或不属于该用户时返回 ErrNotFound。
// 必须是事务的第一条语句：补录、成本修正与取卡都会写这一行，由此串行执行，后续读取也都是最新数据。
func lockOwnedCard(ctx context.Context, tx *sql.Tx, userID, cardID int64) error {
	// lockErr 保存取得行锁的错误；赋原值只为加锁，不改变任何字段。
	if _, lockErr := tx.ExecContext(ctx, `UPDATE cards SET updated_at=updated_at WHERE id=? AND user_id=?`, cardID, userID); lockErr != nil {
		return lockErr
	}
	// found 保存命中的卡密组标识；不用影响行数判断，MySQL 对未变化的行返回 0。
	var found int64
	// scanErr 保存归属确认错误。
	scanErr := tx.QueryRowContext(ctx, `SELECT id FROM cards WHERE id=? AND user_id=?`, cardID, userID).Scan(&found)
	if errors.Is(scanErr, sql.ErrNoRows) {
		return ErrNotFound
	}
	return scanErr
}

// RecordManualSale 在同一事务内把卡密移出库存并写入 sold 台账，返回记录标识以及是否从库存移除。
// 库存中有多行相同内容时只移除第一行，与自动发货逐行消费一致。不发送任何消息，也不改变订单状态。
func (c *Cards) RecordManualSale(ctx context.Context, sale ManualSale) (recordID int64, removed bool, err error) {
	// tx、beginErr 保存扣库存与记账共用的事务及开启错误。
	tx, beginErr := c.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return 0, false, beginErr
	}
	defer func() { _ = tx.Rollback() }()
	// lockErr 保存锁定卡密组的错误。
	if lockErr := lockOwnedCard(ctx, tx, sale.UserID, sale.CardID); lockErr != nil {
		return 0, false, lockErr
	}
	// record 是待写入的台账，逐步补齐卡密组快照与订单上下文。
	record := CardSaleRecord{UserID: sale.UserID, CardID: sale.CardID, Content: sale.Content, Status: SaleStatusSold,
		OrderID: sale.OrderID, CreatedAt: sale.SoldAt, Source: SaleSourceManual}
	// stock 是加锁后的库存正文。
	var stock string
	// scanErr 保存读取卡密组快照的错误。
	if scanErr := tx.QueryRowContext(ctx, `SELECT COALESCE(data_content,''),name,type,unit_cost_cents FROM cards WHERE id=?`, sale.CardID).
		Scan(&stock, &record.CardName, &record.CardType, &record.CostCents); scanErr != nil {
		return 0, false, scanErr
	}
	if record.CardType != "data" {
		return 0, false, ErrSaleCardNotData
	}
	if sale.CostCents != nil {
		record.CostCents = *sale.CostCents
	}
	if sale.OrderID != "" {
		// orderErr 保存订单归属或状态校验错误。
		if orderErr := fillManualSaleOrder(ctx, tx, sale, &record); orderErr != nil {
			return 0, false, orderErr
		}
	}
	// remaining 是移除一行后的库存；removed 表示库存中确实存在该卡密。
	remaining, removed := removeStockLine(stock, sale.Content)
	if !removed {
		// 仍在库存的卡密允许与旧台账同内容：库存可有重复行，每行都会被单独发出。只有不在库存时才按台账判重。
		// recorded、recordedErr 表示台账中是否已有该卡密及读取错误。
		recorded, recordedErr := saleContentRecorded(ctx, tx, sale.CardID, sale.Content)
		if recordedErr != nil {
			return 0, false, recordedErr
		}
		if recorded {
			return 0, false, ErrSaleAlreadyRecorded
		}
		if !sale.AllowMissingStock {
			return 0, false, ErrSaleNotInStock
		}
	}
	if removed {
		// updateErr 保存写回库存的错误；行锁已保证库存与上方读取一致。
		if _, updateErr := tx.ExecContext(ctx, `UPDATE cards SET data_content=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, remaining, sale.CardID); updateErr != nil {
			return 0, false, updateErr
		}
	}
	// id、insertErr 保存台账主键及写入错误，失败时库存一并回滚。
	id, insertErr := insertSaleRecord(ctx, tx, c.Dialect, record)
	if insertErr != nil {
		return 0, false, insertErr
	}
	// commitErr 保存事务提交错误。
	if commitErr := tx.Commit(); commitErr != nil {
		return 0, false, commitErr
	}
	return id, removed, nil
}

// saleContentRecorded 判断卡密组台账是否已有内容相同的记录；在 Go 中逐字比较，避免 MySQL 排序规则忽略大小写。
func saleContentRecorded(ctx context.Context, tx *sql.Tx, cardID int64, content string) (bool, error) {
	// rows、queryErr 保存台账内容查询结果。
	rows, queryErr := tx.QueryContext(ctx, `SELECT content FROM card_sale_records WHERE card_id=?`, cardID)
	if queryErr != nil {
		return false, queryErr
	}
	defer rows.Close()
	for rows.Next() {
		// sold 是一条台账的卡密内容。
		var sold string
		// scanErr 保存读取台账内容的错误。
		if scanErr := rows.Scan(&sold); scanErr != nil {
			return false, scanErr
		}
		if textenc.TrimLine(sold) == content {
			return true, nil
		}
	}
	return false, rows.Err()
}

// fillManualSaleOrder 校验关联订单属于该用户且状态允许，并把订单号原值、账号、商品和买家写入 record。
// 订单号必须取库中原值：MySQL 排序规则把全角与半角、大小写视为相等，而销售统计按原文逐字匹配成本。
func fillManualSaleOrder(ctx context.Context, tx *sql.Tx, sale ManualSale, record *CardSaleRecord) error {
	// status 是订单状态原始值。
	var status string
	// scanErr 保存读取订单的错误，无行时说明订单不可用。
	scanErr := tx.QueryRowContext(ctx, `SELECT o.order_id,COALESCE(o.order_status,''),o.cookie_id,COALESCE(o.item_id,''),COALESCE(o.buyer_id,'')
		FROM orders o JOIN cookies c ON c.id=o.cookie_id WHERE o.order_id=? AND c.user_id=? AND o.deleted_at IS NULL`, sale.OrderID, sale.UserID).
		Scan(&record.OrderID, &status, &record.CookieID, &record.ItemID, &record.BuyerID)
	if errors.Is(scanErr, sql.ErrNoRows) {
		return ErrSaleOrderNotFound
	}
	if scanErr != nil {
		return scanErr
	}
	for /* allowed 是一个允许关联的状态值 */ _, allowed := range sale.OrderStatuses {
		if status == allowed {
			return nil
		}
	}
	return ErrSaleOrderStatus
}

// removeStockLine 从库存正文移除第一行与 content 相同的卡密，返回剩余正文以及是否命中。
func removeStockLine(stock, content string) (string, bool) {
	// lines 是库存的有效行。
	lines := splitLines(stock)
	for /* index、line 是当前库存行的下标与内容 */ index, line := range lines {
		if textenc.TrimLine(line) == content {
			return joinLines(append(lines[:index:index], lines[index+1:]...)), true
		}
	}
	return stock, false
}

// UpdateSaleCost 修改用户某条售出记录的成本并留痕；记录不属于该卡密组或用户时返回 ErrNotFound，成本未变化时不留痕。
func (c *Cards) UpdateSaleCost(ctx context.Context, userID, cardID, recordID, costCents int64) error {
	// tx、beginErr 保存修改与留痕共用的事务及开启错误。
	tx, beginErr := c.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return beginErr
	}
	defer func() { _ = tx.Rollback() }()
	// lockErr 保存锁定卡密组的错误，用于与批量修正串行。
	if lockErr := lockOwnedCard(ctx, tx, userID, cardID); lockErr != nil {
		return lockErr
	}
	// current 是记录当前成本（分）。
	var current int64
	// scanErr 保存读取记录的错误。
	scanErr := tx.QueryRowContext(ctx, `SELECT cost_cents FROM card_sale_records WHERE id=? AND user_id=? AND card_id=?`, recordID, userID, cardID).Scan(&current)
	if errors.Is(scanErr, sql.ErrNoRows) {
		return ErrNotFound
	}
	if scanErr != nil {
		return scanErr
	}
	if current == costCents {
		return nil
	}
	// writeErr 保存留痕与修改的错误。
	if writeErr := writeSaleCosts(ctx, tx, userID, []saleCostRow{{id: recordID}}, costCents); writeErr != nil {
		return writeErr
	}
	return tx.Commit()
}

// PreviewSaleCosts 汇总批量成本修正会命中的记录，不做修改。
func (c *Cards) PreviewSaleCosts(ctx context.Context, filter SaleCostFilter) (SaleCostSummary, error) {
	// rows、err 保存命中的记录及查询错误。
	rows, err := selectSaleCosts(ctx, c.DB, filter)
	return summarizeSaleCosts(rows), err
}

// ApplySaleCosts 把范围内的记录成本改为 costCents 并逐条留痕；范围指纹与预览的 fingerprint 不一致时返回 ErrSaleCostChanged 且不修改；返回范围内的记录数。
func (c *Cards) ApplySaleCosts(ctx context.Context, filter SaleCostFilter, costCents int64, fingerprint string) (int, error) {
	// tx、beginErr 保存重新核对、留痕与修改共用的事务及开启错误。
	tx, beginErr := c.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return 0, beginErr
	}
	defer func() { _ = tx.Rollback() }()
	// lockErr 保存锁定卡密组的错误。
	if lockErr := lockOwnedCard(ctx, tx, filter.UserID, filter.CardID); lockErr != nil {
		return 0, lockErr
	}
	// rows、selectErr 保存事务内重新计算的命中记录及错误。
	rows, selectErr := selectSaleCosts(ctx, tx, filter)
	if selectErr != nil {
		return 0, selectErr
	}
	if summarizeSaleCosts(rows).Fingerprint != fingerprint {
		return 0, ErrSaleCostChanged
	}
	// changed 只保留成本确实变化的记录，避免留下无意义的痕迹。
	changed := make([]saleCostRow, 0, len(rows))
	for /* row 是一条命中的记录 */ _, row := range rows {
		if row.costCents != costCents {
			changed = append(changed, row)
		}
	}
	// writeErr 保存留痕与修改的错误。
	if writeErr := writeSaleCosts(ctx, tx, filter.UserID, changed, costCents); writeErr != nil {
		return 0, writeErr
	}
	return len(rows), tx.Commit()
}

// selectSaleCosts 读取批量修正范围内的记录；没有允许状态时返回空。
func selectSaleCosts(ctx context.Context, querier rowQuerier, filter SaleCostFilter) ([]saleCostRow, error) {
	if len(filter.OrderStatuses) == 0 {
		return nil, nil
	}
	// query 是逐步拼接的查询；值一律走占位符。
	query := `SELECT r.id,r.cost_cents,r.order_id FROM card_sale_records r
		JOIN orders o ON o.order_id=r.order_id JOIN cookies c ON c.id=o.cookie_id
		WHERE r.user_id=? AND r.card_id=? AND c.user_id=? AND o.deleted_at IS NULL
		AND o.order_status IN (?` + strings.Repeat(",?", len(filter.OrderStatuses)-1) + `)`
	// args 是与占位符一一对应的参数。
	args := []any{filter.UserID, filter.CardID, filter.UserID}
	for /* status 是一个计入销售额的订单状态 */ _, status := range filter.OrderStatuses {
		args = append(args, status)
	}
	if filter.OnlyZero {
		query += ` AND r.cost_cents=0`
	}
	if filter.SoldFrom > 0 {
		query += ` AND CASE WHEN r.sold_at>0 THEN r.sold_at ELSE r.created_at END>=?`
		args = append(args, filter.SoldFrom)
	}
	if filter.SoldBefore > 0 {
		query += ` AND CASE WHEN r.sold_at>0 THEN r.sold_at ELSE r.created_at END<?`
		args = append(args, filter.SoldBefore)
	}
	// rows、queryErr 保存命中记录的查询结果。
	rows, queryErr := querier.QueryContext(ctx, query+` ORDER BY r.id`, args...)
	if queryErr != nil {
		return nil, queryErr
	}
	defer rows.Close()
	// out 保存命中的记录。
	var out []saleCostRow
	for rows.Next() {
		// row 是当前行。
		var row saleCostRow
		// scanErr 保存读取当前行的错误。
		if scanErr := rows.Scan(&row.id, &row.costCents, &row.orderID); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// summarizeSaleCosts 统计命中记录的条数、订单数、当前成本合计与指纹。
func summarizeSaleCosts(rows []saleCostRow) SaleCostSummary {
	// summary 是累计结果。
	summary := SaleCostSummary{Records: len(rows)}
	// orders 用于按订单号去重。
	orders := make(map[string]struct{}, len(rows))
	// digest 按记录标识顺序累积摘要。
	digest := sha256.New()
	for /* row 是一条命中的记录 */ _, row := range rows {
		summary.OldCostCents += row.costCents
		orders[row.orderID] = struct{}{}
		_, _ = fmt.Fprintf(digest, "%d:%d;", row.id, row.costCents)
	}
	summary.Orders = len(orders)
	summary.Fingerprint = hex.EncodeToString(digest.Sum(nil))
	return summary
}

// writeSaleCosts 在 tx 内先按数据库现值写入留痕，再统一更新成本；调用方必须已锁定卡密组。
func writeSaleCosts(ctx context.Context, tx *sql.Tx, userID int64, rows []saleCostRow, costCents int64) error {
	// now 是本次修改的留痕时间（Unix 秒）。
	now := time.Now().UTC().Unix()
	for /* start 是当前分块的起始下标 */ start := 0; start < len(rows); start += saleCorrectionChunk {
		// chunk 是当前分块。
		chunk := rows[start:min(start+saleCorrectionChunk, len(rows))]
		// ids 是当前分块的记录标识参数。
		ids := make([]any, 0, len(chunk))
		for /* row 是分块中的一条记录 */ _, row := range chunk {
			ids = append(ids, row.id)
		}
		// where 限定当前分块及所有者。
		where := ` WHERE user_id=? AND id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
		// scope 是 where 对应的参数。
		scope := append([]any{userID}, ids...)
		// traceErr 保存写入留痕的错误；PostgreSQL 会把 SELECT 列表中的裸参数当作文本，加上 0*id 使其按整数推断，三种方言写法一致。
		if _, traceErr := tx.ExecContext(ctx, `INSERT INTO card_sale_cost_changes (user_id,record_id,old_cost_cents,new_cost_cents,created_at)
			SELECT user_id,id,cost_cents,?+0*id,?+0*id FROM card_sale_records`+where, append([]any{costCents, now}, scope...)...); traceErr != nil {
			return traceErr
		}
		// updateErr 保存更新成本的错误。
		if _, updateErr := tx.ExecContext(ctx, `UPDATE card_sale_records SET cost_cents=?`+where, append([]any{costCents}, scope...)...); updateErr != nil {
			return updateErr
		}
	}
	return nil
}

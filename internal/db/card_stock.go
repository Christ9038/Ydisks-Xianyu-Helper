package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"xianyu-go/internal/textenc"
)

// AvailableDataStock 统计用户启用的数据卡密组中非空卡密行的数量。
// ctx 用于取消查询；结果只返回数量，绝不将卡密正文传出 db 层。
func (cards *Cards) AvailableDataStock(ctx context.Context, userID int64) (int64, error) {
	if cards == nil || cards.DB == nil {
		return 0, errors.New("卡密库存仓储未初始化")
	}
	// rows、queryErr 保存卡密组最小字段查询结果；正文仅在本函数内逐行计数。
	rows, queryErr := cards.DB.QueryContext(ctx, `SELECT enabled, type, data_content FROM cards WHERE user_id=?`, userID)
	if queryErr != nil {
		return 0, queryErr
	}
	defer rows.Close()
	// stock 保存符合启用状态和数据类型约束的非空卡密行总数。
	var stock int64
	for rows.Next() {
		// enabled 保存当前卡密组是否启用的可空数据库字段。
		var enabled sql.NullInt64
		// cardType 保存当前卡密组的业务类型，用于排除非数据卡密组。
		var cardType sql.NullString
		// dataContent 保存当前卡密组的原始正文，只在 db 层计数且不返回给调用方。
		var dataContent sql.NullString
		// scanErr 保存扫描当前卡密组最小字段时的数据库错误。
		scanErr := rows.Scan(&enabled, &cardType, &dataContent)
		if scanErr != nil {
			return 0, scanErr
		}
		if !enabled.Valid || enabled.Int64 == 0 || !cardType.Valid || cardType.String != "data" {
			continue
		}
		// line 保存拆分后的当前卡密文本行，只用于判断是否为空，不记录或传播其内容。
		for _, line := range strings.Split(strings.ReplaceAll(dataContent.String, "\r\n", "\n"), "\n") {
			if strings.TrimSpace(line) != "" {
				stock++
			}
		}
	}
	// iterationErr 保存驱动在遍历结果集时报告的延迟错误。
	iterationErr := rows.Err()
	if iterationErr != nil {
		return 0, iterationErr
	}
	return stock, nil
}

// RemoveBatchData 从 userID 拥有的 data 卡密组 cardID 的未售库存中删除 lines 指定的卡密，返回实际删除的行数。
// 内容去除首尾空白后逐字比较；同一内容提交几次就最多删除几行，库存有重复行时从末尾删起，保留靠前行的发货顺序。
// 已不在库存（例如刚被自动发货取走）的卡密直接跳过。事务先锁定卡密组行，与取卡、追加和补录串行；不读写售出台账。
func (cards *Cards) RemoveBatchData(ctx context.Context, userID, cardID int64, lines []string) (int, error) {
	// pending 是每条卡密尚需删除的行数，键为去除首尾空白后的卡密明文，只在本函数内使用。
	pending := make(map[string]int, len(lines))
	// line 是调用方提交的一条待删除卡密。
	for _, line := range lines {
		// content 是去除首尾空白后的卡密；空行不参与删除。
		if content := textenc.TrimLine(line); content != "" {
			pending[content]++
		}
	}
	if len(pending) == 0 {
		return 0, errors.New("无有效卡密行")
	}
	// tx、beginErr 保存读取库存与写回共用的事务及开启错误。
	tx, beginErr := cards.DB.BeginTx(ctx, nil)
	if beginErr != nil {
		return 0, beginErr
	}
	defer func() { _ = tx.Rollback() }()
	// lockErr 保存锁定卡密组或归属确认的错误。
	if lockErr := lockOwnedCard(ctx, tx, userID, cardID); lockErr != nil {
		return 0, lockErr
	}
	// stock 是加锁后的库存正文。
	var stock string
	// scanErr 保存读取库存正文的错误。
	if scanErr := tx.QueryRowContext(ctx, `SELECT COALESCE(data_content,'') FROM cards WHERE id=?`, cardID).Scan(&stock); scanErr != nil {
		return 0, scanErr
	}
	// current 是当前库存的有效行。
	current := splitLines(stock)
	// kept 从末尾向前收集需要保留的行，写回前再恢复顺序。
	kept := make([]string, 0, len(current))
	// index 是从库存末尾向前检查的行下标。
	for index := len(current) - 1; index >= 0; index-- {
		// content 是用于比较的当前库存行内容。
		content := textenc.TrimLine(current[index])
		if pending[content] > 0 {
			pending[content]--
			continue
		}
		kept = append(kept, current[index])
	}
	// removed 是本次实际删除的库存行数。
	removed := len(current) - len(kept)
	if removed == 0 {
		return 0, nil
	}
	slices.Reverse(kept)
	// updateErr 保存写回库存的错误；行锁保证库存与上方读取一致。
	if _, updateErr := tx.ExecContext(ctx, `UPDATE cards SET data_content=?,updated_at=CURRENT_TIMESTAMP WHERE id=?`, joinLines(kept), cardID); updateErr != nil {
		return 0, updateErr
	}
	// commitErr 保存事务提交错误。
	if commitErr := tx.Commit(); commitErr != nil {
		return 0, commitErr
	}
	return removed, nil
}

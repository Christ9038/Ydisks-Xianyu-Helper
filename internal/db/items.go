package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// AllForCookie 返回一个账号下的全部商品持久化记录，不包含账号凭证明文。
func (i *Items) AllForCookie(ctx context.Context, cookieID string) ([]ItemInfoRow, error) {
	// rows、err 用于本次流程后续判断的rows、err
	rows, err := i.DB.QueryContext(ctx,
		`SELECT i.id, i.cookie_id, i.item_id, COALESCE(i.item_title,''), COALESCE(i.item_description,''),
		        COALESCE(i.item_category,''), COALESCE(i.item_price,''), COALESCE(i.item_detail,''),
		        i.is_multi_spec, COALESCE(i.multi_quantity_delivery,0), COALESCE(s.ai_override,'inherit')
		 FROM item_info i LEFT JOIN item_ai_settings s ON s.cookie_id=i.cookie_id AND s.item_id=i.item_id
		 WHERE i.cookie_id=? AND i.deleted_at IS NULL ORDER BY i.id DESC`, cookieID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItemInfoRows(rows)
}

// GetByCookieItem 读取账号下指定商品的详情文本，供 API 发货模板使用；不存在时返回空记录而非猜测商品内容。
func (i *Items) GetByCookieItem(ctx context.Context, cookieID, itemID string) (ItemInfoRow, error) {
	// row 保存当前账号与商品标识匹配到的本地商品详情。
	var row ItemInfoRow
	// isMulti、multiQty 保存数据库整数标记的布尔转换中间值。
	var isMulti, multiQty int
	// err 表示商品详情查询或扫描错误。
	err := i.DB.QueryRowContext(ctx,
		`SELECT i.id, i.cookie_id, i.item_id, COALESCE(i.item_title,''), COALESCE(i.item_description,''),
		        COALESCE(i.item_category,''), COALESCE(i.item_price,''), COALESCE(i.item_detail,''),
		        i.is_multi_spec, COALESCE(i.multi_quantity_delivery,0), COALESCE(s.ai_override,'inherit')
		 FROM item_info i LEFT JOIN item_ai_settings s ON s.cookie_id=i.cookie_id AND s.item_id=i.item_id
		 WHERE i.cookie_id=? AND i.item_id=? AND i.deleted_at IS NULL`, cookieID, itemID).Scan(
		&row.ID, &row.CookieID, &row.ItemID, &row.ItemTitle, &row.ItemDescription,
		&row.ItemCategory, &row.ItemPrice, &row.ItemDetail, &isMulti, &multiQty, &row.AIOverride)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ItemInfoRow{}, ErrNotFound
		}
		return ItemInfoRow{}, err
	}
	row.IsMultiSpec, row.MultiQuantityDelivery = isMulti != 0, multiQty != 0
	return row, nil
}

// ExistsByCookieItem 判断商品是否曾经属于指定账号；包含软删除记录，供订单归属核验保留已售商品证据。
func (i *Items) ExistsByCookieItem(ctx context.Context, cookieID, itemID string) (bool, error) {
	// marker、err 保存商品归属存在性查询结果；不读取商品详情或账号凭证明文。
	var marker int
	// err 保存商品归属存在性查询或扫描错误。
	err := i.DB.QueryRowContext(ctx,
		`SELECT 1 FROM item_info WHERE cookie_id=? AND item_id=? LIMIT 1`, cookieID, itemID).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return marker != 0, nil
}

// SiblingCookieOwningItem 查找同管理员下另一账号是否拥有该商品（含软删除）。
// 用于互拍场景：买家侧账号收到交易卡片时，若商品实际挂在同用户的卖家号上，则不得把订单写入买家号。
// 返回空字符串表示未发现兄弟账号归属；不读取商品详情或账号凭证明文。
func (i *Items) SiblingCookieOwningItem(ctx context.Context, cookieID, itemID string) (string, error) {
	// normalizedCookieID 是规范化后的账号标识。
	normalizedCookieID := strings.TrimSpace(cookieID)
	// normalizedItemID 是规范化后的商品标识。
	normalizedItemID := strings.TrimSpace(itemID)
	if i == nil || i.DB == nil || normalizedCookieID == "" || normalizedItemID == "" {
		return "", nil
	}
	// siblingCookieID 保存同用户下拥有该商品的另一账号标识。
	var siblingCookieID string
	// err 保存兄弟账号商品归属查询错误。
	err := i.DB.QueryRowContext(ctx, `
SELECT i.cookie_id
  FROM item_info i
  JOIN cookies self_cookie ON self_cookie.id=?
  JOIN cookies other_cookie ON other_cookie.user_id=self_cookie.user_id AND other_cookie.id=i.cookie_id
 WHERE i.item_id=? AND i.cookie_id<>?
 LIMIT 1`, normalizedCookieID, normalizedItemID, normalizedCookieID).Scan(&siblingCookieID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return siblingCookieID, nil
}

// ListForUser 一次查询用户范围内的全部商品，可选按账号 ID 过滤。
func (i *Items) ListForUser(ctx context.Context, userID int64, cookieID string) ([]ItemInfoRow, error) {
	// rows、err 保存用户范围商品查询结果及错误。
	rows, err := i.DB.QueryContext(ctx,
		`SELECT i.id, i.cookie_id, i.item_id, COALESCE(i.item_title,''), COALESCE(i.item_description,''),
		        COALESCE(i.item_category,''), COALESCE(i.item_price,''), COALESCE(i.item_detail,''),
		        i.is_multi_spec, COALESCE(i.multi_quantity_delivery,0), COALESCE(s.ai_override,'inherit')
		 FROM item_info i JOIN cookies c ON c.id=i.cookie_id
		 LEFT JOIN item_ai_settings s ON s.cookie_id=i.cookie_id AND s.item_id=i.item_id
		 WHERE c.user_id=? AND (?='' OR i.cookie_id=?) AND i.deleted_at IS NULL
		 ORDER BY i.id DESC`, userID, cookieID, cookieID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanItemInfoRows(rows)
}

// scanItemInfoRows 将商品查询游标转换为统一的商品行模型。
func scanItemInfoRows(rows *sql.Rows) ([]ItemInfoRow, error) {
	// out 用于本次流程后续判断的out
	var out []ItemInfoRow
	for rows.Next() {
		// r 用于本次流程后续判断的r
		var r ItemInfoRow
		// isMulti、multiQty 用于本次流程后续判断的isMulti、multiQty
		var isMulti, multiQty int
		if // err 用于本次流程后续判断的err
		err := rows.Scan(&r.ID, &r.CookieID, &r.ItemID, &r.ItemTitle, &r.ItemDescription,
			&r.ItemCategory, &r.ItemPrice, &r.ItemDetail, &isMulti, &multiQty, &r.AIOverride); err != nil {
			return nil, err
		}
		r.IsMultiSpec = isMulti != 0
		r.MultiQuantityDelivery = multiQty != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// Upsert 插入或更新商品信息。
func (i *Items) Upsert(ctx context.Context, r *ItemInfoRow) error {
	// err 用于本次流程后续判断的err
	_, err := i.DB.ExecContext(ctx,
		`INSERT INTO item_info (cookie_id, item_id, item_title, item_description,
		    item_category, item_price, item_detail, is_multi_spec, multi_quantity_delivery, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`+
			dialectUpsert(i.Dialect, []string{"cookie_id", "item_id"}, map[string]string{
				"item_title":              "EXCLUDED.item_title",
				"item_description":        "EXCLUDED.item_description",
				"item_category":           "EXCLUDED.item_category",
				"item_price":              "EXCLUDED.item_price",
				"item_detail":             "EXCLUDED.item_detail",
				"is_multi_spec":           "EXCLUDED.is_multi_spec",
				"multi_quantity_delivery": "EXCLUDED.multi_quantity_delivery",
				"deleted_at":              "NULL",
				"updated_at":              "CURRENT_TIMESTAMP",
			}),
		r.CookieID, r.ItemID, nullable(r.ItemTitle), nullable(r.ItemDescription),
		nullable(r.ItemCategory), nullable(r.ItemPrice), nullable(r.ItemDetail),
		boolToInt(r.IsMultiSpec), boolToInt(r.MultiQuantityDelivery))
	return err
}

// UpsertBasic 插入或补全商品基础信息，不覆盖已有的多规格/多数量发货设置。
func (i *Items) UpsertBasic(ctx context.Context, r *ItemInfoRow) error {
	return i.upsertBasic(ctx, i.DB, r)
}

// UpsertBasicTx 封装UpsertBasicTx业务协调。
func (i *Items) UpsertBasicTx(ctx context.Context, tx *sql.Tx, r *ItemInfoRow) error {
	return i.upsertBasic(ctx, tx, r)
}

// SyncFromRemote 将远端商品全集同步到本地。
//
// 远端列表只提供商品基础信息，因此保留本地的描述和多数量发货设置；基础字段
// （标题、分类、价格、详情）由远端非空值覆盖，多规格标记由本次远端探测结果覆盖。整个 reconcile
// 在一个事务内完成，只有在全部远端商品写入成功后，才会逻辑删除本次全集中不存在的本地商品。
// 这些商品的商品级自动化规则在无待处理运行时被物理删除以解除卡密引用，否则仅停用并逻辑删除；
// 同账号历史遗留且已无待处理运行的已删除规则一并清理。
// SyncFromRemote 同步FromRemote。
func (i *Items) SyncFromRemote(ctx context.Context, cookieID string, rows []ItemInfoRow) (ItemSyncResult, error) {
	cookieID = strings.TrimSpace(cookieID)
	if cookieID == "" {
		return ItemSyncResult{}, errors.New("cookie_id 不能为空")
	}

	// remoteIDs 用于本次流程后续判断的remoteIDs
	remoteIDs := make(map[string]struct{}, len(rows))
	// validRows 用于本次流程后续判断的有效Rows
	validRows := make([]ItemInfoRow, 0, len(rows))
	// row 表示当前遍历过程中的row
	for _, row := range rows {
		row.CookieID = cookieID
		row.ItemID = strings.TrimSpace(row.ItemID)
		if row.ItemID == "" {
			continue
		}
		if // exists 用于本次流程后续判断的exists
		_, exists := remoteIDs[row.ItemID]; exists {
			continue
		}
		remoteIDs[row.ItemID] = struct{}{}
		validRows = append(validRows, row)
	}

	// tx、err 用于本次流程后续判断的tx、err
	tx, err := i.DB.BeginTx(ctx, nil)
	if err != nil {
		return ItemSyncResult{}, err
	}
	// rollback 用于本次流程后续判断的rollback
	rollback := func(err error) (ItemSyncResult, error) {
		_ = tx.Rollback()
		return ItemSyncResult{}, err
	}
	// index 表示当前遍历过程中的index
	for index := range validRows {
		if // err 用于本次流程后续判断的err
		err := i.UpsertBasicTx(ctx, tx, &validRows[index]); err != nil {
			return rollback(err)
		}
		if // err 用于本次流程后续判断的err
		_, err := tx.ExecContext(ctx,
			`UPDATE item_info SET is_multi_spec=?, updated_at=CURRENT_TIMESTAMP WHERE cookie_id=? AND item_id=?`,
			boolToInt(validRows[index].IsMultiSpec), cookieID, validRows[index].ItemID); err != nil {
			return rollback(err)
		}
	}

	// args 用于本次流程后续判断的args
	args := make([]any, 0, len(remoteIDs)+1)
	args = append(args, cookieID)
	// deleteQuery 用于本次流程后续判断的delete查询
	deleteQuery := `UPDATE item_info SET deleted_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP WHERE cookie_id=? AND deleted_at IS NULL`
	if len(remoteIDs) > 0 {
		// placeholders 用于本次流程后续判断的placeholders
		placeholders := make([]string, 0, len(remoteIDs))
		// itemID 表示当前遍历过程中的商品ID
		for itemID := range remoteIDs {
			placeholders = append(placeholders, "?")
			args = append(args, itemID)
		}
		deleteQuery += ` AND item_id NOT IN (` + strings.Join(placeholders, ",") + ")"
	}
	// deletedResult、err 用于本次流程后续判断的deletedResult、err
	deletedResult, err := tx.ExecContext(ctx, deleteQuery, args...)
	if err != nil {
		return rollback(err)
	}
	// deleted、err 用于本次流程后续判断的deleted、err
	deleted, err := deletedResult.RowsAffected()
	if err != nil {
		return rollback(err)
	}

	// ruleArgs 用于本次流程后续判断的规则Args
	ruleArgs := make([]any, 0, len(remoteIDs)+1)
	ruleArgs = append(ruleArgs, cookieID)
	// ruleQuery 用于本次流程后续判断的规则查询
	ruleQuery := `UPDATE automation_rules
		SET deleted_at=CURRENT_TIMESTAMP, enabled=0, updated_at=CURRENT_TIMESTAMP
		WHERE cookie_id=? AND item_id<>'' AND deleted_at IS NULL`
	if len(remoteIDs) > 0 {
		// placeholders 用于本次流程后续判断的placeholders
		placeholders := make([]string, 0, len(remoteIDs))
		// itemID 表示当前遍历过程中的商品ID
		for itemID := range remoteIDs {
			placeholders = append(placeholders, "?")
			ruleArgs = append(ruleArgs, itemID)
		}
		ruleQuery += ` AND item_id NOT IN (` + strings.Join(placeholders, ",") + ")"
	}
	if // err 用于本次流程后续判断的err
	_, err := tx.ExecContext(ctx, ruleQuery, ruleArgs...); err != nil {
		return rollback(err)
	}
	// err 保存已删除规则的物理清理错误，失败时整次同步回滚。
	if err := purgeDeletedAutomationRulesTx(ctx, tx, cookieID, ""); err != nil {
		return rollback(err)
	}
	if // err 用于本次流程后续判断的err
	err := tx.Commit(); err != nil {
		return ItemSyncResult{}, err
	}
	return ItemSyncResult{Saved: len(validRows), Deleted: int(deleted)}, nil
}

// SavePageFromRemote 在一个事务内保存远端分页商品，确保基础字段和多规格标记不会部分成功。
func (i *Items) SavePageFromRemote(ctx context.Context, cookieID string, rows []ItemInfoRow) (int, error) {
	cookieID = strings.TrimSpace(cookieID)
	if cookieID == "" {
		return 0, errors.New("cookie_id 不能为空")
	}
	// remoteIDs、validRows 保存去重且具有有效商品 ID 的远端分页记录。
	remoteIDs := make(map[string]struct{}, len(rows))
	// validRows 保存过滤空 ID 和重复 ID 后的分页商品。
	validRows := make([]ItemInfoRow, 0, len(rows))
	// row 表示当前待规范化的远端分页商品记录。
	for _, row := range rows {
		row.CookieID = cookieID
		row.ItemID = strings.TrimSpace(row.ItemID)
		if row.ItemID == "" {
			continue
		}
		// exists 表示当前商品 ID 是否已经在本页出现过。
		if _, exists := remoteIDs[row.ItemID]; exists {
			continue
		}
		remoteIDs[row.ItemID] = struct{}{}
		validRows = append(validRows, row)
	}
	// tx、err 保存本页商品原子写入使用的事务及初始化错误。
	tx, err := i.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	// rollback 统一回滚失败事务并保留原始数据库错误。
	rollback := func(err error) (int, error) {
		_ = tx.Rollback()
		return 0, err
	}
	// index 表示当前事务中待写入的规范化商品下标。
	for index := range validRows {
		// err 保存当前商品基础字段事务写入错误。
		if err := i.UpsertBasicTx(ctx, tx, &validRows[index]); err != nil {
			return rollback(err)
		}
		// err 保存当前商品多规格标记事务写入错误。
		if _, err := tx.ExecContext(ctx,
			`UPDATE item_info SET is_multi_spec=?, updated_at=CURRENT_TIMESTAMP WHERE cookie_id=? AND item_id=?`,
			boolToInt(validRows[index].IsMultiSpec), cookieID, validRows[index].ItemID); err != nil {
			return rollback(err)
		}
	}
	// err 保存本页商品事务提交错误。
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(validRows), nil
}

// upsertBasic 封装upsertBasic业务协调。
func (i *Items) upsertBasic(ctx context.Context, execer sqlExecer, r *ItemInfoRow) error {
	// 三种数据库的条件 upsert：非空才覆盖，空值保留旧值。
	// SQLite/Postgres 用 EXCLUDED.col 引用插入值；MySQL 用 VALUES(col)。
	// conflictClause 用于本次流程后续判断的conflictClause
	var conflictClause string
	switch i.Dialect {
	case DialectMySQL:
		conflictClause = ` ON DUPLICATE KEY UPDATE
		   item_title=CASE WHEN VALUES(item_title) IS NOT NULL AND VALUES(item_title) != '' THEN VALUES(item_title) ELSE item_info.item_title END,
		   item_description=CASE WHEN VALUES(item_description) IS NOT NULL AND VALUES(item_description) != '' THEN VALUES(item_description) ELSE item_info.item_description END,
		   item_category=CASE WHEN VALUES(item_category) IS NOT NULL AND VALUES(item_category) != '' THEN VALUES(item_category) ELSE item_info.item_category END,
		   item_price=CASE WHEN VALUES(item_price) IS NOT NULL AND VALUES(item_price) != '' THEN VALUES(item_price) ELSE item_info.item_price END,
		   item_detail=CASE WHEN VALUES(item_detail) IS NOT NULL AND VALUES(item_detail) != '' THEN VALUES(item_detail) ELSE item_info.item_detail END,
		   deleted_at=NULL,
		   updated_at=CURRENT_TIMESTAMP`
	default:
		conflictClause = ` ON CONFLICT(cookie_id, item_id) DO UPDATE SET
		   item_title=CASE WHEN EXCLUDED.item_title IS NOT NULL AND EXCLUDED.item_title != '' THEN EXCLUDED.item_title ELSE item_info.item_title END,
		   item_description=CASE WHEN EXCLUDED.item_description IS NOT NULL AND EXCLUDED.item_description != '' THEN EXCLUDED.item_description ELSE item_info.item_description END,
		   item_category=CASE WHEN EXCLUDED.item_category IS NOT NULL AND EXCLUDED.item_category != '' THEN EXCLUDED.item_category ELSE item_info.item_category END,
		   item_price=CASE WHEN EXCLUDED.item_price IS NOT NULL AND EXCLUDED.item_price != '' THEN EXCLUDED.item_price ELSE item_info.item_price END,
		   item_detail=CASE WHEN EXCLUDED.item_detail IS NOT NULL AND EXCLUDED.item_detail != '' THEN EXCLUDED.item_detail ELSE item_info.item_detail END,
		   deleted_at=NULL,
		   updated_at=CURRENT_TIMESTAMP`
	}
	// err 用于本次流程后续判断的err
	_, err := execer.ExecContext(ctx,
		`INSERT INTO item_info (cookie_id, item_id, item_title, item_description,
		    item_category, item_price, item_detail, updated_at)
		 VALUES (?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`+conflictClause,
		r.CookieID, r.ItemID, nullable(r.ItemTitle), nullable(r.ItemDescription),
		nullable(r.ItemCategory), nullable(r.ItemPrice), nullable(r.ItemDetail))
	return err
}

// Delete 逻辑删除商品；其商品级自动化规则在无待处理运行时被物理删除，仍有待处理运行的仅停用并逻辑删除。
func (i *Items) Delete(ctx context.Context, cookieID, itemID string) error {
	// tx、err 用于本次流程后续判断的tx、err
	tx, err := i.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if // err 用于本次流程后续判断的err
	_, err := tx.ExecContext(ctx, `UPDATE item_info
		SET deleted_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP
		WHERE cookie_id=? AND item_id=? AND deleted_at IS NULL`, cookieID, itemID); err != nil {
		return err
	}
	if // err 用于本次流程后续判断的err
	_, err := tx.ExecContext(ctx, `UPDATE automation_rules
		SET deleted_at=CURRENT_TIMESTAMP, enabled=0, updated_at=CURRENT_TIMESTAMP
		WHERE cookie_id=? AND item_id=? AND deleted_at IS NULL`, cookieID, itemID); err != nil {
		return err
	}
	// itemID 为空时没有对应商品，不得扩大为账号级清理。
	if itemID != "" {
		// err 保存已删除规则的物理清理错误，失败时商品删除一并回滚。
		if err := purgeDeletedAutomationRulesTx(ctx, tx, cookieID, itemID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetMultiSpec 设置多规格开关。
func (i *Items) SetMultiSpec(ctx context.Context, cookieID, itemID string, on bool) error {
	// err 用于本次流程后续判断的err
	_, err := i.DB.ExecContext(ctx,
		`UPDATE item_info SET is_multi_spec=?, updated_at=CURRENT_TIMESTAMP WHERE cookie_id=? AND item_id=? AND deleted_at IS NULL`,
		boolToInt(on), cookieID, itemID)
	return err
}

// SetMultiQuantity 设置多数量发货开关。
func (i *Items) SetMultiQuantity(ctx context.Context, cookieID, itemID string, on bool) error {
	// err 用于本次流程后续判断的err
	_, err := i.DB.ExecContext(ctx,
		`UPDATE item_info SET multi_quantity_delivery=?, updated_at=CURRENT_TIMESTAMP WHERE cookie_id=? AND item_id=? AND deleted_at IS NULL`,
		boolToInt(on), cookieID, itemID)
	return err
}

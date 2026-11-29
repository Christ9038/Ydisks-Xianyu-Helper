package db

import (
	"context"
	"database/sql"
)

// automationRuleNoPendingRunSQL 是 automation_rules 可被物理删除的判定条件：不存在进行中、人工核对、
// 结果未知或仍可重试的运行。语义与迁移 00043、00070 一致，修改时必须同步评估历史清理。
const automationRuleNoPendingRunSQL = `NOT EXISTS (
	SELECT 1 FROM automation_runs ar WHERE ar.rule_id=automation_rules.id
	  AND (ar.status IN ('running','needs_review') OR ar.action_started<>0
	    OR (ar.status='failed' AND ar.attempt_count<3
	      AND ((ar.sent_count=0 AND ar.error_message NOT LIKE '[no_retry]%')
	        OR ar.error_message LIKE '[safe_retry]%'))))`

// purgeDeletedAutomationRulesTx 在 tx 中物理删除账号 cookieID 下已逻辑删除且无待处理运行的规则，
// 由外键级联清理动作、模板绑定和已结束运行，从而解除卡密引用。itemID 为空表示清理该账号全部
// 已删除规则；ctx 控制取消，返回数据库错误，提交与回滚由调用方负责。
func purgeDeletedAutomationRulesTx(ctx context.Context, tx *sql.Tx, cookieID, itemID string) error {
	// query 是限定账号及可选商品的清理语句；args 是与占位符一一对应的参数。
	query, args := `DELETE FROM automation_rules WHERE cookie_id=? AND deleted_at IS NOT NULL AND `+automationRuleNoPendingRunSQL, []any{cookieID}
	if itemID != "" {
		query += ` AND item_id=?`
		args = append(args, itemID)
	}
	// err 保存清理语句的执行错误。
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

// purgeDeletedAutomationRuleTx 在 tx 中物理删除单条已逻辑删除且无待处理运行的规则 ruleID；
// 仍有待处理运行时保留。ctx 控制取消，返回数据库错误，提交由调用方负责。
func purgeDeletedAutomationRuleTx(ctx context.Context, tx *sql.Tx, ruleID int64) error {
	// err 保存清理语句的执行错误。
	_, err := tx.ExecContext(ctx, `DELETE FROM automation_rules WHERE id=? AND deleted_at IS NOT NULL AND `+automationRuleNoPendingRunSQL, ruleID)
	return err
}

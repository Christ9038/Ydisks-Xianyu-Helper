-- +goose Up
-- 00043 之后商品删除与同步仍只逻辑删除规则，遗留的动作及模板绑定持续锁住卡密；再次补做物理删除。
-- 判定条件与 00043 相同：保留进行中、人工核对、结果未知及仍可重试的运行。
DELETE FROM automation_rules
WHERE deleted_at IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM automation_runs ar
    WHERE ar.rule_id=automation_rules.id
      AND (ar.status IN ('running','needs_review') OR ar.action_started<>0
        OR (ar.status='failed' AND ar.attempt_count<3
          AND ((ar.sent_count=0 AND ar.error_message NOT LIKE '[no_retry]%')
            OR ar.error_message LIKE '[safe_retry]%')))
  );

-- +goose Down
-- 数据清理不可逆；降级不伪造规则或恢复引用，恢复历史记录须使用升级前数据库备份。
SELECT 1;

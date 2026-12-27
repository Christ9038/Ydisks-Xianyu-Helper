-- +goose Up
-- total_count 是本次运行发现的目标总数；completed_targets 是已完成目标标识的 JSON 数组（NULL 表示没有记录），中断或失败后重领时跳过；resume_pending=1 表示手动运行被服务停止中断，等待自动续跑。
ALTER TABLE account_task_runs ADD COLUMN total_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE account_task_runs ADD COLUMN completed_targets TEXT;
ALTER TABLE account_task_runs ADD COLUMN resume_pending INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE account_task_runs DROP COLUMN resume_pending;
ALTER TABLE account_task_runs DROP COLUMN completed_targets;
ALTER TABLE account_task_runs DROP COLUMN total_count;

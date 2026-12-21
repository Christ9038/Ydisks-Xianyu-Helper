-- +goose NO TRANSACTION
-- +goose Up
-- 保留规则及其子记录，仅允许规则不绑定账号。集成顺序为 00081 后 00082。
PRAGMA foreign_keys=OFF;
BEGIN;
CREATE TABLE automation_rules_new (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 user_id INTEGER NOT NULL,
 cookie_id TEXT NULL,
 item_id TEXT NOT NULL DEFAULT '',
 name TEXT NOT NULL,
 trigger_type TEXT NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1,
 priority INTEGER NOT NULL DEFAULT 100,
 config_json TEXT NOT NULL DEFAULT '{}',
 created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
 updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
 deleted_at TIMESTAMP NULL,
 sku_migration_status TEXT NOT NULL DEFAULT 'pending',
 FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
 FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
);
INSERT INTO automation_rules_new SELECT id,user_id,cookie_id,item_id,name,trigger_type,enabled,priority,config_json,created_at,updated_at,deleted_at,sku_migration_status FROM automation_rules;
DROP TABLE automation_rules;
ALTER TABLE automation_rules_new RENAME TO automation_rules;
CREATE INDEX idx_automation_rules_user ON automation_rules(user_id,created_at DESC);
CREATE INDEX idx_automation_rules_match ON automation_rules(cookie_id,item_id,trigger_type,enabled,priority);
CREATE INDEX idx_automation_rules_active_match ON automation_rules(cookie_id,item_id,trigger_type,enabled,deleted_at);
CREATE INDEX idx_automation_rules_sku_migration ON automation_rules(sku_migration_status,enabled);
COMMIT;
PRAGMA foreign_keys=ON;

-- +goose Down
-- 无账号规则不能无损回退为必须绑定账号，保留兼容的可空列和全部数据。
SELECT 1;

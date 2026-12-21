package db

import (
	"errors"
	"strings"
	"testing"
)

// TestGlobalAgentRepositoryLifecycle 验证个人配置独立默认、字段、令牌三态、历史明文加密升级与用户用途隔离。
func TestGlobalAgentRepositoryLifecycle(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "")
	// store、account 是独立数据库及属于用户一的真实测试账号。
	store, account := newAgentReplyTestStore(t)
	// summary、err 用于逐步校验无敏感值摘要，错误不得回显存储密钥。
	summary, err := store.GlobalAgentReply.Get(t.Context(), "1")
	if !errors.Is(err, ErrNotFound) {
		t.Fatal("个人表应无迁移复制的配置")
	}
	if _, err = store.GlobalAgentReply.RuntimeForAccount(t.Context(), account); !errors.Is(err, ErrNotFound) {
		t.Fatal("未配置时不应生成运行配置")
	}
	if _, err = store.GlobalAgentReply.RuntimeForAccount(t.Context(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal("缺失账号不能选中任何用户")
	}
	// write 保存用户一的完整个人配置，不启用任何历史账号配置。
	write := AgentReplyWrite{Enabled: true, EndpointURL: "https://agent.example.test", RequestTimeoutSeconds: 10, MaxSessionSeconds: 100,
		OrderContextEnabled: true, Protocol: AgentProtocolDify, Model: "fixture-model", SystemPrompt: "测试提示", TokenAction: AgentTokenReplace, Token: "fixture-private"}
	if err = store.GlobalAgentReply.Upsert(t.Context(), "1", write); err != nil {
		t.Fatal(err)
	}
	summary, err = store.GlobalAgentReply.Get(t.Context(), "1")
	if err != nil || !summary.TokenConfigured || summary.CookieID != "" || !summary.Enabled || summary.Protocol != AgentProtocolDify || !summary.OrderContextEnabled || summary.Model != write.Model {
		t.Fatal("个人摘要丢字段或混入了账号身份")
	}
	if _, err = store.AgentReply.Get(t.Context(), account); !errors.Is(err, ErrNotFound) {
		t.Fatal("个人保存不应覆盖账号配置")
	}
	// upgraded 在同一数据库启用密钥；旧明文升级不能改变个人启用状态。
	t.Setenv("XIANYU_DATA_KEY", "global-fixture-data-key")
	// upgraded 是持有新数据密钥的仓储，不读取或修改进程外数据。
	upgraded := NewStore(store.DB, DialectSQLite)
	if err = upgraded.EncryptLegacySecrets(t.Context()); err != nil {
		t.Fatal(err)
	}
	// raw、retained 只用于测试密文是否保留，不在失败输出中暴露。
	var raw, retained string
	if err = store.DB.QueryRowContext(t.Context(), `SELECT auth_token FROM global_agent_reply_settings WHERE user_id=1`).Scan(&raw); err != nil || !strings.HasPrefix(raw, encryptedValuePrefix) {
		t.Fatal("个人明文未升级为用途隔离密文")
	}
	// runtime 由实际账号非敏感属主读取个人配置，返回的 Token 只能交给运行时。
	runtime, err := upgraded.GlobalAgentReply.RuntimeForAccount(t.Context(), account)
	if err != nil || runtime.Token != write.Token || runtime.SessionScope != "global:1" || runtime.RequestTimeout.Seconds() != 10 || runtime.MaxSession.Seconds() != 100 {
		t.Fatal("实际账号个人运行配置未正确解密或丢失超时")
	}
	write.TokenAction, write.Token = AgentTokenRetain, "unused"
	if err = upgraded.GlobalAgentReply.Upsert(t.Context(), "1", write); err != nil {
		t.Fatal(err)
	}
	if err = store.DB.QueryRowContext(t.Context(), `SELECT auth_token FROM global_agent_reply_settings WHERE user_id=1`).Scan(&retained); err != nil || retained != raw {
		t.Fatal("保留命令改动密文")
	}
	// wrong 是错误密钥下的新仓储，运行读取和启动期升级必须失败而不是回退明文。
	t.Setenv("XIANYU_DATA_KEY", "wrong-fixture-data-key")
	// wrong 不影响 upgraded 已固定的密钥实例。
	wrong := NewStore(store.DB, DialectSQLite)
	if _, err = wrong.GlobalAgentReply.RuntimeConfig(t.Context(), "1"); err == nil {
		t.Fatal("错误数据密钥被接受")
	}
	if err = wrong.EncryptLegacySecrets(t.Context()); err == nil {
		t.Fatal("错误密钥没有阻止启动期校验")
	}
	write.TokenAction, write.Token = AgentTokenReplace, raw
	if err = wrong.GlobalAgentReply.Upsert(t.Context(), "1", write); err == nil {
		t.Fatal("错误用途或密钥的密文不能作为新令牌写入")
	}
	write.TokenAction, write.Token = AgentTokenClear, ""
	write.Protocol = ""
	if err = upgraded.GlobalAgentReply.Upsert(t.Context(), "1", write); err != nil {
		t.Fatal(err)
	}
	summary, err = upgraded.GlobalAgentReply.Get(t.Context(), "1")
	if err != nil || summary.TokenConfigured || summary.Protocol != AgentProtocolV1 {
		t.Fatal("清空令牌或历史默认协议错误")
	}
	write.TokenAction = "invalid"
	if err = upgraded.GlobalAgentReply.Upsert(t.Context(), "1", write); err == nil {
		t.Fatal("无效令牌命令被接受")
	}
	write.TokenAction = AgentTokenRetain
	if err = upgraded.GlobalAgentReply.Upsert(t.Context(), "99999", write); err == nil {
		t.Fatal("不存在用户的配置被保存")
	}
	// 删除用户应级联删除个人配置，不依赖账号生命周期来清理用户秘密。
	if _, err = store.DB.ExecContext(t.Context(), `DELETE FROM users WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err = upgraded.GlobalAgentReply.Get(t.Context(), "1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("用户删除未清除个人配置")
	}
	_ = store.DB.Close()
	if _, err = upgraded.GlobalAgentReply.Get(t.Context(), "1"); err == nil {
		t.Fatal("摘要存储错误被吞掉")
	}
	if _, err = upgraded.GlobalAgentReply.RuntimeForAccount(t.Context(), account); err == nil {
		t.Fatal("属主存储错误被吞掉")
	}
	if _, err = upgraded.GlobalAgentReply.RuntimeConfig(t.Context(), "1"); err == nil {
		t.Fatal("运行配置存储错误被吞掉")
	}
	if err = upgraded.GlobalAgentReply.Upsert(t.Context(), "1", write); err == nil {
		t.Fatal("写入存储错误被吞掉")
	}
}

// TestGlobalAgentMigrationFailureBoundaries 验证迁移的查询、扫描和密文回写错误都会中止，不以默认值隐藏损坏数据。
func TestGlobalAgentMigrationFailureBoundaries(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "migration-fixture-data-key")
	// scenario 是要注入的 SQL 边界故障；只修改各子测试临时数据库。
	for _, scenario := range []string{"query", "scan", "update"} {
		t.Run(scenario /* t 是当前故障场景独占的测试生命周期。 */, func(t *testing.T) {
			// store 是当前故障场景独占的临时数据库，不复用其他测试或业务数据。
			store, _ := newAgentReplyTestStore(t)
			// err 是重建故障夹具表的执行结果，绝不输出令牌数据。
			_, err := store.DB.ExecContext(t.Context(), `DROP TABLE global_agent_reply_settings`)
			if err != nil {
				t.Fatal(err)
			}
			if scenario != "query" {
				if _, err = store.DB.ExecContext(t.Context(), `CREATE TABLE global_agent_reply_settings(user_id INTEGER, auth_token TEXT)`); err != nil {
					t.Fatal(err)
				}
				if scenario == "scan" {
					if _, err = store.DB.ExecContext(t.Context(), `INSERT INTO global_agent_reply_settings VALUES (NULL,'fixture-legacy')`); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err = store.DB.ExecContext(t.Context(), `INSERT INTO global_agent_reply_settings VALUES (1,'fixture-legacy')`); err != nil {
						t.Fatal(err)
					}
					if _, err = store.DB.ExecContext(t.Context(), `CREATE TRIGGER reject_global_update BEFORE UPDATE ON global_agent_reply_settings BEGIN SELECT RAISE(FAIL,'fixture-write-failure'); END`); err != nil {
						t.Fatal(err)
					}
				}
			}
			// tx、err 是当前测试独占迁移事务，失败后必须回滚，不提交部分敏感值升级。
			tx, err := store.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err = migrateLegacyGlobalAgentTokens(t.Context(), tx, store.GlobalAgentReply.codec); err == nil {
				t.Fatal("迁移故障未中止")
			}
		})
	}
}

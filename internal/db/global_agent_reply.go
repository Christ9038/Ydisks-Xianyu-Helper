package db

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// globalAgentTokenScope 隔离个人令牌与账号/商品分组密文，不允许跨配置挪用。
const globalAgentTokenScope = "global-agent-reply-token"

// GlobalAgentReply 只保存个人 Agent 配置；运行时按实际账号非敏感属主选取配置后才解密令牌。
type GlobalAgentReply struct {
	// DB、Dialect 保存连接与方言，不向上层暴露原始 SQL。
	DB *sql.DB
	// Dialect 决定三方言 upsert。
	Dialect Dialect
	// codec 仅供令牌用途域加解密，摘要读取不会调用。
	codec *secretCodec
}

// Get 为已授权的 userKey 读取配置摘要，令牌只查询是否已设置，不读取密文或明文。
func (g *GlobalAgentReply) Get(ctx context.Context, userKey string) (AgentReplySettings, error) {
	// settings 是不携带账号身份和令牌的配置摘要。
	var settings AgentReplySettings
	// enabled、configured、orders 是数据库整数开关。
	var enabled, configured, orders int
	// err 是摘要查询结果，不存在与实际数据库故障分别返回。
	err := g.DB.QueryRowContext(ctx, `SELECT enabled, endpoint_url, CASE WHEN auth_token <> '' THEN 1 ELSE 0 END,
	 request_timeout_seconds, max_session_seconds, order_context_enabled, protocol, model, system_prompt
	 FROM global_agent_reply_settings WHERE user_id=?`, userKey).Scan(&enabled, &settings.EndpointURL, &configured,
		&settings.RequestTimeoutSeconds, &settings.MaxSessionSeconds, &orders, &settings.Protocol, &settings.Model, &settings.SystemPrompt)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentReplySettings{}, ErrNotFound
	}
	settings.Enabled, settings.TokenConfigured, settings.OrderContextEnabled = enabled != 0, configured != 0, orders != 0
	return settings, err
}

// Upsert 为认证后的 userKey 保存 write；retain 不解密也不覆盖密文，replace 使用独立用户用途域加密。
func (g *GlobalAgentReply) Upsert(ctx context.Context, userKey string, write AgentReplyWrite) error {
	// token 是本次要写入的密文，retain 新建记录使用空值。
	token := ""
	// updates 是普通配置列，只有明确 replace/clear 时更新令牌。
	updates := map[string]string{"enabled": "EXCLUDED.enabled", "endpoint_url": "EXCLUDED.endpoint_url",
		"request_timeout_seconds": "EXCLUDED.request_timeout_seconds", "max_session_seconds": "EXCLUDED.max_session_seconds",
		"order_context_enabled": "EXCLUDED.order_context_enabled", "protocol": "EXCLUDED.protocol", "model": "EXCLUDED.model",
		"system_prompt": "EXCLUDED.system_prompt", "updated_at": "CURRENT_TIMESTAMP"}
	switch write.TokenAction {
	case "", AgentTokenRetain:
	case AgentTokenReplace:
		// encrypted、err 是独立个人用途域的令牌加密结果，不进入日志。
		encrypted, err := g.codec.encrypt(globalAgentTokenScope, userKey, strings.TrimSpace(write.Token))
		if err != nil {
			return err
		}
		token = encrypted
		updates["auth_token"] = "EXCLUDED.auth_token"
	case AgentTokenClear:
		updates["auth_token"] = "EXCLUDED.auth_token"
	default:
		return errors.New("未知的 Agent 令牌命令")
	}
	// protocol 保持账号 Agent 对历史空协议的 v1 默认。
	protocol := strings.TrimSpace(write.Protocol)
	if protocol == "" {
		protocol = AgentProtocolV1
	}
	// err 是唯一持久化写入的执行错误。
	_, err := g.DB.ExecContext(ctx, `INSERT INTO global_agent_reply_settings
	 (user_id,enabled,endpoint_url,auth_token,request_timeout_seconds,max_session_seconds,order_context_enabled,protocol,model,system_prompt)
	 VALUES (?,?,?,?,?,?,?,?,?,?)`+dialectUpsert(g.Dialect, []string{"user_id"}, updates), userKey, boolToInt(write.Enabled), strings.TrimSpace(write.EndpointURL), token,
		write.RequestTimeoutSeconds, write.MaxSessionSeconds, boolToInt(write.OrderContextEnabled), protocol, strings.TrimSpace(write.Model), strings.TrimSpace(write.SystemPrompt))
	return err
}

// RuntimeConfig 仅为已授权 userKey 解密配置，供连接测试或已验证实际账号属主的运行时使用，不得序列化或记录。
func (g *GlobalAgentReply) RuntimeConfig(ctx context.Context, userKey string) (AgentReplyRuntime, error) {
	// config 是只在本次运行调用栈内存在的敏感配置。
	var config AgentReplyRuntime
	// enabled、timeout、session、orders 是原始开关及秒数；rawToken 是敏感存储值。
	var enabled, timeout, session, orders int
	// rawToken 不得离开仓储，解密后的 Token 也只交给运行时。
	var rawToken string
	// err 是运行配置的查询错误。
	err := g.DB.QueryRowContext(ctx, `SELECT enabled, endpoint_url, auth_token, request_timeout_seconds, max_session_seconds,
	 order_context_enabled, protocol, model, system_prompt FROM global_agent_reply_settings WHERE user_id=?`, userKey).
		Scan(&enabled, &config.EndpointURL, &rawToken, &timeout, &session, &orders, &config.Protocol, &config.Model, &config.SystemPrompt)
	if errors.Is(err, sql.ErrNoRows) {
		return config, ErrNotFound
	}
	if err != nil {
		return config, err
	}
	config.Token, err = g.codec.decrypt(globalAgentTokenScope, userKey, rawToken)
	config.SessionScope = "global:" + userKey
	config.Enabled, config.OrderContextEnabled = enabled != 0, orders != 0
	config.RequestTimeout, config.MaxSession = time.Duration(timeout)*time.Second, time.Duration(session)*time.Second
	return config, err
}

// RuntimeForAccount 先查询实际 accountID 的非敏感属主；缺失或无个人配置不接手，禁止将外部消息的用户字段用作配置选择。
func (g *GlobalAgentReply) RuntimeForAccount(ctx context.Context, accountID string) (AgentReplyRuntime, error) {
	// ownerID 是本地实际账号属主，不读取 Cookie 或 Token。
	var ownerID int64
	// err 是属主查询错误，账号缺失不能回退到任意其他用户。
	err := g.DB.QueryRowContext(ctx, `SELECT user_id FROM cookies WHERE id=?`, accountID).Scan(&ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentReplyRuntime{}, ErrNotFound
	}
	if err != nil {
		return AgentReplyRuntime{}, err
	}
	return g.RuntimeConfig(ctx, strconv.FormatInt(ownerID, 10))
}

// migrateLegacyGlobalAgentTokens 升级未设置数据密钥时的个人明文令牌，并校验已有密文；不改变启用状态。
func migrateLegacyGlobalAgentTokens(ctx context.Context, tx *sql.Tx, codec *secretCodec) error {
	// rows、err 是仅含用户标识和敏感存储值的迁移游标。
	rows, err := tx.QueryContext(ctx, `SELECT user_id, auth_token FROM global_agent_reply_settings WHERE auth_token <> ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	// pending 是当前事务内待升级的令牌，退出迁移后不再保留。
	pending := make(map[string]string)
	for rows.Next() {
		// key、token 是当前用户标识和敏感存储值。
		var key, token string
		if err = rows.Scan(&key, &token); err != nil {
			return err
		}
		pending[key] = token
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	// key、token 是本事务当前待升级的个人令牌。
	for key, token := range pending {
		// encrypted、err 是经过用途校验的密文及校验错误。
		encrypted, err := codec.encrypt(globalAgentTokenScope, key, token)
		if err != nil {
			return err
		}
		if encrypted != token {
			if _, err = tx.ExecContext(ctx, `UPDATE global_agent_reply_settings SET auth_token=? WHERE user_id=?`, encrypted, key); err != nil {
				return err
			}
		}
	}
	return nil
}

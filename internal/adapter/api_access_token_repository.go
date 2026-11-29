package adapter

import (
	"context"
	"errors"

	apikeyapp "xianyu-go/internal/application/apikey"
	"xianyu-go/internal/db"
)

// APIAccessTokenRepository 将数据库令牌仓储投影为访问令牌应用服务所需的最小 Repository。
type APIAccessTokenRepository struct {
	// repository 是组合根创建的数据库访问令牌仓储。
	repository *db.APIAccessTokens
}

// NewAPIAccessTokenRepository 创建访问令牌仓储适配器；数据库仓储为空时返回 nil。
func NewAPIAccessTokenRepository(repository *db.APIAccessTokens) *APIAccessTokenRepository {
	if repository == nil {
		return nil
	}
	return &APIAccessTokenRepository{repository: repository}
}

// Create 将应用层令牌记录转换为数据库记录并持久化摘要。
func (adapter *APIAccessTokenRepository) Create(ctx context.Context, record apikeyapp.Record) error {
	return adapter.repository.Create(ctx, db.APIAccessToken{
		ID: record.ID, UserID: record.UserID, Name: record.Name, TokenHash: record.TokenHash,
		Prefix: record.Prefix, Scopes: append([]string(nil), record.Scopes...),
		CreatedAt: record.CreatedAt, ExpiresAt: record.ExpiresAt, WriteLimitPerHour: record.WriteLimitPerHour,
	})
}

// List 将指定用户的数据库令牌记录投影为应用层记录。
func (adapter *APIAccessTokenRepository) List(ctx context.Context, userID int64) ([]apikeyapp.Record, error) {
	// records 保存数据库返回的非敏感令牌元数据。
	records, err := adapter.repository.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	// result 是应用层可消费的令牌记录副本。
	result := make([]apikeyapp.Record, 0, len(records))
	// record 是当前用户的一条持久化令牌摘要，不含可用于认证的哈希字段。
	for _, record := range records {
		result = append(result, apikeyapp.Record{
			ID: record.ID, UserID: record.UserID, Name: record.Name, Prefix: record.Prefix,
			Scopes: append([]string(nil), record.Scopes...), CreatedAt: record.CreatedAt,
			ExpiresAt: record.ExpiresAt, LastUsedAt: record.LastUsedAt, RevokedAt: record.RevokedAt,
			WriteLimitPerHour: record.WriteLimitPerHour,
		})
	}
	return result, nil
}

// Revoke 将应用层撤销请求转发给数据库仓储，并把数据库层"不存在或不属于该用户"映射为应用层 ErrNotFound，
// 使 HTTP 层返回 404 而不是 500，同时不向上层泄露数据库错误类型。
func (adapter *APIAccessTokenRepository) Revoke(ctx context.Context, userID int64, keyID string, revokedAt int64) error {
	// err 是数据库仓储撤销令牌时返回的错误。
	err := adapter.repository.Revoke(ctx, userID, keyID, revokedAt)
	if errors.Is(err, db.ErrNotFound) {
		return apikeyapp.ErrNotFound
	}
	return err
}

// ListAudit 将数据库写请求审计投影为应用层条目。
func (adapter *APIAccessTokenRepository) ListAudit(ctx context.Context, userID int64, keyID string, limit int) ([]apikeyapp.AuditEntry, error) {
	// records、err 保存数据库审计记录及读取错误。
	records, err := adapter.repository.ListWriteAudit(ctx, userID, keyID, limit)
	if err != nil {
		return nil, err
	}
	// entries 是应用层审计条目。
	entries := make([]apikeyapp.AuditEntry, 0, len(records))
	// record 是当前审计记录。
	for _, record := range records {
		entries = append(entries, apikeyapp.AuditEntry{ID: record.ID, Method: record.Method, Path: record.Path, Status: record.Status, CreatedAt: record.CreatedAt})
	}
	return entries, nil
}

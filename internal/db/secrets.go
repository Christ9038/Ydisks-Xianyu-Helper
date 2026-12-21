package db

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// encryptedValuePrefix 用于本次流程后续判断的encrypted值Prefix
const (
	encryptedValuePrefix = "enc:v1:"
	cookieMetadataScope  = "cookie-metadata"
	cardAPIConfigScope   = "card-api-config"
)

// secretCodec 对数据库敏感字段做 AES-256-GCM 信封加密。未配置密钥时保持
// 明文兼容；已加密数据若缺少/使用错误密钥会明确报错，绝不把密文当凭证使用。
type secretCodec struct {
	// aead 保存当前进程使用的 AES-GCM 实例。
	aead cipher.AEAD
}

// currentAEAD 读取启动时固定的数据加密实例，运行期间不会改变该引用。
func (c *secretCodec) currentAEAD() cipher.AEAD {
	if c == nil {
		return nil
	}
	return c.aead
}

// secretCodecFromEnvironment 封装secretCodecFromEnvironment业务协调。
func secretCodecFromEnvironment() *secretCodec {
	// codec 用于本次流程后续判断的codec
	codec, _ := newSecretCodec(strings.TrimSpace(os.Getenv("XIANYU_DATA_KEY")))
	return codec
}

// newSecretCodec 封装newSecretCodec业务协调。
func newSecretCodec(key string) (*secretCodec, error) {
	// codec 用于本次流程后续判断的codec
	codec := &secretCodec{}
	if key == "" {
		return codec, nil
	}
	// digest 用于本次流程后续判断的digest
	digest := sha256.Sum256([]byte(key))
	// block、err 用于本次流程后续判断的block、err
	block, err := aes.NewCipher(digest[:])
	if err != nil {
		return nil, err
	}
	// aead、err 用于本次流程后续判断的aead、err
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	codec.aead = aead
	return codec, nil
}

// encrypt 封装encrypt业务协调。
func (c *secretCodec) encrypt(scope, owner, value string) (string, error) {
	if value == "" {
		return value, nil
	}
	if strings.HasPrefix(value, encryptedValuePrefix) {
		if // err 用于本次流程后续判断的err
		_, err := c.decrypt(scope, owner, value); err != nil {
			return "", err
		}
		return value, nil
	}
	// aead 保存当前可用的 AES-GCM 实例。
	aead := c.currentAEAD()
	if aead == nil {
		return value, nil
	}
	// nonce 用于本次流程后续判断的nonce
	nonce := make([]byte, aead.NonceSize())
	if // err 用于本次流程后续判断的err
	_, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	// sealed 用于本次流程后续判断的sealed
	sealed := aead.Seal(nonce, nonce, []byte(value), []byte(scope+"\x00"+owner))
	return encryptedValuePrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// EncryptLegacySecrets 将启用 XIANYU_DATA_KEY 前写入的明文敏感字段原地升级。
// 已加密行同时用于校验当前密钥，错误密钥会在启动业务 worker 前失败。
// EncryptLegacySecrets 封装EncryptLegacySecrets业务协调。
func (s *Store) EncryptLegacySecrets(ctx context.Context) error {
	// codec、tx、err 是本次迁移使用的加密器、唯一事务边界及其打开错误。
	codec, tx, err := s.beginSecretMigration(ctx)
	if err != nil {
		return err
	}
	if tx == nil {
		return nil
	}
	defer tx.Rollback()
	// err 表示历史账号秘密迁移错误。
	if err := migrateLegacyCookies(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示历史账号令牌迁移错误。
	if err := migrateLegacyTokens(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示历史敏感系统设置迁移错误。
	if err := migrateLegacySettings(ctx, tx, codec, s.Dialect); err != nil {
		return err
	}
	// err 表示历史通知渠道迁移错误。
	if err := migrateLegacyNotificationChannels(ctx, tx, codec); err != nil {
		return err
	}

	// err 表示历史 API 卡券配置迁移错误。
	if err := migrateLegacyCardAPIConfigs(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示历史自动化发货凭证升级失败。
	if err := migrateLegacyAutomationDeliveryProofs(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示 Agent 回复访问令牌升级失败。
	if err := migrateLegacyAgentReplyTokens(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示个人全局 Agent 访问令牌升级失败，失败时不提交任何敏感字段迁移。
	if err := migrateLegacyGlobalAgentTokens(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示商品分组 Agent 访问令牌升级失败。
	if err := migrateLegacyItemGroupTokens(ctx, tx, codec); err != nil {
		return err
	}
	// err 表示账号代理密码升级失败。
	if err := migrateLegacyAccountProxies(ctx, tx, codec); err != nil {
		return err
	}

	return tx.Commit()
}

// beginSecretMigration 在不暴露部分可见状态前创建敏感字段升级所需的单一数据库事务。
func (s *Store) beginSecretMigration(ctx context.Context) (*secretCodec, *sql.Tx, error) {
	if s == nil || s.DB == nil {
		return nil, nil, nil
	}
	// codec 是 Store 已配置的数据密钥编解码器；tx 是覆盖所有旧凭证升级的原子事务。
	codec := s.Cookies.codec
	// tx 是覆盖全部旧秘密字段的原子事务；err 保存事务创建失败原因。
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	return codec, tx, nil
}

// decrypt 封装decrypt业务协调。
func (c *secretCodec) decrypt(scope, owner, value string) (string, error) {
	if !strings.HasPrefix(value, encryptedValuePrefix) {
		return value, nil
	}
	// aead 保存当前可用的 AES-GCM 实例。
	aead := c.currentAEAD()
	if aead == nil {
		return "", errors.New("数据库包含加密凭证，但 XIANYU_DATA_KEY 未配置")
	}
	// raw、err 用于本次流程后续判断的raw、err
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, encryptedValuePrefix))
	if err != nil || len(raw) < aead.NonceSize() {
		return "", fmt.Errorf("敏感字段密文格式无效")
	}
	// nonce 用于本次流程后续判断的nonce
	nonce := raw[:aead.NonceSize()]
	// plain、err 用于本次流程后续判断的plain、err
	plain, err := aead.Open(nil, nonce, raw[aead.NonceSize():], []byte(scope+"\x00"+owner))
	if err != nil {
		return "", errors.New("敏感字段解密失败，请检查 XIANYU_DATA_KEY")
	}
	return string(plain), nil
}

// isSensitiveSettingKey 封装isSensitive设置Key业务协调。
func isSensitiveSettingKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "ai_api_key", "ai_backup_api_key", "smtp_password", "qq_reply_secret_key", "captcha.remote_secret_key":
		return true
	default:
		return false
	}
}

// IsSensitiveSettingKey 判断系统设置键是否属于必须隔离处理的敏感配置。
func IsSensitiveSettingKey(key string) bool {
	return isSensitiveSettingKey(key)
}

// SensitiveSettingKeys 返回全部敏感系统设置键名，调用方可用于访问审计且不包含秘密值。
func SensitiveSettingKeys() []string {
	return []string{"ai_api_key", "ai_backup_api_key", "smtp_password", "qq_reply_secret_key", "captcha.remote_secret_key"}
}

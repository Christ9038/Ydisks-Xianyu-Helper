package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ItemGroup 是商品分组的非敏感摘要：分组共用的外部 Agent 配置与成员商品标识，不包含访问令牌。
// 买家消息带商品标识且该商品属于某分组时，引擎使用分组配置而不是账号级 Agent 配置。
type ItemGroup struct {
	// ID 是分组主键，由仓储在创建时生成。
	ID string
	// CookieID 是分组所属账号。
	CookieID string
	// Name 是运营人员给分组起的展示名称。
	Name string
	// Enabled 表示该分组是否启用 Agent 回复；未启用或未填地址时命中商品回退账号级配置。
	Enabled bool
	// EndpointURL 是分组外部 Agent 的 http(s) 地址；为空时命中商品不接手。
	EndpointURL string
	// TokenConfigured 表示已保存访问令牌；令牌本身不会离开仓储的运行时读取方法。
	TokenConfigured bool
	// RequestTimeoutSeconds 是单次 Agent 请求的超时秒数。
	RequestTimeoutSeconds int
	// MaxSessionSeconds 是单轮对话（含轮询）的总时长上限秒数。
	MaxSessionSeconds int
	// OrderContextEnabled 表示 message 事件是否携带买家在当前商品下的本地订单阶段；默认关闭。
	OrderContextEnabled bool
	// Protocol 是回复协议，取 AgentProtocol* 常量。
	Protocol string
	// Model 是 openai/anthropic 协议使用的模型标识，v1 协议忽略。
	Model string
	// SystemPrompt 是 openai/anthropic 协议使用的系统提示词，为空时使用内置客服提示词，v1 协议忽略。
	SystemPrompt string
	// ItemIDs 是分组成员商品标识列表；没有成员时为空切片而非 nil。
	ItemIDs []string
}

// ItemGroupWrite 是创建或更新商品分组的一次写入命令，Agent 配置字段与账号级配置完全一致。
type ItemGroupWrite struct {
	// Name 是分组展示名称，调用方已校验非空与长度。
	Name string
	// AgentReplyWrite 是调用方已校验的 Agent 配置与令牌三态命令（retain/replace/clear）。
	AgentReplyWrite
}

// ItemGroups 读写 item_groups 与 item_group_items；令牌字段使用 secretCodec 加密落库，
// 加密用途域与账号级 Agent 令牌相同（agentTokenScope），owner 固定为账号标识。
type ItemGroups struct {
	// DB 是底层数据库连接。
	DB *sql.DB
	// Dialect 保留方言信息，与其他仓储保持一致的构造形态；当前 SQL 三方言通用。
	Dialect Dialect
	// codec 加解密访问令牌；未配置数据密钥时按项目约定明文保存。
	codec *secretCodec
}

// itemGroupColumns 是分组摘要查询的列清单；令牌只判断是否为空，不会被读入内存。
const itemGroupColumns = `id, cookie_id, name, enabled, endpoint_url,
	CASE WHEN auth_token <> '' THEN 1 ELSE 0 END,
	request_timeout_seconds, max_session_seconds, COALESCE(order_context_enabled, 0),
	protocol, model, system_prompt`

// scanItemGroup 把一行分组摘要扫描为 ItemGroup；scanner 是 QueryRow 或 Rows 的 Scan 方法。
func scanItemGroup(scanner func(dest ...any) error) (ItemGroup, error) {
	// group 保存扫描出的分组摘要，ItemIDs 先置空切片保证序列化为 []。
	group := ItemGroup{ItemIDs: []string{}}
	// enabled、tokenConfigured、orderContextEnabled 是数据库整数布尔值，非零表示真。
	var enabled, tokenConfigured, orderContextEnabled int
	// err 保存扫描错误；令牌内容不在列清单中，不会被读入内存。
	err := scanner(&group.ID, &group.CookieID, &group.Name, &enabled, &group.EndpointURL, &tokenConfigured,
		&group.RequestTimeoutSeconds, &group.MaxSessionSeconds, &orderContextEnabled,
		&group.Protocol, &group.Model, &group.SystemPrompt)
	if err != nil {
		return ItemGroup{}, err
	}
	group.Enabled, group.TokenConfigured = enabled != 0, tokenConfigured != 0
	group.OrderContextEnabled = orderContextEnabled != 0
	return group, nil
}

// attachItemIDs 读取账号全部分组成员关系并填入各分组的 ItemIDs；groups 为空时不查询。
func (g *ItemGroups) attachItemIDs(ctx context.Context, cookieID string, groups []ItemGroup) error {
	if len(groups) == 0 {
		return nil
	}
	// indexByID 把分组标识映射到 groups 下标，成员行据此归位。
	indexByID := make(map[string]int, len(groups))
	// index、group 表示当前遍历的分组下标与分组摘要。
	for index, group := range groups {
		indexByID[group.ID] = index
	}
	// rows、err 保存账号成员关系游标及查询错误；按商品标识排序保证列表稳定。
	rows, err := g.DB.QueryContext(ctx,
		`SELECT group_id, item_id FROM item_group_items WHERE cookie_id = ? ORDER BY item_id`, cookieID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		// groupID、itemID 是当前成员行的分组与商品标识。
		var groupID, itemID string
		// err 表示当前成员行的扫描错误。
		if err := rows.Scan(&groupID, &itemID); err != nil {
			return err
		}
		// index、ok 表示该成员所属分组在 groups 中的下标及是否存在；不存在说明成员指向已删分组，跳过。
		if index, ok := indexByID[groupID]; ok {
			groups[index].ItemIDs = append(groups[index].ItemIDs, itemID)
		}
	}
	return rows.Err()
}

// List 返回账号的全部商品分组（含成员），按创建时间排序；没有分组时返回空切片。
func (g *ItemGroups) List(ctx context.Context, cookieID string) ([]ItemGroup, error) {
	// rows、err 保存分组摘要游标及查询错误。
	rows, err := g.DB.QueryContext(ctx,
		`SELECT `+itemGroupColumns+` FROM item_groups WHERE cookie_id = ? ORDER BY created_at, id`, cookieID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// groups 保存扫描出的分组摘要列表，初始化为空切片保证序列化为 []。
	groups := []ItemGroup{}
	for rows.Next() {
		// group、err 保存当前行扫描出的分组摘要及扫描错误。
		group, err := scanItemGroup(rows.Scan)
		if err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	// err 表示游标遍历过程中的错误。
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// err 表示读取成员关系并填入各分组时的错误。
	if err := g.attachItemIDs(ctx, cookieID, groups); err != nil {
		return nil, err
	}
	return groups, nil
}

// Get 读取账号下单个分组的摘要（含成员）；分组不存在或不属于该账号时返回 ErrNotFound。
func (g *ItemGroups) Get(ctx context.Context, cookieID, groupID string) (ItemGroup, error) {
	// row 是按账号与分组标识限定的单行查询，跨账号访问与不存在不可区分。
	row := g.DB.QueryRowContext(ctx,
		`SELECT `+itemGroupColumns+` FROM item_groups WHERE cookie_id = ? AND id = ?`, cookieID, groupID)
	// group、err 保存扫描出的分组摘要及错误；无行时转换为 ErrNotFound。
	group, err := scanItemGroup(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return ItemGroup{}, ErrNotFound
	}
	if err != nil {
		return ItemGroup{}, err
	}
	// groups 是只含目标分组的切片，复用 attachItemIDs 填充成员后取回。
	groups := []ItemGroup{group}
	// err 表示读取成员关系时的错误。
	if err := g.attachItemIDs(ctx, cookieID, groups); err != nil {
		return ItemGroup{}, err
	}
	return groups[0], nil
}

// resolveGroupToken 按令牌三态命令计算要落库的令牌文本；setToken 为 false 表示 retain，更新时不触碰已有密文。
// owner 固定为账号标识，与账号级 Agent 令牌共用加密用途域。
func (g *ItemGroups) resolveGroupToken(cookieID string, write ItemGroupWrite) (token string, setToken bool, err error) {
	switch strings.TrimSpace(write.TokenAction) {
	case "", AgentTokenRetain:
		return "", false, nil
	case AgentTokenReplace:
		// encrypted、err 保存令牌密文及加密错误；错误不包含令牌明文。
		encrypted, err := g.codec.encrypt(agentTokenScope, cookieID, strings.TrimSpace(write.Token))
		if err != nil {
			return "", false, fmt.Errorf("加密分组 Agent 令牌: %w", err)
		}
		return encrypted, true, nil
	case AgentTokenClear:
		return "", true, nil
	default:
		return "", false, fmt.Errorf("未知的 Agent 令牌命令")
	}
}

// normalizeGroupProtocol 返回要落库的协议取值；为空时按历史默认协议 v1 保存。
func normalizeGroupProtocol(protocol string) string {
	// trimmed 是去除首尾空白后的协议取值。
	trimmed := strings.TrimSpace(protocol)
	if trimmed == "" {
		return AgentProtocolV1
	}
	return trimmed
}

// newItemGroupID 生成分组主键：16 字节随机数的十六进制文本，不可猜测且三方言列宽足够。
func newItemGroupID() (string, error) {
	// raw 保存随机字节，读取失败时拒绝创建分组而不是退化为可猜测标识。
	raw := make([]byte, 16)
	// err 表示随机源读取错误。
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("生成商品分组标识: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// Create 新建商品分组并返回摘要（成员为空）；令牌 retain/clear 时不保存令牌，replace 时加密落库。
func (g *ItemGroups) Create(ctx context.Context, cookieID string, write ItemGroupWrite) (ItemGroup, error) {
	// token、setToken、err 保存按三态命令计算的令牌文本、是否写入令牌列及加密错误；新建行 retain 与 clear 都落空串。
	token, _, err := g.resolveGroupToken(cookieID, write)
	if err != nil {
		return ItemGroup{}, err
	}
	// groupID、err 保存新生成的主键及随机源错误。
	groupID, err := newItemGroupID()
	if err != nil {
		return ItemGroup{}, err
	}
	// err 表示插入分组行时的数据库错误。
	if _, err := g.DB.ExecContext(ctx,
		`INSERT INTO item_groups
		 (id, cookie_id, name, enabled, endpoint_url, auth_token, request_timeout_seconds, max_session_seconds,
		  order_context_enabled, protocol, model, system_prompt, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		groupID, cookieID, strings.TrimSpace(write.Name), boolToInt(write.Enabled), strings.TrimSpace(write.EndpointURL), token,
		write.RequestTimeoutSeconds, write.MaxSessionSeconds, boolToInt(write.OrderContextEnabled),
		normalizeGroupProtocol(write.Protocol), strings.TrimSpace(write.Model), strings.TrimSpace(write.SystemPrompt)); err != nil {
		return ItemGroup{}, err
	}
	return g.Get(ctx, cookieID, groupID)
}

// Update 全量更新分组的 Agent 配置并返回摘要；令牌 retain 时不触碰已有密文。
// 分组不存在或不属于该账号时返回 ErrNotFound。
func (g *ItemGroups) Update(ctx context.Context, cookieID, groupID string, write ItemGroupWrite) (ItemGroup, error) {
	// err 表示分组不存在（ErrNotFound）或存在性查询错误；先查存在性是因为 MySQL 更新同值时 RowsAffected 为 0，
	// 不能用它区分“不存在”与“无变化”。
	if _, err := g.Get(ctx, cookieID, groupID); err != nil {
		return ItemGroup{}, err
	}
	// token、setToken、err 保存按三态命令计算的令牌文本、是否更新令牌列及加密错误。
	token, setToken, err := g.resolveGroupToken(cookieID, write)
	if err != nil {
		return ItemGroup{}, err
	}
	// query 是更新语句；仅在 replace/clear 时追加 auth_token 列，retain 不触碰已有密文。
	query := `UPDATE item_groups SET name = ?, enabled = ?, endpoint_url = ?,
		request_timeout_seconds = ?, max_session_seconds = ?, order_context_enabled = ?,
		protocol = ?, model = ?, system_prompt = ?, updated_at = CURRENT_TIMESTAMP`
	// args 是与 query 占位符顺序一致的参数列表。
	args := []any{strings.TrimSpace(write.Name), boolToInt(write.Enabled), strings.TrimSpace(write.EndpointURL),
		write.RequestTimeoutSeconds, write.MaxSessionSeconds, boolToInt(write.OrderContextEnabled),
		normalizeGroupProtocol(write.Protocol), strings.TrimSpace(write.Model), strings.TrimSpace(write.SystemPrompt)}
	if setToken {
		query += `, auth_token = ?`
		args = append(args, token)
	}
	query += ` WHERE cookie_id = ? AND id = ?`
	args = append(args, cookieID, groupID)
	// err 表示执行更新时的数据库错误。
	if _, err := g.DB.ExecContext(ctx, query, args...); err != nil {
		return ItemGroup{}, err
	}
	return g.Get(ctx, cookieID, groupID)
}

// Delete 删除分组及其全部成员关系；分组不存在或不属于该账号时返回 ErrNotFound。
// 成员行由外键级联删除，这里只删分组行本身。
func (g *ItemGroups) Delete(ctx context.Context, cookieID, groupID string) error {
	// result、err 保存删除结果及数据库错误。
	result, err := g.DB.ExecContext(ctx, `DELETE FROM item_groups WHERE cookie_id = ? AND id = ?`, cookieID, groupID)
	if err != nil {
		return err
	}
	// affected、err 保存实际删除行数及读取错误；为 0 说明分组不存在或不属于该账号。
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// SetItems 在一个事务内把分组成员替换为 itemIDs 并返回更新后的摘要。
// 列表中的商品若当前属于其他分组会被移入本分组（主键保证每商品至多一个分组）；
// 调用方负责去重与格式校验，空列表表示清空成员。分组不存在时返回 ErrNotFound。
func (g *ItemGroups) SetItems(ctx context.Context, cookieID, groupID string, itemIDs []string) (ItemGroup, error) {
	// tx、err 保存成员替换事务及开启错误；校验分组、删旧成员、移入商品必须原子完成。
	tx, err := g.DB.BeginTx(ctx, nil)
	if err != nil {
		return ItemGroup{}, err
	}
	defer tx.Rollback()
	// exists 保存分组是否属于该账号的查询结果，1 表示存在。
	var exists int
	// err 表示分组存在性查询错误；无行说明分组不存在或不属于该账号。
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM item_groups WHERE cookie_id = ? AND id = ?`, cookieID, groupID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ItemGroup{}, ErrNotFound
	}
	if err != nil {
		return ItemGroup{}, err
	}
	// err 表示删除本分组旧成员关系时的数据库错误。
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_group_items WHERE cookie_id = ? AND group_id = ?`, cookieID, groupID); err != nil {
		return ItemGroup{}, err
	}
	// itemID 表示当前待写入成员关系的商品标识。
	for _, itemID := range itemIDs {
		// err 表示把商品从其他分组移出（删除其既有成员行）时的数据库错误；无既有行时无副作用。
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_group_items WHERE cookie_id = ? AND item_id = ?`, cookieID, itemID); err != nil {
			return ItemGroup{}, err
		}
		// err 表示写入新成员行时的数据库错误。
		if _, err := tx.ExecContext(ctx, `INSERT INTO item_group_items (cookie_id, item_id, group_id) VALUES (?,?,?)`,
			cookieID, itemID, groupID); err != nil {
			return ItemGroup{}, err
		}
	}
	// err 表示事务提交错误；提交失败时成员关系保持原状。
	if err := tx.Commit(); err != nil {
		return ItemGroup{}, err
	}
	return g.Get(ctx, cookieID, groupID)
}

// AssignItem 把单个商品移入指定分组，groupID 为空表示移出全部分组（未分组）。
// 商品当前属于其他分组时会被移走（主键保证每商品至多一个分组）；
// 分组不存在或不属于该账号时返回 ErrNotFound 且不改变原有成员关系。
// 商品列表改组与模板发布成功后的自动归组共用这一入口。
func (g *ItemGroups) AssignItem(ctx context.Context, cookieID, itemID, groupID string) error {
	// tx、err 保存成员变更事务及开启错误；校验分组与改写成员必须原子完成，
	// 避免校验通过后分组被删留下指向不存在分组的成员行。
	tx, err := g.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if groupID != "" {
		// exists 保存分组是否属于该账号的查询结果，1 表示存在。
		var exists int
		// err 表示分组存在性查询错误；无行说明分组不存在或不属于该账号。
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM item_groups WHERE cookie_id = ? AND id = ?`, cookieID, groupID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
	}
	// err 表示删除商品既有成员行时的数据库错误；商品原本未分组时无副作用。
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_group_items WHERE cookie_id = ? AND item_id = ?`, cookieID, itemID); err != nil {
		return err
	}
	if groupID != "" {
		// err 表示写入新成员行时的数据库错误。
		if _, err := tx.ExecContext(ctx, `INSERT INTO item_group_items (cookie_id, item_id, group_id) VALUES (?,?,?)`,
			cookieID, itemID, groupID); err != nil {
			return err
		}
	}
	// err 表示事务提交错误；提交失败时成员关系保持原状。
	return tx.Commit()
}

// AssignItems 在一个事务内把多个商品批量移入指定分组，groupID 为空表示批量移出全部分组。
// 商品页批量勾选归组使用；分组不存在或不属于该账号时返回 ErrNotFound 且不改变任何成员关系，
// 全部商品要么一起改组成功、要么保持原状，不会出现改一半的状态。
func (g *ItemGroups) AssignItems(ctx context.Context, cookieID string, itemIDs []string, groupID string) error {
	// tx、err 保存批量成员变更事务及开启错误；校验分组与改写全部成员必须原子完成。
	tx, err := g.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if groupID != "" {
		// exists 保存分组是否属于该账号的查询结果，1 表示存在。
		var exists int
		// err 表示分组存在性查询错误；无行说明分组不存在或不属于该账号。
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM item_groups WHERE cookie_id = ? AND id = ?`, cookieID, groupID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
	}
	// itemID 表示当前待批量改组的一件商品标识。
	for _, itemID := range itemIDs {
		// err 表示删除该商品既有成员行时的数据库错误；原本未分组时无副作用。
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_group_items WHERE cookie_id = ? AND item_id = ?`, cookieID, itemID); err != nil {
			return err
		}
		if groupID != "" {
			// err 表示写入该商品新成员行时的数据库错误。
			if _, err := tx.ExecContext(ctx, `INSERT INTO item_group_items (cookie_id, item_id, group_id) VALUES (?,?,?)`,
				cookieID, itemID, groupID); err != nil {
				return err
			}
		}
	}
	// err 表示事务提交错误；提交失败时全部成员关系保持原状。
	return tx.Commit()
}

// Rename 只修改分组名称，不触碰该组的 Agent 配置、令牌与成员关系；
// 商品页标签式管理重命名使用，避免全量更新把 Agent 配置清掉。
// 分组不存在或不属于该账号时返回 ErrNotFound。
func (g *ItemGroups) Rename(ctx context.Context, cookieID, groupID, name string) error {
	// result、err 保存改名更新结果及数据库错误。
	result, err := g.DB.ExecContext(ctx, `UPDATE item_groups SET name = ? WHERE cookie_id = ? AND id = ?`, name, cookieID, groupID)
	if err != nil {
		return err
	}
	// affected、err 保存实际更新行数及读取错误；为 0 说明分组不存在或不属于该账号。
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// GroupBelongsToCookie 判断分组是否存在且属于该账号；模板发布预检用它校验模板绑定的分组，
// 不读取分组的 Agent 配置与令牌。groupID 为空表示未绑定分组，直接返回 false。
func (g *ItemGroups) GroupBelongsToCookie(ctx context.Context, cookieID, groupID string) (bool, error) {
	if strings.TrimSpace(groupID) == "" {
		return false, nil
	}
	// exists 保存分组是否属于该账号的查询结果，1 表示存在。
	var exists int
	// err 表示分组存在性查询错误；无行说明分组不存在或不属于该账号，按不属于处理而非报错。
	err := g.DB.QueryRowContext(ctx, `SELECT 1 FROM item_groups WHERE cookie_id = ? AND id = ?`, cookieID, groupID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// RuntimeConfigForItem 按商品查找所属分组的运行时配置，仅供引擎使用，携带已解密令牌。
// found 为 false 表示商品未分组（或标识为空），调用方应回退账号级配置；
// found 为 true 时即使分组禁用或地址为空也必须使用该配置判定接手与否，不得回退。
func (g *ItemGroups) RuntimeConfigForItem(ctx context.Context, cookieID, itemID string) (AgentReplyRuntime, bool, error) {
	if strings.TrimSpace(itemID) == "" {
		return AgentReplyRuntime{}, false, nil
	}
	// enabled、timeout、session、orderContextEnabled 是数据库原始整数值：启用开关、两个超时秒数与订单阶段携带开关。
	var enabled, timeout, session, orderContextEnabled int
	// endpoint 是分组 Agent 地址；rawToken 是库中可能已加密的令牌，解密前不得使用。
	var endpoint, rawToken string
	// protocol、model、systemPrompt 是回复协议、模型标识和系统提示词。
	var protocol, model, systemPrompt string
	// err 保存成员关系连接分组配置的查询与扫描错误；无行表示商品未分组。
	err := g.DB.QueryRowContext(ctx,
		`SELECT grp.enabled, grp.endpoint_url, grp.auth_token, grp.request_timeout_seconds, grp.max_session_seconds,
		        COALESCE(grp.order_context_enabled, 0), grp.protocol, grp.model, grp.system_prompt
		   FROM item_group_items AS member
		   JOIN item_groups AS grp ON grp.id = member.group_id AND grp.cookie_id = member.cookie_id
		  WHERE member.cookie_id = ? AND member.item_id = ?`, cookieID, itemID).
		Scan(&enabled, &endpoint, &rawToken, &timeout, &session, &orderContextEnabled, &protocol, &model, &systemPrompt)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentReplyRuntime{}, false, nil
	}
	if err != nil {
		return AgentReplyRuntime{}, false, err
	}
	// token、err 保存解密后的令牌及解密错误；错误不包含密文。
	token, err := g.codec.decrypt(agentTokenScope, cookieID, rawToken)
	if err != nil {
		return AgentReplyRuntime{}, true, fmt.Errorf("读取分组 Agent 令牌: %w", err)
	}
	return AgentReplyRuntime{
		Enabled: enabled != 0, EndpointURL: endpoint, Token: token,
		RequestTimeout: time.Duration(timeout) * time.Second, MaxSession: time.Duration(session) * time.Second,
		OrderContextEnabled: orderContextEnabled != 0,
		Protocol:            protocol, Model: model, SystemPrompt: systemPrompt,
	}, true, nil
}

// migrateLegacyItemGroupTokens 把启用数据密钥前写入的明文分组令牌升级为密文，并校验已加密行的密钥。
// 与账号级 Agent 令牌共用加密用途域，owner 为分组所属账号。
func migrateLegacyItemGroupTokens(ctx context.Context, tx *sql.Tx, codec *secretCodec) error {
	// rows、err 保存带令牌的分组行游标及查询错误。
	rows, err := tx.QueryContext(ctx, `SELECT id, cookie_id, auth_token FROM item_groups WHERE auth_token <> ''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	// legacyGroupToken 是待迁移的分组令牌行：分组标识、所属账号与库中当前的令牌文本。
	type legacyGroupToken struct{ id, cookieID, token string }
	// pending 保存需要加密或校验的分组令牌行。
	var pending []legacyGroupToken
	for rows.Next() {
		// row 保存当前扫描出的分组令牌行。
		var row legacyGroupToken
		// err 表示当前令牌行的扫描错误。
		if err := rows.Scan(&row.id, &row.cookieID, &row.token); err != nil {
			return err
		}
		pending = append(pending, row)
	}
	// err 表示游标遍历过程中的错误。
	if err := rows.Err(); err != nil {
		return err
	}
	// row 表示当前待迁移的分组令牌行。
	for _, row := range pending {
		// encrypted、err 保存密文及加密或密钥校验错误。
		encrypted, err := codec.encrypt(agentTokenScope, row.cookieID, row.token)
		if err != nil {
			return fmt.Errorf("校验分组 %s 的 Agent 令牌: %w", row.id, err)
		}
		if encrypted != row.token {
			// err 表示回写令牌密文时的数据库错误。
			if _, err := tx.ExecContext(ctx, `UPDATE item_groups SET auth_token=? WHERE id=?`, encrypted, row.id); err != nil {
				return err
			}
		}
	}
	return nil
}

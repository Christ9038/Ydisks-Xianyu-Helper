package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// nicknameHistoryScan 是从消息历史中恢复昵称时最多检查的最近消息数。
const nicknameHistoryScan = 50

// chatCardTitles 是平台卡片和提醒使用的固定标题，平台把它们放在与昵称相同的字段中。
var chatCardTitles = map[string]struct{}{
	"交易消息": {}, "系统消息": {}, "卡片消息": {}, "我完成了评价": {}, "对方完成了评价": {},
	"快给ta一个评价吧～": {}, "快给ta一个评价吧~": {}, "卖家已发货": {}, "买家已付款": {}, "买家已确认收货": {},
	"等待您发货": {}, "等待你发货": {}, "买家已拍下，待付款": {}, "超时未付款，系统关闭了订单": {}, "邀您填写售后问卷": {},
	"卖家人不错？送Ta闲鱼小红花": {}, "我发起了退款申请": {}, "订单已签收提醒": {}, "未拍摄「开箱视频」": {},
	"我已小刀，待刀成": {}, "我已成功小刀，待发货": {},
}

// IsChatCardTitle 判断文本是否是平台卡片或提醒的固定标题，而不是用户昵称。
func IsChatCardTitle(value string) bool {
	// trimmed 是去除首尾空白和方括号后的标题。
	trimmed := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(value), "["), "]")
	// matched 表示命中固定标题。
	_, matched := chatCardTitles[trimmed]
	return matched || strings.Contains(trimmed, "一条新消息")
}

// usablePeerName 返回可作为昵称使用的文本；卡片标题按缺失处理，遮罩昵称原样返回由调用方决定优先级。
func usablePeerName(value string) string {
	value = strings.TrimSpace(value)
	if IsChatCardTitle(value) {
		return ""
	}
	return value
}

// maskedPeerName 判断昵称是否被平台遮罩（如 x***3）。
func maskedPeerName(value string) bool { return strings.Contains(value, "***") }

// normalizedPeerID 去除对方标识的协议后缀；官方账号和占位标识返回空，表示不可跨会话复用。
func normalizedPeerID(value string) string {
	// peer 是去除后缀的对方标识。
	peer := strings.TrimSuffix(strings.TrimSpace(value), "@goofish")
	if peer == "0" || peer == "1400" {
		return ""
	}
	return peer
}

// UpdateSessionIdentity 更新会话对方标识、昵称和头像；空值不覆盖已有内容，遮罩昵称不覆盖已有完整昵称。
func (s *ChatStore) UpdateSessionIdentity(ctx context.Context, cookieID, chatID, buyerID, buyerName, avatarURL string) error {
	buyerName = usablePeerName(buyerName)
	if maskedPeerName(buyerName) {
		// current、currentErr 是已有昵称及读取错误；会话不存在时后续更新不会命中任何行。
		current, currentErr := s.sessionPeerName(ctx, cookieID, chatID)
		if currentErr != nil {
			return currentErr
		}
		if current != "" {
			buyerName = ""
		}
	}
	// err 保存资料更新错误。
	_, err := s.DB.ExecContext(ctx, `UPDATE chat_sessions SET
		buyer_id=CASE WHEN ?<>'' THEN ? ELSE buyer_id END,
		buyer_name=CASE WHEN ?<>'' THEN ? ELSE buyer_name END,
		buyer_avatar_url=CASE WHEN ?<>'' THEN ? ELSE buyer_avatar_url END,
		updated_at=? WHERE cookie_id=? AND chat_id=?`, buyerID, buyerID, buyerName, buyerName,
		avatarURL, avatarURL, time.Now().UTC().Unix(), cookieID, chatID)
	return err
}

// sessionPeerName 返回会话已保存的昵称；会话不存在或保存的是卡片标题时返回空。
func (s *ChatStore) sessionPeerName(ctx context.Context, cookieID, chatID string) (string, error) {
	// name 是会话摘要中的昵称。
	var name string
	// err 保存会话摘要查询错误。
	err := s.DB.QueryRowContext(ctx, `SELECT buyer_name FROM chat_sessions WHERE cookie_id=? AND chat_id=?`, cookieID, chatID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return usablePeerName(name), err
}

// AccountSessionIdentity 读取单个会话的对方标识、昵称和头像；会话不存在时返回 ErrNotFound，卡片标题按没有昵称返回。
func (s *ChatStore) AccountSessionIdentity(ctx context.Context, cookieID, chatID string) (ChatSession, error) {
	// session 只填充展示资料相关字段。
	session := ChatSession{CookieID: cookieID, ChatID: chatID}
	// err 保存单行查询错误。
	err := s.DB.QueryRowContext(ctx, `SELECT buyer_id,buyer_name,buyer_avatar_url FROM chat_sessions WHERE cookie_id=? AND chat_id=?`, cookieID, chatID).
		Scan(&session.BuyerID, &session.BuyerName, &session.BuyerAvatar)
	if errors.Is(err, sql.ErrNoRows) {
		return ChatSession{}, ErrNotFound
	}
	session.BuyerName = usablePeerName(session.BuyerName)
	return session, err
}

// ReuseSiblingIdentities 用同账号同一对方的其他会话补齐缺失的昵称和头像，返回被更新的会话。
// 只读写本地会话摘要；资料不会跨账号复用。
func (s *ChatStore) ReuseSiblingIdentities(ctx context.Context, cookieID string) ([]ChatSession, error) {
	// sessions、err 是账号全部可复用会话及读取错误。
	sessions, err := s.peerIdentities(ctx, cookieID)
	if err != nil {
		return nil, err
	}
	// known 按对方标识保存最近更新的完整昵称和头像。
	known := map[string]ChatSession{}
	// session 按更新时间从新到旧遍历。
	for _, session := range sessions {
		// peer、best 是对方标识及其已收集的资料。
		peer := normalizedPeerID(session.BuyerID)
		// best 是该对方已收集到的资料。
		best := known[peer]
		// name 是可复用的完整昵称；遮罩昵称不传播到其他会话。
		if name := usablePeerName(session.BuyerName); best.BuyerName == "" && !maskedPeerName(name) {
			best.BuyerName = name
		}
		if best.BuyerAvatar == "" {
			best.BuyerAvatar = strings.TrimSpace(session.BuyerAvatar)
		}
		known[peer] = best
	}
	// updated 保存实际补齐的会话。
	updated := []ChatSession{}
	// session 逐个补齐缺失资料。
	for _, session := range sessions {
		// best 是同一对方的可用资料；name、avatar 是补齐后的结果。
		best := known[normalizedPeerID(session.BuyerID)]
		// name、avatar 是当前会话补齐后的昵称和头像。
		name, avatar := usablePeerName(session.BuyerName), strings.TrimSpace(session.BuyerAvatar)
		if best.BuyerName != "" && (name == "" || maskedPeerName(name)) {
			name = best.BuyerName
		}
		if avatar == "" {
			avatar = best.BuyerAvatar
		}
		if name == usablePeerName(session.BuyerName) && avatar == strings.TrimSpace(session.BuyerAvatar) {
			continue
		}
		// 只替换读取时的旧值，避免覆盖期间写入的新昵称。
		if _, err = s.DB.ExecContext(ctx, `UPDATE chat_sessions SET
			buyer_name=CASE WHEN buyer_name=? THEN ? ELSE buyer_name END,
			buyer_avatar_url=CASE WHEN buyer_avatar_url=? THEN ? ELSE buyer_avatar_url END,
			updated_at=? WHERE cookie_id=? AND chat_id=?`, session.BuyerName, name, session.BuyerAvatar, avatar,
			time.Now().UTC().Unix(), cookieID, session.ChatID); err != nil {
			return updated, err
		}
		session.BuyerName, session.BuyerAvatar = name, avatar
		updated = append(updated, session)
	}
	return updated, nil
}

// peerIdentities 按更新时间从新到旧读取账号中具有对方标识的会话资料。
func (s *ChatStore) peerIdentities(ctx context.Context, cookieID string) ([]ChatSession, error) {
	// rows、err 是查询游标及错误。
	rows, err := s.DB.QueryContext(ctx, `SELECT chat_id,buyer_id,buyer_name,buyer_avatar_url FROM chat_sessions
		WHERE cookie_id=? AND buyer_id<>'' ORDER BY updated_at DESC,chat_id DESC`, cookieID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// sessions 保存读取结果。
	sessions := []ChatSession{}
	for rows.Next() {
		// session 是当前行的会话资料。
		session := ChatSession{CookieID: cookieID}
		if err = rows.Scan(&session.ChatID, &session.BuyerID, &session.BuyerName, &session.BuyerAvatar); err != nil {
			return nil, err
		}
		if normalizedPeerID(session.BuyerID) != "" {
			sessions = append(sessions, session)
		}
	}
	return sessions, rows.Err()
}

// LatestUnmaskedPeerName 从最近的普通入站消息中恢复完整昵称；没有时返回空。
func (s *ChatStore) LatestUnmaskedPeerName(ctx context.Context, cookieID, chatID string) (string, error) {
	// rows、err 是最近入站消息的发送者名称游标及查询错误。
	rows, err := s.DB.QueryContext(ctx, `SELECT sender_name FROM chat_messages
		WHERE cookie_id=? AND chat_id=? AND direction='incoming' AND sender_name<>'' AND sender_name NOT LIKE '%***%'
			AND message_type<>'system' AND sender_name<>content
		ORDER BY sent_at DESC,id DESC LIMIT ?`, cookieID, chatID, nicknameHistoryScan)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		// name 是当前消息的发送者名称。
		var name string
		if err = rows.Scan(&name); err != nil {
			return "", err
		}
		if name = usablePeerName(name); name != "" {
			return name, nil
		}
	}
	return "", rows.Err()
}

// siblingPeerName 返回同账号同一对方在其他会话中最近保存的完整昵称；没有时返回空。
func (s *ChatStore) siblingPeerName(ctx context.Context, cookieID, chatID string) (string, error) {
	// current、err 是当前会话资料及读取错误。
	current, err := s.AccountSessionIdentity(ctx, cookieID, chatID)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// peer 是当前会话的对方标识。
	peer := normalizedPeerID(current.BuyerID)
	if peer == "" {
		return "", nil
	}
	// sessions、listErr 是账号全部可复用会话及读取错误。
	sessions, listErr := s.peerIdentities(ctx, cookieID)
	if listErr != nil {
		return "", listErr
	}
	// session 按更新时间从新到旧查找同一对方。
	for _, session := range sessions {
		// name 是候选昵称。
		if name := usablePeerName(session.BuyerName); normalizedPeerID(session.BuyerID) == peer && name != "" && !maskedPeerName(name) {
			return name, nil
		}
	}
	return "", nil
}

// BuyerNicknameForAutomation 返回自动化模板使用的买家昵称。
// 依次使用会话昵称、历史消息昵称和同一买家其他会话的昵称；都没有时才返回遮罩昵称，仍没有则返回空。
func (s *ChatStore) BuyerNicknameForAutomation(ctx context.Context, cookieID, chatID string) (string, error) {
	// name、err 是会话昵称及读取错误。
	name, err := s.sessionPeerName(ctx, cookieID, chatID)
	if err != nil || name != "" && !maskedPeerName(name) {
		return name, err
	}
	// lookup 按优先级遍历其余本地来源。
	for _, lookup := range []func(context.Context, string, string) (string, error){s.LatestUnmaskedPeerName, s.siblingPeerName} {
		// fallback、lookupErr 是候选昵称及读取错误。
		fallback, lookupErr := lookup(ctx, cookieID, chatID)
		if lookupErr != nil {
			return "", lookupErr
		}
		if fallback != "" {
			return fallback, nil
		}
	}
	return name, nil
}

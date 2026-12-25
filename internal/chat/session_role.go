package chat

import (
	"context"
	"errors"
	"strings"

	"xianyu-go/internal/db"
)

// SessionRole 读取指定会话和商品的本地角色结论；缺少能力时返回 unknown。
func (s *Service) SessionRole(ctx context.Context, accountID, chatID, itemID string) (db.ChatSession, error) {
	// repository、ok 是生产环境提供的会话角色仓储及能力标识。
	repository, ok := s.repository.(sessionRoleRepository)
	if !ok {
		return db.ChatSession{CookieID: accountID, ChatID: chatID, ItemID: itemID, AccountRole: "unknown"}, nil
	}
	return repository.SessionRole(ctx, accountID, chatID, itemID)
}

// UpdateSessionRole 保存平台首次核验得到的会话角色，商品变化时仓储会拒绝旧结果覆盖。
func (s *Service) UpdateSessionRole(ctx context.Context, accountID, chatID, itemID, accountRole, buyerUserID, sellerUserID, roleSource string) error {
	// repository、ok 是生产环境提供的角色写入仓储及能力标识。
	repository, ok := s.repository.(sessionRoleRepository)
	if !ok {
		return errors.New("聊天会话角色仓储未初始化")
	}
	return repository.UpdateSessionRole(ctx, accountID, chatID, itemID, accountRole, buyerUserID, sellerUserID, roleSource)
}

// roleSourcePlatformSession 标识角色来自会话报文自带的商品卖家标识，而不是本地商品表。
const roleSourcePlatformSession = "platform_session"

// barePlatformUserID 去除平台用户标识的空白和 @goofish 后缀，便于不同报文间比较身份。
func barePlatformUserID(value string) string {
	return strings.TrimSuffix(strings.TrimSpace(value), "@goofish")
}

// assignSessionRole 为 session 填写本账号在当前商品会话中的买卖身份，仅使用本地商品表和报文已有字段，不访问平台。
// selfID、peerID 是双方平台用户标识，itemSellerID 是报文自带的商品卖家标识，可为空。
// 本地商品优先；双方都不是卖家或字段缺失时不填写，由仓储保留已有结论。
func assignSessionRole(ctx context.Context, repository sessionRoleRepository, session *db.ChatSession, selfID, peerID, itemSellerID string) error {
	if strings.TrimSpace(session.ItemID) == "" || strings.TrimSpace(selfID) == "" || strings.TrimSpace(peerID) == "" {
		return nil
	}
	// owned、err 表示会话商品是否在当前账号的本地商品表及查询错误。
	owned, err := repository.ItemExists(ctx, session.CookieID, session.ItemID)
	if err != nil {
		return err
	}
	// seller 是去除后缀的商品卖家标识。
	seller := barePlatformUserID(itemSellerID)
	switch {
	case owned:
		session.AccountRole, session.BuyerUserID, session.SellerUserID, session.RoleSource = "seller", peerID, selfID, "local_item"
	case seller == "" || seller == "0":
		return nil
	case seller == barePlatformUserID(selfID):
		session.AccountRole, session.BuyerUserID, session.SellerUserID, session.RoleSource = "seller", peerID, selfID, roleSourcePlatformSession
	case seller == barePlatformUserID(peerID):
		session.AccountRole, session.BuyerUserID, session.SellerUserID, session.RoleSource = "buyer", selfID, peerID, roleSourcePlatformSession
	default:
		return nil
	}
	session.RoleItemID = session.ItemID
	return nil
}

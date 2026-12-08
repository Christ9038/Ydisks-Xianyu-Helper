// foreign_pair_guard.go 识别并拦截同一管理端多账号之间的会话串号（#165）。

package chat

import (
	"context"
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

// siblingChatRepository 提供同主多账号下按 chat_id 查兄弟会话的能力；轻量测试替身可不实现。
type siblingChatRepository interface {
	// ListSiblingSessionsByChatID 返回同一管理用户其他账号上已存在的相同 chat_id 会话。
	ListSiblingSessionsByChatID(ctx context.Context, accountID, chatID string) ([]db.ChatSession, error)
}

// normalizePlatformUserID 去掉闲鱼协议后缀，只保留可比较的平台用户数字标识。
func normalizePlatformUserID(value string) string {
	return strings.Split(strings.TrimSpace(value), "@")[0]
}

// claimsForeignSiblingChat 判断当前账号是否在把「兄弟店与外部买家」的会话串写成「对端=兄弟店」。
// 典型脏数据：个人店已与客户会话，企业店同 chat_id 却把对端写成个人店 unb。
// 互拍（兄弟对端恰为本店）以及本店自己与客户的正常读写必须放行，不能因兄弟存在同 chat_id 就误伤。
func (s *Service) claimsForeignSiblingChat(ctx context.Context, accountID, accountUserID, chatID, peerUserID string) bool {
	// selfID 是本账号平台用户标识；缺失时无法安全判定，放行以免误伤单店部署。
	selfID := normalizePlatformUserID(accountUserID)
	// peerID 是本店本次写入或已有会话的对端标识。
	peerID := normalizePlatformUserID(peerUserID)
	if selfID == "" || strings.TrimSpace(chatID) == "" {
		return false
	}
	// siblingRepo、ok 表示生产仓储是否提供同主兄弟会话查询。
	siblingRepo, ok := s.repository.(siblingChatRepository)
	if !ok {
		return false
	}
	// siblings、err 保存同主其他账号上已存在的相同 chat_id；查询失败时保守放行，由联系人 pair 守卫兜底。
	siblings, err := siblingRepo.ListSiblingSessionsByChatID(ctx, accountID, chatID)
	if err != nil || len(siblings) == 0 {
		return false
	}
	// sibling 是同一管理用户其他账号上的同 chat_id 会话。
	for _, sibling := range siblings {
		// siblingPeer 是兄弟账号视角下的会话对端；闲小蜜与空对端不参与串号判定。
		siblingPeer := normalizePlatformUserID(sibling.BuyerID)
		if siblingPeer == "" || siblingPeer == "0" || siblingPeer == "1400" {
			continue
		}
		// 兄弟已与第三方聊天；本店对端却既不是自己、也不是该第三方（常见写成兄弟店 unb）→ 串号认领。
		if siblingPeer != selfID && peerID != "" && peerID != selfID && peerID != siblingPeer {
			return true
		}
	}
	return false
}

// hideForeignChatClaim 在确认串号认领后软隐藏本店该会话，避免列表继续展示另一店的客户消息。
// 返回隐藏失败的原因，由调用方向上传递，避免脏会话仍可见却被静默忽略。
func (s *Service) hideForeignChatClaim(ctx context.Context, accountID, chatID string) error {
	if s == nil || s.repository == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(chatID) == "" {
		return nil
	}
	if // err 保存软隐藏串号会话的写入错误。
	err := s.repository.SetSessionVisible(ctx, accountID, chatID, false); err != nil {
		return fmt.Errorf("隐藏串号会话失败: %w", err)
	}
	return nil
}

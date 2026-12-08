package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// hideFailRepository 包装生产仓储，让会话软隐藏失败，并显式转发兄弟会话查询以保持串号判定可用。
type hideFailRepository struct {
	Repository
	// hideErr 是 SetSessionVisible 应返回的错误。
	hideErr error
}

// SetSessionVisible 返回预置的隐藏失败。
func (r hideFailRepository) SetSessionVisible(context.Context, string, string, bool) error {
	return r.hideErr
}

// ListSiblingSessionsByChatID 委托真实仓储，满足 siblingChatRepository。
func (r hideFailRepository) ListSiblingSessionsByChatID(ctx context.Context, accountID, chatID string) ([]db.ChatSession, error) {
	return r.Repository.(siblingChatRepository).ListSiblingSessionsByChatID(ctx, accountID, chatID)
}

// TestRecordConversationPageRejectsUnknownSelfID 验证读不到本账号平台标识时整页报错，且不隐藏任何已有会话。
func TestRecordConversationPageRejectsUnknownSelfID(t *testing.T) {
	// store、cleanup 是隔离测试库与收尾函数。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 是本次联系人同步测试上下文。
	ctx := context.Background()
	// existing 是本店已有的正常会话，身份未知时不得被隐藏。
	existing := db.ChatSession{CookieID: "account-1", ChatID: "own-chat", BuyerID: "buyer", BuyerName: "买家", LastMessage: "你好", LastMessageAt: 50}
	if // upsertErr 保存预置会话的写入错误。
	upsertErr := store.Chats.UpsertSession(ctx, existing); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// body 是包含该会话的联系人页。
	body := map[string]any{"userConvs": []any{
		map[string]any{"singleChatUserConversation": map[string]any{
			"visible": float64(1),
			"singleChatConversation": map[string]any{
				"cid": "own-chat@goofish", "pairFirst": "account-1@goofish", "pairSecond": "buyer@goofish",
			},
		}},
	}}
	// myID 依次覆盖空字符串、纯空白和只有后缀三种无法识别的身份。
	for _, myID := range []string{"", "  ", "@goofish"} {
		if // err 保存身份未知时联系人同步的结果。
		_, err := New(store).RecordConversationPage(ctx, "account-1", myID, body); err == nil || !strings.Contains(err.Error(), "无法识别当前账号") {
			t.Fatalf("myID=%q 应返回身份无法识别错误，got %v", myID, err)
		}
	}
	// owner 是测试库默认属主。
	owner, _ := store.Users.GetByUsername(ctx, "owner")
	// visible、listErr 是同步后仍可见的会话及查询错误。
	visible, listErr := store.Chats.ListSessions(ctx, owner.ID, "account-1", 50)
	if listErr != nil || len(visible) != 1 || visible[0].ChatID != "own-chat" {
		t.Fatalf("身份未知时不得隐藏已有会话: %+v err=%v", visible, listErr)
	}
}

// TestForeignChatClaimReturnsHideFailure 验证串号会话软隐藏失败时，实时消息与历史拉取都把错误返回给调用方。
func TestForeignChatClaimReturnsHideFailure(t *testing.T) {
	// store、cleanup 是隔离测试库与收尾函数。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 是本用例上下文。
	ctx := context.Background()
	// owner 是双号共同属主。
	owner, _ := store.Users.GetByUsername(ctx, "owner")
	if // saveErr 保存兄弟账号写入错误。
	saveErr := store.Cookies.Save(ctx, "personal-shop", "unb=2481365711", owner.ID); saveErr != nil {
		t.Fatal(saveErr)
	}
	// personalSession 是兄弟店与外部买家的真实会话。
	personalSession := db.ChatSession{CookieID: "personal-shop", ChatID: "shared-chat", BuyerID: "3004309791", BuyerName: "买家"}
	if // upsertErr 保存兄弟会话写入错误。
	upsertErr := store.Chats.UpsertSession(ctx, personalSession); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// hideErr 是注入的软隐藏失败。
	hideErr := errors.New("disk full")
	// service 使用隐藏必失败的仓储。
	service := NewWithRepository(hideFailRepository{Repository: newStoreRepository(store), hideErr: hideErr})
	// stored、inserted、err 是串号实时消息的处理结果。
	stored, inserted, err := service.RecordIncoming(ctx, Incoming{
		AccountID: "account-1", AccountUserID: "2223427630275", ChatID: "shared-chat",
		BuyerID: "2481365711", BuyerName: "兄弟店", Text: "串号", MessageID: "leak", ObservedAt: 2000,
	})
	if stored != nil || inserted || !errors.Is(err, hideErr) {
		t.Fatalf("隐藏失败应返回错误且不落库: stored=%v inserted=%v err=%v", stored, inserted, err)
	}
	// historyErr 是串号会话历史拉取的处理错误。
	_, historyErr := service.RecordHistoryPage(ctx, "account-1", "shared-chat", "2223427630275",
		db.ChatSession{CookieID: "account-1", ChatID: "shared-chat", BuyerID: "2481365711"}, map[string]any{})
	if !errors.Is(historyErr, hideErr) {
		t.Fatalf("历史拉取隐藏失败应返回错误，got %v", historyErr)
	}
}

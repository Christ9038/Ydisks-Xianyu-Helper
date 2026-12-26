package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	accountmanager "xianyu-go/internal/account"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestChatIdentityHoldReleaseRules 验证风控阻断需要凭证变化且满 30 分钟才解除，凭证不可读时保持阻断。
func TestChatIdentityHoldReleaseRules(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文；now 是可推进的时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// hold 是使用可控时间的阻断记录。
	hold := newChatIdentityHold(store)
	hold.now = func() time.Time { return now }
	// admin、adminErr 是账号所属用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// save 写入新凭证。
	save := func(value string) {
		t.Helper()
		// err 保存凭证写入错误。
		if err := store.Cookies.Save(ctx, "cid", value, admin.ID); err != nil {
			t.Fatal(err)
		}
	}
	save("unb=1; cookie2=a; _m_h5_tk=t1")
	// risk 是平台风控错误。
	risk := errors.New("mtop 错误: RGV587_ERROR::SM")
	if !mtop.IsRiskVerificationErr(risk) {
		t.Fatal("测试前提错误：应识别为风控")
	}
	if hold.Note(ctx, "cid", hold.Baseline(ctx, "cid"), errors.New("connection reset")) || hold.Note(ctx, "cid", hold.Baseline(ctx, "cid"), context.Canceled) || hold.Paused(ctx, "cid") {
		t.Fatal("普通网络错误不应阻断账号")
	}
	if !hold.Note(ctx, "cid", hold.Baseline(ctx, "cid"), risk) || !hold.Paused(ctx, "cid") || hold.Paused(ctx, "other") {
		t.Fatal("风控应只阻断当前账号")
	}
	now = now.Add(time.Hour)
	if !hold.Paused(ctx, "cid") {
		t.Fatal("凭证未变化时不得到点放行")
	}
	save("unb=1; cookie2=b; _m_h5_tk=t2")
	// markErr 是记录用户重新登录时间的错误。
	if markErr := store.Cookies.MarkManualUpdated(ctx, "cid"); markErr != nil {
		t.Fatal(markErr)
	}
	if hold.Paused(ctx, "cid") {
		t.Fatal("凭证变化且满最短时长后应解除")
	}
	hold.Note(ctx, "cid", hold.Baseline(ctx, "cid"), risk)
	save("unb=1; cookie2=c; _m_h5_tk=t3")
	// markErr 是记录用户重新登录时间的错误。
	if markErr := store.Cookies.MarkManualUpdated(ctx, "cid"); markErr != nil {
		t.Fatal(markErr)
	}
	if !hold.Paused(ctx, "cid") {
		t.Fatal("未满 30 分钟不得解除")
	}
	// 账号不存在时凭证不可读，始终保持阻断；凭证出现后先补记基准。
	hold.Note(ctx, "late", hold.Baseline(ctx, "late"), risk)
	now = now.Add(time.Hour)
	if !hold.Paused(ctx, "late") {
		t.Fatal("凭证不可读时应保持阻断")
	}
	// err 保存迟到账号写入错误。
	if err := store.Cookies.Save(ctx, "late", "unb=9; cookie2=z", admin.ID); err != nil {
		t.Fatal(err)
	}
	// range 首次读取补记基准，第二次与基准一致，两次都应保持阻断。
	for range 2 {
		if !hold.Paused(ctx, "late") {
			t.Fatal("首次读到凭证只能补记基准")
		}
	}
}

// newNicknameFlow 在双账号环境上换用带昵称查询的自动化中心，发货规则使用含昵称变量的模板。
func newNicknameFlow(t *testing.T) (*dualFlow, *Adapter) {
	t.Helper()
	// f 是双账号环境；client 是连接模拟器的真实客户端。
	f := newDualFlow(t)
	// client 是连接模拟器的真实协议客户端。
	client := f.gateway.Client()
	// production 是生产适配器。
	production := newAdapter(f.store, nil, nil, newOrderDetailCoordinator(0, 0, nil))
	production.orderMTop = client
	production.chat = chat.New(f.store)
	// application 是生产装配的聊天应用服务。
	application := NewChatSendingApplication(production.chat, f.store, accountmanager.NewManager(f.store, production, nil), func() mtop.Client { return client })
	f.center = automation.NewWithDependencies(f.store, f.senders, nil, automation.CenterDependencies{MTop: client, AccountTaskClient: client, OrderDetailFetcher: production,
		BuyerNickname: func(ctx context.Context, accountID, chatID string) (string, error) {
			// session、err 是补全后的会话及错误。
			session, err := application.ResolvePeerIdentity(ctx, accountID, chatID)
			return session.PeerName, err
		}})
	return f, production
}

// TestPaidWithoutChatUsesRealNickname 验证没聊过天的买家直接付款时，模板带真实昵称且只查询一次用户资料；无昵称变量或查询失败时照常发货。
func TestPaidWithoutChatUsesRealNickname(t *testing.T) {
	// testCase 是一种发货场景。
	for name, testCase := range map[string]struct {
		// template、want 是模板与期望发送内容。
		template, want string
		// recorded 表示付款卡片先进入聊天记录；risk 表示用户查询触发风控。
		recorded, risk bool
		// calls 是期望的用户查询次数。
		calls int
	}{
		"会话未落库":     {template: "{{buyer_nickname}}，请查收", want: "买家号，请查收", calls: 1},
		"付款卡片已落库":   {template: "{{delivery.buyer_nickname}}，请查收", want: "买家号，请查收", recorded: true, calls: 1},
		"模板不含昵称不查询": {template: "请查收", want: "请查收"},
		"风控时照常发货":   {template: "{{buyer_nickname}}请查收", want: "请查收", risk: true, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			// f、production 是带昵称查询的双账号环境。
			f, production := newNicknameFlow(t)
			// templateID、templateErr 是发货模板及创建错误。
			templateID, templateErr := f.store.DeliveryTemplates.Create(f.ctx, db.DeliveryTemplateInput{UserID: f.userID, Name: "昵称模板", Enabled: true, Messages: []string{testCase.template}})
			if templateErr != nil {
				t.Fatal(templateErr)
			}
			// itemID 是使用该模板发货的商品。
			itemID := f.sellerItem(false, db.AutomationActionInput{ActionType: automation.ActionSendTemplate, DeliveryTemplateID: templateID})
			// orderID 是本场景订单。
			orderID := f.order(itemID, mtopsim.OrderInput{})
			f.gateway.PayOrder(orderID)
			// paid 是付款卡片。
			paid := f.gateway.PaidEvent(orderID)
			if testCase.recorded {
				// err 保存付款卡片落库错误。
				if err := production.HandleChatMessage(f.ctx, engine.ChatMessage{AccountID: dualSellerID, ChatID: f.gateway.Order(orderID).ChatID, SenderUserID: dualBuyerID, SenderName: "等待你发货", Text: "[付款]", MessageID: "paid", ItemID: itemID, Raw: paid}); err != nil {
					t.Fatal(err)
				}
			}
			if testCase.risk {
				f.gateway.InjectFault(mtopsim.APIChatUser, mtopsim.Fault{Ret: []string{mtopsim.RetRiskControl}})
			}
			f.deliver(dualSellerID, paid)
			// sent 是卖家发出的全部消息。
			sent := f.senders[dualSellerID].texts()
			if strings.Join(sent, "|") != testCase.want || f.gateway.CallCount(mtopsim.APIChatUser) != testCase.calls {
				t.Fatalf("sent=%v calls=%d", sent, f.gateway.CallCount(mtopsim.APIChatUser))
			}
		})
	}
}

// TestChatIdentityHoldCountsLoginDuringRequest 验证查询期间完成的登录或安全验证在满最短时长后解除阻断，查询开始前的登录不解除。
func TestChatIdentityHoldCountsLoginDuringRequest(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx、now 是测试上下文与可推进的时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// hold 是使用可控时间的阻断记录。
	hold := newChatIdentityHold(store)
	hold.now = func() time.Time { return now }
	// before 是登录前的查询基准。
	before := hold.Baseline(ctx, "cid")
	// markErr 是记录用户重新登录时间的错误。
	if markErr := store.Cookies.MarkManualUpdated(ctx, "cid"); markErr != nil {
		t.Fatal(markErr)
	}
	// after 是登录后的查询基准。
	after := hold.Baseline(ctx, "cid")
	// failure 依次为风控与登录失效。
	for _, failure := range []error{errors.New("mtop 错误: RGV587_ERROR::SM"), &mtop.SessionExpiredError{API: "测试接口"}} {
		hold.Note(ctx, "cid", after, failure)
		now = now.Add(time.Hour)
		if !hold.Paused(ctx, "cid") {
			t.Fatalf("查询开始前的登录不得解除阻断: %v", failure)
		}
		hold.Note(ctx, "cid", before, failure)
		if !hold.Paused(ctx, "cid") {
			t.Fatalf("未满最短时长不得解除: %v", failure)
		}
		now = now.Add(time.Hour)
		if hold.Paused(ctx, "cid") {
			t.Fatalf("查询期间已重新登录，应解除阻断: %v", failure)
		}
	}
	saveSecurityCookie(t, store, "unb=1; x5sec=passed")
	hold.Note(ctx, "cid", after, errors.New("mtop 错误: RGV587_ERROR::SM"))
	now = now.Add(time.Hour)
	if hold.Paused(ctx, "cid") {
		t.Fatal("查询期间已通过安全验证，应解除风控阻断")
	}
}

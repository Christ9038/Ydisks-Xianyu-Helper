package adapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// TestCloneSourceOwnsAndReadsOnce 验证真实 MTOP 客户端只读一次，越权或不存在的源不触发任何平台请求。
func TestCloneSourceOwnsAndReadsOnce(t *testing.T) {
	// store、cleanup 提供隔离 SQLite 和伪造账号，不连接真实平台。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// seedErr 创建明确属于 cid 的本地商品。
	if seedErr := store.Items.Upsert(t.Context(), &db.ItemInfoRow{CookieID: "cid", ItemID: "source", ItemTitle: "原商品"}); seedErr != nil {
		t.Fatal(seedErr)
	}
	// calls 按原子方式记录本地协议请求次数。
	var calls atomic.Int32
	// risk 控制一次新的用户操作遇到平台风控，必须立即终止而不是重试。
	var risk atomic.Bool
	// replaceCredential 模拟慢请求期间用户重新登录，必须阻止旧快照创建模板。
	var replaceCredential atomic.Bool
	// server 是 editDetail 的本地传输替身，真实签名、解析与账号节流仍执行。
	server := httptest.NewServer(http.HandlerFunc( /* writer、request 是本地协议测试的响应与请求，不记录凭证头。 */ func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if risk.Load() {
			_, _ = writer.Write([]byte(`{"ret":["FAIL_SYS_USER_VALIDATE::RGV587"]}`))
			return
		}
		if replaceCredential.Load() {
			// updateErr 在请求执行期间改写隔离数据库中的伪造凭证，验证凭证锁没有跨网络持有。
			if updateErr := store.Cookies.UpdateValueOwned(request.Context(), "cid", "unb=concurrent; _m_h5_tk=changed_fixture;", 1); updateErr != nil {
				writer.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		http.SetCookie(writer, &http.Cookie{Name: "_m_h5_tk", Value: fmt.Sprintf("reply_%d", calls.Load())})
		_, _ = writer.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"itemId":"source","quantity":"2","itemTextDTO":{"title":"原商品","desc":"原描述"},"itemPriceDTO":{"priceInCent":"1250"},"itemPostFeeDTO":{"canFreeShipping":"true"},"imageInfoDOList":[{"url":"https://fixture.invalid/main.png"}]}}`))
	}))
	defer server.Close()
	// client 通过生产构造器获取，只有测试编辑详情地址改为本地，不注入 HTTPClient 或绕过节流。
	client := mtop.NewClient()
	client.ItemEditDetailURL = server.URL
	// port 使用生产账号凭证快照与写回协调器。
	port := NewItemPublishPort(store /* 每次返回同一账号节流客户端。 */, func() mtop.Client { return client }, nil, nil, nil)
	// scope 是不存在或未授权的源身份，不得进入平台请求。
	for _, scope := range []struct {
		// user 是当前测试用户。
		user int64
		// account、item 是待查询的非敏感源标识。
		account, item string
	}{{2, "cid", "source"}, {1, "missing", "source"}, {1, "cid", "missing"}} {
		// sourceErr 必须统一为不可访问，不泄露其他用户的存在性。
		if _, sourceErr := port.ReadCloneSource(t.Context(), scope.user, scope.account, scope.item); !errors.Is(sourceErr, libraryapp.ErrCloneSourceNotFound) || calls.Load() != 0 {
			t.Fatal("未授权源触发了平台读取")
		}
	}
	// snapshot、sourceErr 验证完整业务路径，且没有平台写入请求。
	snapshot, sourceErr := port.ReadCloneSource(context.Background(), 1, "cid", "source")
	if sourceErr != nil || calls.Load() != 1 || snapshot.Template.Title != "原商品" || snapshot.Template.Description != "原描述" || snapshot.Template.PriceCents != 1250 || len(snapshot.ImageURLs) != 1 {
		t.Fatalf("源详情转换或请求上限错误，err=%v", sourceErr)
	}
	// item、readErr 验证本地源商品没有被克隆操作改写。
	item, readErr := store.Items.Get(t.Context(), "cid", "source")
	if readErr != nil || item.ItemTitle != "原商品" {
		t.Fatal("克隆修改了本地源商品")
	}
	risk.Store(true)
	// riskErr 必须沿用现有风控错误分类，本次操作只增加一个请求。
	if _, riskErr := port.ReadCloneSource(t.Context(), 1, "cid", "source"); !errors.Is(riskErr, itemapp.ErrStockRiskVerification) || calls.Load() != 2 {
		t.Fatal("风控没有立即中止，或发生了额外请求")
	}
	risk.Store(false)
	replaceCredential.Store(true)
	// credentialErr 验证平台只读成功但旧凭证快照已经失效时，不把读取结果交给模板创建。
	if _, credentialErr := port.ReadCloneSource(t.Context(), 1, "cid", "source"); !errors.Is(credentialErr, itemapp.ErrStockCredentialChanged) {
		t.Fatal("并发凭证变更后仍返回源内容")
	}
}

// TestCloneSnapshotMultiSpec 验证适配器复制所有规格、值、图片索引和 SKU 组合，不使用平台 SKU 身份。
func TestCloneSnapshotMultiSpec(t *testing.T) {
	// snapshot 是协议模型到资源库模板模型的实际转换。
	snapshot := cloneSnapshot(mtop.ItemCloneContent{Title: "多规格", Specs: []mtop.PublishSpec{{PropertyName: "颜色", SupportImage: true, Values: []mtop.PublishSpecValue{{Value: "红", ImageIndex: 0}}}}, SKUs: []mtop.PublishSKU{{PriceCents: 1500, Quantity: 2, PropertyList: []mtop.PublishSKUProperty{{PropertyText: "颜色", ValueText: "红"}}}}, SpecImages: []string{"https://fixture.invalid/red.png"}})
	if snapshot.Template.Specs == nil || snapshot.Template.Specs.Specs[0].Values[0].ImageIndex != 0 || snapshot.Template.Specs.SKUs[0].PropertyList[0].ValueText != "红" || snapshot.Template.Specs.SKUs[0].PriceCents != 1500 || snapshot.Template.Specs.SKUs[0].Quantity != 2 || snapshot.Template.ID != 0 || snapshot.Template.UserID != 0 {
		t.Fatal("规格转换丢失字段或携带了源身份")
	}
}

// TestCloneSourceIncompleteResponses 验证缺失结果、身份不符和不完整内容不被当成可复制快照。
func TestCloneSourceIncompleteResponses(t *testing.T) {
	// store、cleanup 是本测试独占的数据库与资源回收函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// seedErr 创建授权商品，避免把详情错误与本地缺失混为一谈。
	if seedErr := store.Items.Upsert(t.Context(), &db.ItemInfoRow{CookieID: "cid", ItemID: "source", ItemTitle: "原商品"}); seedErr != nil {
		t.Fatal(seedErr)
	}
	// detail 是当前需要拒绝的平台结果；只有最后一项身份匹配但内容不完整。
	for _, detail := range []*mtop.ItemEditDetail{nil, {ItemID: "other"}, {ItemID: "source"}} {
		// client 返回当前不完整结果，绝不执行商品写入。
		client := stockClientStub{fetch: /* ctx、cookies、itemID 只用于本地调用契约，不记录凭证。 */ func(context.Context, string, string) (*mtop.ItemEditDetail, error) { return detail, nil }}
		// port 复用真实凭证与归属协调，只替换平台详情结果。
		port := NewItemPublishPort(store /* 本用例的平台能力替身。 */, func() mtop.Client { return client }, nil, nil, nil)
		// sourceErr 应拒绝整个快照，不向图片或模板服务提供部分结果。
		if _, sourceErr := port.ReadCloneSource(t.Context(), 1, "cid", "source"); sourceErr == nil {
			t.Fatal("不完整源结果被放行")
		}
	}
	// cause 是模拟的平台读取故障，不允许其原文进入 HTTP 错误或普通日志。
	cause := errors.New("fixture upstream body")
	// failedClient 只返回上游错误，不执行任何商品写入。
	failedClient := stockClientStub{fetch: /* 不可信平台错误必须由应用错误分类包裹。 */ func(context.Context, string, string) (*mtop.ItemEditDetail, error) { return nil, cause }}
	// failedPort 仍执行真实归属与凭证流程。
	failedPort := NewItemPublishPort(store /* 仅替换当前平台响应。 */, func() mtop.Client { return failedClient }, nil, nil, nil)
	// upstreamErr 保留错误分类，但 Error 只能返回固定内容。
	_, upstreamErr := failedPort.ReadCloneSource(t.Context(), 1, "cid", "source")
	if !errors.Is(upstreamErr, cause) || upstreamErr.Error() != "源商品平台读取失败" {
		t.Fatal("平台错误分类丢失或暴露了原文")
	}
}

// TestCloneSourceRepositoryFailures 验证非敏感归属和商品读取故障均在解密或外部请求前结束。
func TestCloneSourceRepositoryFailures(t *testing.T) {
	// store、cleanup 只持有当前测试数据库，不会触及实际用户数据。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// port 的平台工厂一旦触发就失败，证明故障边界没有回退到外部请求。
	port := NewItemPublishPort(store /* 归属或商品存储故障不应构造平台客户端。 */, func() mtop.Client { t.Error("存储故障触发了平台能力"); return nil }, nil, nil, nil)
	// dropErr 通过删除测试商品表模拟确定性商品仓储错误。
	if _, dropErr := store.DB.ExecContext(t.Context(), `DROP TABLE item_info`); dropErr != nil {
		t.Fatal(dropErr)
	}
	// itemErr 验证真实数据库错误不会被当作未找到并继续请求。
	if _, itemErr := port.ReadCloneSource(t.Context(), 1, "cid", "source"); itemErr == nil {
		t.Fatal("商品仓储故障被吞掉")
	}
	_ = store.DB.Close()
	// ownerErr 验证属主查询故障也不会被默认允许。
	if _, ownerErr := port.ReadCloneSource(t.Context(), 1, "cid", "source"); ownerErr == nil {
		t.Fatal("归属仓储故障被吞掉")
	}
}

// TestCloneSourceOutOfStockMessage 验证库存为零的源商品返回明确的校验提示，而不是平台读取失败或通用不可用错误。
func TestCloneSourceOutOfStockMessage(t *testing.T) {
	// store、cleanup 提供隔离 SQLite 与伪造账号。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// seedErr 创建授权的本地源商品。
	if seedErr := store.Items.Upsert(t.Context(), &db.ItemInfoRow{CookieID: "cid", ItemID: "source", ItemTitle: "已售罄商品"}); seedErr != nil {
		t.Fatal(seedErr)
	}
	// server 返回库存为 0 的合法单规格详情，仅为本地协议替身。
	server := httptest.NewServer(http.HandlerFunc( /* writer、request 是本地协议响应与请求，不记录凭证头。 */ func(writer http.ResponseWriter, request *http.Request) {
		http.SetCookie(writer, &http.Cookie{Name: "_m_h5_tk", Value: "reply_soldout"})
		_, _ = writer.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"itemId":"source","quantity":"0","itemTextDTO":{"title":"已售罄商品","desc":"描述"},"itemPriceDTO":{"priceInCent":"1250"},"itemPostFeeDTO":{"canFreeShipping":"true"},"imageInfoDOList":[{"url":"https://fixture.invalid/main.png"}]}}`))
	}))
	defer server.Close()
	// client 通过生产构造器获取，仅把编辑详情地址指向本地替身。
	client := mtop.NewClient()
	client.ItemEditDetailURL = server.URL
	// port 使用真实账号凭证快照与写回协调器。
	port := NewItemPublishPort(store /* 每次返回同一账号节流客户端。 */, func() mtop.Client { return client }, nil, nil, nil)
	// sourceErr 应是带“库存为 0”提示的校验错误，且不属于平台读取失败。
	_, sourceErr := port.ReadCloneSource(t.Context(), 1, "cid", "source")
	// validation 接收校验错误以核对提示文案。
	var validation *libraryapp.ValidationError
	// upstream 用于确认该错误不是平台读取失败。
	var upstream *libraryapp.CloneSourceReadError
	if !errors.As(sourceErr, &validation) || errors.As(sourceErr, &upstream) || validation.Message != "源商品库存为 0，无法存为模板，请先补充库存后重试" {
		t.Fatalf("售罄提示错误：%v", sourceErr)
	}
}

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// batchPublishClientStub 是批量远端发布测试使用的平台客户端替身。
type batchPublishClientStub struct {
	// mtop.Client 提供未涉及本测试的方法默认实现。
	mtop.Client
	// publish 保存批量发布请求的可控行为。
	publish func(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error)
}

// PublishItem 调用测试注入的批量发布行为。
func (c batchPublishClientStub) PublishItem(ctx context.Context, cookies string, request mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
	return c.publish(ctx, cookies, request)
}

// TestItemBatchPublishPortPersistsRemoteCheckpoint 验证批量远端端口完成租约检查点和 Cookie 写回。
func TestItemBatchPublishPortPersistsRemoteCheckpoint(t *testing.T) {
	// store、cleanup 保存当前测试使用的 SQLite 存储及清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是本测试共用的非取消上下文。
	ctx := context.Background()
	// admin、adminErr 保存批次所属用户及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("读取测试用户失败: %v", adminErr)
	}
	// location 保存实物商品最终 MTOP 请求必须携带的批次发货地。
	location := mtop.PublishLocation{Area: "西湖区", City: "杭州市", DivisionID: "330106", Longitude: 120.118, Latitude: 30.259, POIID: "B0FFG7", POIName: "西湖文化广场", Province: "浙江省"}
	// locationJSON 保存 worker 重启后还原发货地使用的批次 JSON。
	locationJSON, locationErr := json.Marshal(location)
	if locationErr != nil {
		t.Fatalf("序列化测试发货地失败: %v", locationErr)
	}
	// batch 保存待发布的批次配置。
	batch := &db.ItemPublishBatch{ID: "batch-remote-port", UserID: admin.ID, DefaultCookieID: "cid", UploadDir: t.TempDir(), LocationJSON: string(locationJSON), Status: "pending"}
	// rows 保存待发布的单条明细。
	rows := []db.ItemPublishBatchRow{{RowNo: 1, CookieID: "cid", Title: "批量商品", Description: "批量描述", Price: "12.50", Quantity: 2, PostageMode: "free", ImagesJSON: `["a.png"]`, CategoryJSON: `{"cat_id":"1","cat_name":"类目","channel_cat_id":"2"}`, Status: "pending", RawJSON: `{"item_group_id":"group-1"}`}}
	// createErr 保存批次写入错误。
	if createErr := store.PublishBatches.Create(ctx, batch, rows); createErr != nil {
		t.Fatalf("创建测试批次失败: %v", createErr)
	}
	// lease 保存本次 worker 的有效租约时间。
	lease := time.Now().UTC().Add(time.Minute).Unix()
	// claimed、claimErr 保存批次租约抢占结果。
	claimed, claimErr := store.PublishBatches.ClaimBatch(ctx, batch.ID, "worker-remote", lease)
	if claimErr != nil || !claimed {
		t.Fatalf("抢占批次失败: claimed=%v err=%v", claimed, claimErr)
	}
	// storedRows、rowsErr 保存抢占后的明细行。
	storedRows, rowsErr := store.PublishBatches.Rows(ctx, batch.ID)
	if rowsErr != nil || len(storedRows) != 1 {
		t.Fatalf("读取测试明细失败: rows=%+v err=%v", storedRows, rowsErr)
	}
	// rowClaimed、rowClaimErr 保存明细租约抢占结果。
	rowClaimed, rowClaimErr := store.PublishBatches.ClaimRow(ctx, storedRows[0].ID, "worker-remote")
	if rowClaimErr != nil || !rowClaimed {
		t.Fatalf("抢占明细失败: claimed=%v err=%v", rowClaimed, rowClaimErr)
	}
	// publishCalls 记录平台调用次数，用于确认远端检查点重试不会再次创建商品。
	publishCalls := 0
	// client 是返回成功商品和新 Cookie 的平台替身。
	client := batchPublishClientStub{publish: func(_ context.Context, cookies string, request mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
		publishCalls++
		if cookies == "" || request.PriceCents != 1250 || request.Quantity != 2 || len(request.Images) != 1 {
			t.Fatalf("平台请求字段异常: cookies=%q price=%d quantity=%d images=%d", cookies, request.PriceCents, request.Quantity, len(request.Images))
		}
		if request.Location == nil || *request.Location != location {
			t.Fatalf("平台请求未携带完整发货地: location=%+v want=%+v", request.Location, location)
		}
		return &mtop.PublishItemResult{ItemID: "remote-item", ItemURL: "https://example.test/item/remote-item", Title: "批量商品", PriceText: "12.50", Quantity: 2, CategoryID: "cat-9", CategoryName: "类目九", ImageURL: "https://example.test/a.png", RawData: map[string]any{"platform": "ok"}, UpdatedCookies: "unb=2; _m_h5_tk=next"}, nil
	}}
	// port 是绑定测试数据库、平台替身和图片回调的批量远端适配器。
	port := NewItemBatchPublishPort(store, func() mtop.Client { return client }, nil, nil, nil,
		func(_ string, ref string) ([]byte, string, string, error) {
			return []byte("image"), "image/png", ref, nil
		},
		func(context.Context, string) ([]byte, string, error) { return nil, "", nil })
	// outcome、publishErr 保存远端端口结果及错误。
	outcome, publishErr := port.PublishRemoteRow(ctx, admin.ID, batchRowApplicationModel(storedRows[0]), "worker-remote", nil)
	if publishErr != nil || outcome.Result == nil || outcome.Result.ItemID != "remote-item" {
		t.Fatalf("远端端口结果异常: outcome=%+v err=%v", outcome, publishErr)
	}
	// savedRows、savedErr 保存远端检查点和明细状态。
	savedRows, savedErr := store.PublishBatches.Rows(ctx, batch.ID)
	if savedErr != nil || len(savedRows) != 1 || savedRows[0].ItemID != "remote-item" || savedRows[0].FailureKind != "post_publish" {
		t.Fatalf("远端检查点未保存: rows=%+v err=%v", savedRows, savedErr)
	}
	// 远端检查点改写 raw_json 后仍须还原目标分组，否则重试会跳过归组并标记成功。
	if groupID := batchRowApplicationModel(savedRows[0]).ItemGroupID; groupID != "group-1" {
		t.Fatalf("远端检查点丢失目标分组: group=%q raw=%s", groupID, savedRows[0].RawJSON)
	}
	// cookieValue、cookieErr 保存平台响应 Cookie 的持久化结果。
	cookieValue, cookieErr := store.Cookies.GetValue(ctx, "cid")
	if cookieErr != nil || cookieValue != "unb=2; _m_h5_tk=next" {
		t.Fatalf("响应 Cookie 未写回: value=%q err=%v", cookieValue, cookieErr)
	}
	// checkpointPort 使用缺少图片回调的适配器，验证已有远端结果可以直接恢复。
	checkpointPort := NewItemBatchPublishPort(store, func() mtop.Client { return client }, nil, nil, nil, nil, nil)
	// checkpointOutcome 保存从远端检查点恢复出的应用结果。
	// checkpointErr 保存检查点恢复阶段的错误。
	checkpointOutcome, checkpointErr := checkpointPort.PublishRemoteRow(ctx, admin.ID, batchRowApplicationModel(savedRows[0]), "worker-remote", nil)
	if checkpointErr != nil || checkpointOutcome.Result == nil || checkpointOutcome.Result.ItemID != "remote-item" {
		t.Fatalf("远端检查点重试异常: outcome=%+v err=%v", checkpointOutcome, checkpointErr)
	}
	// restored 是重试从检查点还原的结果，缺失类目或主图会把本地商品字段覆盖为空。
	restored := checkpointOutcome.Result
	if restored.CategoryID != "cat-9" || restored.CategoryName != "类目九" || restored.ImageURL == "" || len(restored.RawData) != 1 {
		t.Fatalf("检查点还原结果异常: %+v", restored)
	}
	// dropErr 是在有效租约下清除目标分组的错误。
	if dropErr := NewItemBatchRepository(store).DropItemGroupTarget(ctx, batchRowApplicationModel(savedRows[0]), "worker-remote"); dropErr != nil {
		t.Fatalf("清除目标分组失败: %v", dropErr)
	}
	// droppedRows、droppedErr 是清除后的明细行。
	droppedRows, droppedErr := store.PublishBatches.Rows(ctx, batch.ID)
	if droppedErr != nil || batchRowApplicationModel(droppedRows[0]).ItemGroupID != "" || batchPublishResultFromRow(batchRowApplicationModel(droppedRows[0])).CategoryID != "cat-9" {
		t.Fatalf("清除目标分组后检查点异常: %+v err=%v", droppedRows, droppedErr)
	}
	if publishCalls != 1 {
		t.Fatalf("远端检查点重试不应再次调用平台: calls=%d", publishCalls)
	}
}

// TestItemBatchPublishPortWaitsBeforeNetworkDeadline 验证适配器传给节流闸门的上下文不携带最终网络截止时间。
func TestItemBatchPublishPortWaitsBeforeNetworkDeadline(t *testing.T) {
	// store、cleanup 保存隔离数据库及其关闭责任。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是节流与发布流程共享的无截止生命周期上下文。
	ctx := context.Background()
	// admin、adminErr 保存测试批次的用户身份及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// batch 保存最小有效的待发布批次。
	batch := &db.ItemPublishBatch{ID: "batch-wait-budget", UserID: admin.ID, DefaultCookieID: "cid", UploadDir: t.TempDir(), LocationJSON: `{}`, Status: "pending"}
	// rows 保存批次中尚未发布的一条带图片明细。
	rows := []db.ItemPublishBatchRow{{RowNo: 1, CookieID: "cid", Title: "节流商品", Price: "1", Quantity: 1, PostageMode: "free", ImagesJSON: `["wait-image.png"]`, CategoryJSON: `{"cat_id":"1","cat_name":"类目","channel_cat_id":"2"}`, Status: "pending"}}
	// createErr 是创建测试批次及明细的持久化错误。
	if createErr := store.PublishBatches.Create(ctx, batch, rows); createErr != nil {
		t.Fatal(createErr)
	}
	// claimed、claimErr 保存批次租约的领取结果。
	claimed, claimErr := store.PublishBatches.ClaimBatch(ctx, batch.ID, "worker-wait", time.Now().UTC().Add(time.Minute).Unix())
	if claimErr != nil || !claimed {
		t.Fatalf("领取批次失败 claimed=%v err=%v", claimed, claimErr)
	}
	// storedRows、rowsErr 保存领取后的明细行。
	storedRows, rowsErr := store.PublishBatches.Rows(ctx, batch.ID)
	if rowsErr != nil || len(storedRows) != 1 {
		t.Fatalf("读取明细失败 rows=%+v err=%v", storedRows, rowsErr)
	}
	// rowClaimed、rowClaimErr 保存明细领取结果。
	rowClaimed, rowClaimErr := store.PublishBatches.ClaimRow(ctx, storedRows[0].ID, "worker-wait")
	if rowClaimErr != nil || !rowClaimed {
		t.Fatalf("领取明细失败 claimed=%v err=%v", rowClaimed, rowClaimErr)
	}
	// waited 表示节流回调已由平台客户端安排在最终发布请求前执行。
	waited := false
	// client 在模拟图片和类目准备完成后执行发布前闸门，并验证最终请求仍保留独立网络截止时间。
	client := batchPublishClientStub{publish: func(requestCtx context.Context, _ string, request mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
		if request.BeforePublish == nil {
			t.Fatal("最终发布请求缺少节流闸门")
		}
		// waitErr 保存最终发布请求前节流闸门返回的取消或租约错误。
		if waitErr := request.BeforePublish(requestCtx); waitErr != nil {
			t.Fatalf("最终发布请求前节流失败: %v", waitErr)
		}
		if !waited {
			t.Fatal("节流等待未在最终发布请求前执行")
		}
		// hasDeadline 表示适配器是否错误地把最终网络截止时间带入了节流阶段。
		if _, hasDeadline := requestCtx.Deadline(); hasDeadline {
			t.Fatal("节流阶段不应继承最终发布网络截止时间")
		}
		return &mtop.PublishItemResult{ItemID: "wait-item", Title: "节流商品", PriceText: "1", Quantity: 1}, nil
	}}
	// port 保存使用平台替身的远端发布适配器。
	port := NewItemBatchPublishPort(store, func() mtop.Client { return client }, nil, nil, nil,
		// readImage 返回固定图片内容，使测试能抵达节流与网络调用边界。
		func(string, string) ([]byte, string, string, error) {
			return []byte("image"), "image/png", "wait-image.png", nil
		},
		// downloadImage 满足远程图片端口依赖；此场景仅使用本地图片。
		func(context.Context, string) ([]byte, string, error) { return nil, "", nil })
	// waitBeforePublish 模拟可长于网络预算的节流等待，并验证它不会消耗最终请求的网络预算。
	waitBeforePublish := func(waitCtx context.Context) error {
		// hasDeadline 表示节流等待是否错误继承最终网络请求的截止时间。
		if _, hasDeadline := waitCtx.Deadline(); hasDeadline {
			return errors.New("节流等待错误继承网络截止时间")
		}
		waited = true
		return nil
	}
	// outcome、publishErr 保存远端发布结果及错误。
	outcome, publishErr := port.PublishRemoteRow(ctx, admin.ID, batchRowApplicationModel(storedRows[0]), "worker-wait", waitBeforePublish)
	if publishErr != nil || outcome.Result == nil || outcome.Result.ItemID != "wait-item" {
		t.Fatalf("节流发布结果异常 outcome=%+v err=%v", outcome, publishErr)
	}
}

// TestItemBatchPublishPortRejectsMissingDependencies 验证批量远端适配器缺少端口依赖时快速失败。
func TestItemBatchPublishPortRejectsMissingDependencies(t *testing.T) {
	// port 是未配置数据库的批量远端适配器。
	port := NewItemBatchPublishPort(nil, nil, nil, nil, nil, func(string, string) ([]byte, string, string, error) { return nil, "", "", nil }, func(context.Context, string) ([]byte, string, error) { return nil, "", nil })
	// _, publishErr 保存依赖校验错误。
	_, publishErr := port.PublishRemoteRow(context.Background(), 1, itemapp.BatchRow{BatchID: "batch"}, "worker", nil)
	if publishErr == nil {
		t.Fatal("缺少数据库时不应伪装批量远端发布成功")
	}
}

// TestBatchPublishLocationSupportsV102JSON 验证 v1.0.2 已持久化批次在重试时仍会恢复完整发货地。
func TestBatchPublishLocationSupportsV102JSON(t *testing.T) {
	// raw 保存 v1.0.2 缺少 JSON 标签时由编码器生成的 PascalCase 发货地 JSON。
	raw := `{"Area":"西湖区","City":"杭州市","DivisionID":"330106","Longitude":120.118,"Latitude":30.259,"POIID":"B0FFG7","POIName":"西湖文化广场","Province":"浙江省"}`
	// location、locationErr 保存历史 JSON 解码后的平台发货地及错误。
	location, locationErr := batchPublishLocation(raw)
	if locationErr != nil || location == nil || location.Area != "西湖区" || location.City != "杭州市" || location.DivisionID != "330106" || location.Longitude != 120.118 || location.Latitude != 30.259 || location.POIID != "B0FFG7" || location.POIName != "西湖文化广场" || location.Province != "浙江省" {
		t.Fatalf("v1.0.2 历史发货地恢复异常: location=%+v err=%v", location, locationErr)
	}
}

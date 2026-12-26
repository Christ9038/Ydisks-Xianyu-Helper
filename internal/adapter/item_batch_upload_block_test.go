package adapter

import (
	"context"
	"errors"
	"testing"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// uploadBlockFixture 是上传阻断测试的批次环境，平台调用始终返回预设的上传错误。
type uploadBlockFixture struct {
	// store 是测试数据库。
	store *db.Store
	// port 是被测批量发布适配器。
	port *ItemBatchPublishPort
	// userID 是批次所属用户。
	userID int64
	// row 是已被 worker 领取的明细。
	row itemapp.BatchRow
	// calls 是平台发布调用次数。
	calls int
	// recovered 是账号恢复回调次数。
	recovered int
}

// newUploadBlockFixture 创建一条已领取的批次明细；cause 是平台上传阶段返回的错误。
func newUploadBlockFixture(t *testing.T, cause error) *uploadBlockFixture {
	t.Helper()
	// store、cleanup 是测试数据库及清理函数。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是不取消的测试上下文。
	ctx := context.Background()
	// admin、adminErr 是批次所属用户及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// batch 是只有一条明细的批次。
	batch := &db.ItemPublishBatch{ID: "upload-block", UserID: admin.ID, DefaultCookieID: "cid", UploadDir: t.TempDir(), LocationJSON: `{}`, Status: "pending"}
	// rows 是待发布明细。
	rows := []db.ItemPublishBatchRow{{RowNo: 1, CookieID: "cid", Title: "商品", Price: "1", Quantity: 1, PostageMode: "free", ImagesJSON: `["a.png"]`, Status: "pending"}}
	if // err 是批次写入错误。
	err := store.PublishBatches.Create(ctx, batch, rows); err != nil {
		t.Fatal(err)
	}
	if // claimed、err 是批次领取结果。
	claimed, err := store.PublishBatches.ClaimBatch(ctx, batch.ID, "worker", time.Now().Add(time.Minute).Unix()); err != nil || !claimed {
		t.Fatalf("领取批次失败: %v %v", claimed, err)
	}
	// stored、rowsErr 是落库后的明细。
	stored, rowsErr := store.PublishBatches.Rows(ctx, batch.ID)
	if rowsErr != nil || len(stored) != 1 {
		t.Fatalf("读取明细失败: %v", rowsErr)
	}
	if // claimed、err 是明细领取结果。
	claimed, err := store.PublishBatches.ClaimRow(ctx, stored[0].ID, "worker"); err != nil || !claimed {
		t.Fatalf("领取明细失败: %v %v", claimed, err)
	}
	// fixture 是组装完成的测试环境。
	fixture := &uploadBlockFixture{store: store, userID: admin.ID, row: batchRowApplicationModel(stored[0])}
	// client 统计平台调用并返回上传错误。
	client := batchPublishClientStub{publish: /* 模拟图片上传被平台拒绝。 */ func(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
		fixture.calls++
		return nil, &mtop.PublishImageUploadError{Err: cause}
	}}
	fixture.port = NewItemBatchPublishPort(store /* 返回固定平台客户端。 */, func() mtop.Client { return client }, nil, nil,
		/* 统计账号恢复请求。 */ func(context.Context, string, error) { fixture.recovered++ },
		/* 返回固定图片内容。 */ func(_ string, ref string) ([]byte, string, string, error) {
			return []byte("image"), "image/png", ref, nil
		},
		/* 本测试不下载远程图片。 */ func(context.Context, string) ([]byte, string, error) { return nil, "", nil })
	return fixture
}

// publish 发布一次明细并返回错误。
func (f *uploadBlockFixture) publish() error {
	// err 是本次发布错误。
	_, err := f.port.PublishRemoteRow(context.Background(), f.userID, f.row, "worker", nil)
	return err
}

// setCookie 模拟账号凭证写回，value 是新的 Cookie 文本。
func (f *uploadBlockFixture) setCookie(t *testing.T, value string) {
	t.Helper()
	if // err 是凭证写回错误。
	err := f.store.Cookies.UpdateRenewalCookie(context.Background(), "cid", value, "", time.Now().Unix()+1); err != nil {
		t.Fatal(err)
	}
}

// login 模拟用户重新登录：写入 value 并记录登录时间。
func (f *uploadBlockFixture) login(t *testing.T, value string) {
	t.Helper()
	f.setCookie(t, value)
	// err 是登录时间写入错误。
	if err := f.store.Cookies.MarkManualUpdated(context.Background(), "cid"); err != nil {
		t.Fatal(err)
	}
}

// TestUploadSessionExpiredRecoversAndHoldsUntilLogin 验证上传时登录失效会触发账号恢复，且只有登录态变化才解除暂停。
func TestUploadSessionExpiredRecoversAndHoldsUntilLogin(t *testing.T) {
	// fixture 是登录失效的批次环境。
	fixture := newUploadBlockFixture(t, &mtop.SessionExpiredError{API: "upload"})
	fixture.setCookie(t, "unb=1; cookie2=old; _m_h5_tk=a_1")
	// err 是首次上传失败。
	err := fixture.publish()
	// uploadErr 用于确认失败属于可重试的上传阶段。
	var uploadErr *itemapp.ImageUploadError
	if !errors.As(err, &uploadErr) || !IsBatchAbortError(err) || fixture.calls != 1 || fixture.recovered != 1 {
		t.Fatalf("登录失效应中止并恢复一次: calls=%d recovered=%d err=%v", fixture.calls, fixture.recovered, err)
	}
	fixture.setCookie(t, "unb=1; cookie2=old; _m_h5_tk=b_2")
	if err = fixture.publish(); !IsBatchAbortError(err) || fixture.calls != 1 {
		t.Fatalf("令牌轮换不应解除暂停: calls=%d err=%v", fixture.calls, err)
	}
	fixture.login(t, "unb=1; cookie2=new; _m_h5_tk=b_2")
	if err = fixture.publish(); err == nil || fixture.calls != 2 {
		t.Fatalf("重新登录后应重新请求平台: calls=%d err=%v", fixture.calls, err)
	}
}

// TestUploadRiskHoldsForMinimumDuration 验证风控暂停须同时满足凭证变化与最短时长，且不影响其他账号。
func TestUploadRiskHoldsForMinimumDuration(t *testing.T) {
	// fixture 是触发风控的批次环境。
	fixture := newUploadBlockFixture(t, &mtop.RiskVerificationError{API: "upload"})
	if // err 是首次触发风控的错误。
	err := fixture.publish(); !IsBatchAbortError(err) || fixture.calls != 1 {
		t.Fatalf("风控应中止批次: calls=%d err=%v", fixture.calls, err)
	}
	if // err 是其他账号的阻断判定。
	err := fixture.port.blockedUpload("other", db.CookiePlatformRuntimeData{}); err != nil {
		t.Fatalf("其他账号不应受影响: %v", err)
	}
	// elapse 把阻断的最短时长改为已过，避免真实等待。
	elapse := func() {
		// stored 是当前阻断。
		stored, _ := fixture.port.uploadBlocks.Load("cid")
		// block 是修改后的阻断副本。
		block := stored.(publishUploadBlock)
		block.heldUntil = time.Now().Add(-time.Second)
		fixture.port.uploadBlocks.Store("cid", block)
	}
	// original 是阻断前后的登记副本，用于还原未到期状态。
	original, _ := fixture.port.uploadBlocks.Load("cid")
	elapse()
	if // err 是凭证未变化时的判定。
	err := fixture.publish(); !IsBatchAbortError(err) || fixture.calls != 1 {
		t.Fatalf("凭证未变化不应放行: calls=%d err=%v", fixture.calls, err)
	}
	fixture.port.uploadBlocks.Store("cid", original)
	fixture.login(t, "unb=1; cookie2=new")
	if // err 是未满最短时长时的判定。
	err := fixture.publish(); !IsBatchAbortError(err) || fixture.calls != 1 {
		t.Fatalf("未满最短时长不应放行: calls=%d err=%v", fixture.calls, err)
	}
	elapse()
	if // err 是条件均满足后的平台结果。
	err := fixture.publish(); err == nil || fixture.calls != 2 {
		t.Fatalf("条件满足后应重新请求平台: calls=%d err=%v", fixture.calls, err)
	}
}

// TestUploadOrdinaryFailureDoesNotHold 验证普通上传失败不中止批次，也不暂停账号。
func TestUploadOrdinaryFailureDoesNotHold(t *testing.T) {
	// fixture 是普通上传失败的批次环境。
	fixture := newUploadBlockFixture(t, errors.New("图片上传响应缺少 url"))
	// attempt 是连续两次发布的次序。
	for attempt := 1; attempt <= 2; attempt++ {
		if // err 是普通上传失败。
		err := fixture.publish(); err == nil || IsBatchAbortError(err) || fixture.calls != attempt {
			t.Fatalf("第 %d 次发布异常: calls=%d err=%v", attempt, fixture.calls, err)
		}
	}
}

// TestUploadRiskBlockIgnoresSigningToken 验证上传风控阻断满最短时长后，仅签名令牌轮换不放行，更新验证票据才放行。
func TestUploadRiskBlockIgnoresSigningToken(t *testing.T) {
	// credential 是阻断时的凭证。
	credential := db.CookiePlatformRuntimeData{ID: "cid", Value: "unb=1; _m_h5_tk=t1"}
	// port 是只使用阻断表的批量发布适配器。
	port := &ItemBatchPublishPort{}
	// uploadErr 是上传阶段的风控错误。
	uploadErr := &itemapp.ImageUploadError{Err: errors.New("RGV587_ERROR::SM")}
	// scope 是风控对应的比较范围。
	scope := blockCredentialScope(uploadErr)
	port.uploadBlocks.Store("cid", publishUploadBlock{scope: scope, fingerprint: uploadCredentialFingerprint(credential, scope), heldUntil: time.Now().Add(-time.Second), err: uploadErr})
	credential.Value = "unb=1; _m_h5_tk=t2"
	if port.blockedUpload("cid", credential) == nil {
		t.Fatal("签名令牌轮换不得解除上传风控阻断")
	}
	credential.Value = "unb=1; _m_h5_tk=t2; x5sec=passed"
	// err 是更新凭证后的阻断判断结果。
	if err := port.blockedUpload("cid", credential); err != nil {
		t.Fatalf("更新验证票据后应放行: %v", err)
	}
}

// TestUploadRiskCountsLoginDuringRequest 验证上传请求期间用户重新登录算作阻断后的更新，满最短时长即可恢复。
func TestUploadRiskCountsLoginDuringRequest(t *testing.T) {
	// fixture 是触发风控的批次环境。
	fixture := newUploadBlockFixture(t, &mtop.RiskVerificationError{API: "upload"})
	// before、err 是请求前的凭证及读取错误。
	before, err := fixture.store.Cookies.GetCookiePlatformRuntimeData(context.Background(), "cid")
	if err != nil {
		t.Fatal(err)
	}
	fixture.login(t, "unb=1; cookie2=new")
	fixture.port.blockUpload(context.Background(), before, &itemapp.ImageUploadError{Err: errors.New("RGV587_ERROR::SM")})
	// stored 是登记的阻断。
	stored, _ := fixture.port.uploadBlocks.Load("cid")
	// block 是最短时长已过的副本。
	block := stored.(publishUploadBlock)
	block.heldUntil = time.Now().Add(-time.Second)
	fixture.port.uploadBlocks.Store("cid", block)
	// current、readErr 是重新登录后的凭证及读取错误。
	current, readErr := fixture.store.Cookies.GetCookiePlatformRuntimeData(context.Background(), "cid")
	if readErr != nil || fixture.port.blockedUpload("cid", current) != nil {
		t.Fatalf("请求期间的重新登录应可解除阻断: %v", readErr)
	}
}

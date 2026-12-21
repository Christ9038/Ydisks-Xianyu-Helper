package library

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	itemapp "xianyu-go/internal/application/items"
)

// cloneSourceStub 是只记录归属参数的源端口，不连接平台，也没有源商品写入方法。
type cloneSourceStub struct {
	// snapshot 是需要复制的完整源内容。
	snapshot ProductCloneSnapshot
	// err 模拟归属、风控或详情失败。
	err error
	// calls 记录源内容读取次数，每个操作只允许一次读取。
	calls int
	// user、account、item 保存源身份，不含凭证。
	user int64
	// account 是源账号标识。
	account string
	// item 是源商品标识。
	item string
}

// ReadCloneSource 记录 userID/accountID/itemID 并返回夹具；Context 取消由生产服务的下载边界验证。
func (source *cloneSourceStub) ReadCloneSource(_ context.Context, userID int64, accountID, itemID string) (ProductCloneSnapshot, error) {
	source.calls++
	source.user, source.account, source.item = userID, accountID, itemID
	return source.snapshot, source.err
}

// TestCloneProductSuccess 验证归属路由、主图去重、规格图片索引、源不可变及模板可编辑复用。
func TestCloneProductSuccess(t *testing.T) {
	// imageService、images、blobs 提供和生产一致的图片入库契约，仅持久化介质替换为内存。
	imageService, images, _ := newTestImageService(t)
	// templates 是独立内存模板仓储，不与任何平台发布能力连接。
	templates := newFakeTemplateRepository()
	// templateService、templateErr 复用真实模板校验、归属核对和持久化。
	templateService, templateErr := NewTemplateService(templates, images, &fakeAutomationValidator{})
	if templateErr != nil {
		t.Fatal(templateErr)
	}
	// source 保存多规格源快照，全部主键和图片引用都不得写回这个对象。
	source := &cloneSourceStub{snapshot: ProductCloneSnapshot{Template: validSpecTemplate(), ImageURLs: []string{"main", "main"}, SpecImageURLs: []string{"red"}}}
	// before 是源规格图片引用，用于确认不修改源快照。
	before := append([]int64{}, source.snapshot.Template.Specs.SpecImageIDs...)
	// fetcher 返回确定性图片字节，同内容主图由图片库去重。
	fetcher := &fakeFetcher{data: map[string][]byte{"main": []byte("IMG-main"), "red": []byte("IMG-red")}}
	// service、constructErr 是真实商品克隆服务。
	service, constructErr := NewProductCloneService(source, fetcher, imageService, templateService)
	if constructErr != nil {
		t.Fatal(constructErr)
	}
	// created、cloneErr 是已保存在本地的新模板。
	created, cloneErr := service.CloneProduct(t.Context(), 1, " source-account ", " source-item ", " 可复用模板 ")
	if cloneErr != nil || source.calls != 1 || source.user != 1 || source.account != "source-account" || source.item != "source-item" || created.ID == 0 || created.Name != "可复用模板" || len(created.ImageIDs) != 1 || created.Specs == nil || len(created.Specs.SpecImageIDs) != 1 {
		t.Fatalf("克隆内容或路由错误，err=%v", cloneErr)
	}
	if !reflect.DeepEqual(before, source.snapshot.Template.Specs.SpecImageIDs) || created.Automation.PaidDelivery.Enabled {
		t.Fatal("克隆修改了源快照或启用了自动化")
	}
	// specErr 验证持久化后的完整规格仍可直接进入既有发布预检规则。
	if specErr := itemapp.ValidateBatchSpecs(created.batchSpecs()); specErr != nil {
		t.Fatal(specErr)
	}
	created.Name = "再次编辑"
	// updateErr 验证克隆模板仍可进入原有编辑流程。
	if _, updateErr := templateService.UpdateTemplate(t.Context(), created); updateErr != nil {
		t.Fatal(updateErr)
	}
	// foreignErr 验证克隆没有绕过资源库用户隔离。
	if _, foreignErr := templateService.GetTemplate(t.Context(), 2, created.ID); !errors.Is(foreignErr, ErrTemplateNotFound) {
		t.Fatal("其他用户读取了克隆模板")
	}
}

// TestCloneProductFailures 验证源拒绝、下载失败、取消和图片校验失败不会创建模板，也不会继续请求剩余图片。
func TestCloneProductFailures(t *testing.T) {
	// imageService、images 是真实图片服务和内存持久化。
	imageService, images, _ := newTestImageService(t)
	// templates 是可检查写入结果的模板仓储。
	templates := newFakeTemplateRepository()
	// templateService 是既有模板服务。
	templateService, _ := NewTemplateService(templates, images, &fakeAutomationValidator{})
	// source 初始模拟无权访问源商品。
	source := &cloneSourceStub{err: ErrCloneSourceNotFound, snapshot: ProductCloneSnapshot{Template: validTemplate(), ImageURLs: []string{"first", "second"}}}
	// fetcher 没有图片夹具，因此读取任何地址均失败。
	fetcher := &fakeFetcher{}
	// service 复用相同夹具逐个覆盖外部失败边界。
	service, _ := NewProductCloneService(source, fetcher, imageService, templateService)
	// cloneErr 记录源归属拒绝，不允许继续下载。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); !errors.Is(cloneErr, ErrCloneSourceNotFound) || len(fetcher.calls) != 0 {
		t.Fatal("越权源触发了图片请求")
	}
	source.err = nil
	// cloneErr 检查下载失败后没有第二张图片请求或模板写入。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); cloneErr == nil || len(fetcher.calls) != 1 || len(templates.templates) != 0 {
		t.Fatal("下载失败仍继续复制")
	}
	// ctx、cancel 是用户取消的请求生命周期。
	ctx, cancel := context.WithCancel(t.Context())
	fetcher.onFetch = /* fetchCtx 由当前请求控制；取消时模拟底层下载及时终止。 */ func(fetchCtx context.Context) error { cancel(); return fetchCtx.Err() }
	if _, cloneErr := service.CloneProduct(ctx, 1, "account", "item", ""); !errors.Is(cloneErr, context.Canceled) {
		t.Fatal("取消没有传播")
	}
	fetcher.onFetch = nil
	fetcher.data = map[string][]byte{"first": []byte("not-image")}
	// cloneErr 检查图片嗅探失败后不会创建模板。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); cloneErr == nil || len(templates.templates) != 0 {
		t.Fatal("非图片内容创建了模板")
	}
	// cloneErr 验证请求边界缺少身份时立即拒绝。
	if _, cloneErr := service.CloneProduct(t.Context(), 0, "", "", ""); cloneErr == nil {
		t.Fatal("缺少源身份必须拒绝")
	}
	// cloneErr 验证用户名称超长时在读取源商品前拒绝。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", strings.Repeat("字", 101)); cloneErr == nil {
		t.Fatal("超长模板名未拒绝")
	}
	source.snapshot.Template.Title = strings.Repeat("字", 101)
	// cloneErr 验证默认名称来自长源标题时必须要求用户自行选择名称，不静默截断源数据。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); cloneErr == nil {
		t.Fatal("源标题超出模板名限制未拒绝")
	}
	source.snapshot.Template.Title = "源商品"
	// canceled、stop 是在进入图片循环前已取消的请求。
	canceled, stop := context.WithCancel(t.Context())
	stop()
	// canceledErr 验证已取消请求不会启动图片读取。
	if _, canceledErr := service.CloneProduct(canceled, 1, "account", "item", ""); !errors.Is(canceledErr, context.Canceled) {
		t.Fatal("已取消请求仍进入图片下载")
	}
	fetcher.data = map[string][]byte{"first": []byte("IMG-valid")}
	images.err = errors.New("image metadata unavailable")
	// uploadErr 验证图片仓储故障不会被误判为可继续的单文件校验失败。
	if _, uploadErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); uploadErr == nil || len(templates.templates) != 0 {
		t.Fatal("图片仓储故障仍创建模板")
	}
	images.err = nil
	source.snapshot.ImageURLs = []string{"first"}
	templates.err = errors.New("template storage unavailable")
	// saveErr 验证模板写入失败时不会返回成功，已入库图片按契约保留。
	if _, saveErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); saveErr == nil || len(images.images) == 0 || len(templates.templates) != 0 {
		t.Fatal("模板仓储故障没有正确收口")
	}
	templates.err = nil
	// constructErr 验证必需端口在构造时检查。
	if _, constructErr := NewProductCloneService(nil, fetcher, imageService, templateService); constructErr == nil {
		t.Fatal("缺少源端口仍构造成功")
	}
	source.snapshot.ImageURLs = nil
	// cloneErr 验证空图片源不触发下载。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); cloneErr == nil {
		t.Fatal("无图片源必须拒绝")
	}
	source.snapshot.ImageURLs = strings.Fields(strings.Repeat("image ", 10))
	// cloneErr 验证超过主图硬上限时拒绝整个复制。
	if _, cloneErr := service.CloneProduct(t.Context(), 1, "account", "item", ""); cloneErr == nil {
		t.Fatal("超限图片必须拒绝")
	}
}

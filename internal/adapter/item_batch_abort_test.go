package adapter

import (
	"errors"
	"fmt"
	"testing"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/xianyu/mtop"
)

// TestIsBatchAbortErrorCoversRiskSessionAndToken 验证批量发布整批中止判定覆盖风控、会话失效与 Token 耗尽，
// 且包装后的错误同样生效；普通业务失败与 nil 不中止，会话判定仍只认 Session 失效。
func TestIsBatchAbortErrorCoversRiskSessionAndToken(t *testing.T) {
	// aborting 是必须终止本批次的错误样例，均经过一层包装。
	aborting := []error{
		fmt.Errorf("发布失败: %w", &mtop.RiskVerificationError{API: "publish"}),
		fmt.Errorf("发布失败: %w", &mtop.SessionExpiredError{API: "publish"}),
		fmt.Errorf("发布失败: %w", &mtop.MTopResponseError{API: "publish", Kind: mtop.MTopErrorTokenExpired, HTTPStatus: 200}),
	}
	// err 是当前中止样例。
	for _, err := range aborting {
		if !IsBatchAbortError(err) {
			t.Fatalf("应中止本批次: %v", err)
		}
	}
	if IsBatchAbortError(nil) || IsBatchAbortError(errors.New("类目不存在")) {
		t.Fatal("普通失败不应中止本批次")
	}
	if IsCredentialExpiredError(aborting[0]) || IsCredentialExpiredError(aborting[2]) {
		t.Fatal("风控与 Token 耗尽不能升级为账号会话恢复")
	}
}

// TestImageUploadBlockIsAccountScoped 验证登录或验证失败只阻断该账号，凭证更新后可重试。
func TestImageUploadBlockIsAccountScoped(t *testing.T) {
	// port 是在多个批量发布任务间共享的远端适配器。
	port := &ItemBatchPublishPort{}
	// failure 模拟需要账号人工登录的上传错误。
	failure := &mtop.PublishImageUploadError{Err: &mtop.SessionExpiredError{API: "商品图片上传接口"}}
	// account 保存被暂停的账号标识。
	account := "upload-blocked"
	// block 保存账号受阻时的凭证修订号。
	block := publishUploadBlock{revision: 5, err: &itemapp.ImageUploadError{Err: failure}}
	port.uploadBlocks.Store(account, block)
	if !IsBatchAbortError(port.blockedUpload(account, 5)) {
		t.Fatal("同一凭证必须阻断批次")
	}
	if port.blockedUpload("upload-unaffected", 5) != nil {
		t.Fatal("其他账号必须可继续发布")
	}
	if port.blockedUpload(account, 6) != nil || port.blockedUpload(account, 5) != nil {
		t.Fatal("凭证更新应清除上传阻断")
	}
}

package cards

import (
	"context"
	"errors"
	"testing"
)

// TestCardUnitCostCreateAndUpdate 覆盖单位成本：创建时省略为 0、填写换算为分、非法与超限拒绝；
// 更新时省略沿用旧值、空字符串清零，data 卡元数据更新同样写入成本。
func TestCardUnitCostCreateAndUpdate(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是记录写入模型的仓储替身。
	repository := &cardRepositoryStub{createdID: 9}
	// service 是被测卡券服务。
	service := NewService(repository)
	// base 是合法的 text 卡券草稿。
	base := Draft{Name: "组", Type: "text", TextContent: "内容", Enabled: true}

	// _, omitErr 是省略成本时的创建结果。
	if _, omitErr := service.Create(ctx, 1, base); omitErr != nil || repository.createdCard.UnitCostCents != 0 {
		t.Fatalf("省略成本应为 0: %+v err=%v", repository.createdCard, omitErr)
	}
	// withCost 是填写 1.5 元成本的草稿。
	withCost := base
	withCost.UnitCost, withCost.UnitCostSet = " 1.5 ", true
	if // costErr 是带成本草稿的创建结果。
	_, costErr := service.Create(ctx, 1, withCost); costErr != nil || repository.createdCard.UnitCostCents != 150 {
		t.Fatalf("1.5 元应换算为 150 分: %+v err=%v", repository.createdCard, costErr)
	}
	// invalid 列出非法成本：负数、三位小数、文本、超过 1000 万元。
	for _, invalid := range []string{"-1", "1.234", "abc", "10000000.01"} {
		// bad 是带非法成本的草稿。
		bad := base
		bad.UnitCost, bad.UnitCostSet = invalid, true
		// validation 是期望的校验错误类型。
		var validation *ValidationError
		if // badErr 是非法成本的创建结果。
		_, badErr := service.Create(ctx, 1, bad); !errors.As(badErr, &validation) {
			t.Fatalf("成本 %q 应被拒绝: %v", invalid, badErr)
		}
	}
	// limit 是恰好 1000 万元的成本草稿，应允许。
	limit := base
	limit.UnitCost, limit.UnitCostSet = "10000000", true
	if // limitErr 是上限成本的创建结果。
	_, limitErr := service.Create(ctx, 1, limit); limitErr != nil || repository.createdCard.UnitCostCents != 1_000_000_000 {
		t.Fatalf("上限成本应允许: err=%v", limitErr)
	}

	repository.card = Card{ID: 5, Name: "组", Type: "text", TextContent: "内容", UserID: 1, UnitCostCents: 275}
	if // keepErr 是省略成本的更新结果。
	keepErr := service.Update(ctx, 1, 5, base); keepErr != nil || repository.updatedCard.UnitCostCents != 275 {
		t.Fatalf("省略成本的更新应沿用旧值: %+v err=%v", repository.updatedCard, keepErr)
	}
	// cleared 是提交空成本的草稿，表示清零。
	cleared := base
	cleared.UnitCost, cleared.UnitCostSet = "", true
	if // clearErr 是清零成本的更新结果。
	clearErr := service.Update(ctx, 1, 5, cleared); clearErr != nil || repository.updatedCard.UnitCostCents != 0 {
		t.Fatalf("空成本应清零: %+v err=%v", repository.updatedCard, clearErr)
	}
	// badUpdate 是带非法成本的更新草稿，应在写入前拒绝。
	badUpdate := base
	badUpdate.UnitCost, badUpdate.UnitCostSet = "x", true
	repository.updatedCard = Card{}
	if // updateErr 是非法成本的更新结果。
	updateErr := service.Update(ctx, 1, 5, badUpdate); updateErr == nil || repository.updatedCard.ID != 0 {
		t.Fatalf("非法成本的更新不应写入: err=%v", updateErr)
	}

	repository.card = Card{ID: 6, Name: "库存组", Type: "data", DataContent: "k1", UserID: 1, UnitCostCents: 100}
	// metadata 是只改元数据和成本的 data 卡草稿（未提交库存正文）。
	metadata := Draft{Name: "库存组", Type: "data", Enabled: true, UnitCost: "3.20", UnitCostSet: true}
	if // metaErr 是data 卡元数据更新结果。
	metaErr := service.Update(ctx, 1, 6, metadata); metaErr != nil || repository.updatedCard.UnitCostCents != 320 || repository.updatedCard.DataContent != "k1" {
		t.Fatalf("元数据更新应写入成本且保留库存: %+v err=%v", repository.updatedCard, metaErr)
	}
}

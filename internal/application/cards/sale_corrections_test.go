package cards

import (
	"context"
	"errors"
	"testing"
	"time"
)

// textPointer 返回文本指针，用于区分省略与空字符串。
func textPointer(value string) *string { return &value }

// TestServiceRecordManualSale 验证补录的输入规范化、默认值、校验与归属。
func TestServiceRecordManualSale(t *testing.T) {
	// repository 是记录参数的内存仓储；service 是被测服务。
	repository := &cardRepositoryStub{card: Card{ID: 8, UserID: 7, Type: "data"}}
	// service 是依赖上述仓储替身的被测服务。
	service := NewService(repository)
	// ctx 是测试根上下文；before 是调用前时间，用于核对默认售出时间。
	ctx := context.Background()
	// before 是调用前的 Unix 秒，默认售出时间不得早于它。
	before := time.Now().Unix()
	// result、err 是省略可选字段的补录结果。
	result, err := service.RecordManualSale(ctx, 7, 8, ManualSaleInput{Content: " K1 ", OrderID: " o1 "})
	if err != nil || result.RecordID != 31 || !result.RemovedFromStock {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	// sale 是仓储收到的内容。
	sale := repository.manualSale
	if sale.Content != "K1" || sale.OrderID != "o1" || sale.CostCents != nil || sale.SoldAt < before || sale.UserID != 7 || sale.CardID != 8 || len(sale.OrderStatuses) != 5 {
		t.Fatalf("sale=%+v", sale)
	}
	// err 是携带自定义成本与售出时间时的补录错误，应为空。
	if _, err := service.RecordManualSale(ctx, 7, 8, ManualSaleInput{Content: "K", SoldAt: 5, UnitCost: textPointer("1.25"), AllowMissingStock: true}); err != nil ||
		*repository.manualSale.CostCents != 125 || repository.manualSale.SoldAt != 5 || !repository.manualSale.AllowMissingStock {
		t.Fatalf("自定义字段: %+v %v", repository.manualSale, err)
	}
	for /* input 是必须被校验拒绝的补录 */ _, input := range []ManualSaleInput{
		{Content: " "}, {Content: "a\nb"}, {Content: "a", SoldAt: -1}, {Content: "a", SoldAt: time.Now().Add(time.Hour).Unix()}, {Content: "a", UnitCost: textPointer("x")},
	} {
		// err 必须是可直接展示的校验错误。
		if _, err := service.RecordManualSale(ctx, 7, 8, input); !errors.As(err, new(*ValidationError)) {
			t.Fatalf("%+v err=%v", input, err)
		}
	}
	// err 是其他用户补录时的归属错误。
	if _, err := service.RecordManualSale(ctx, 9, 8, ManualSaleInput{Content: "a"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	// err 是无效用户身份的错误。
	if _, err := service.RecordManualSale(ctx, 0, 8, ManualSaleInput{Content: "a"}); !errors.Is(err, ErrInvalidUser) {
		t.Fatal(err)
	}
	repository.card.Type = "api"
	// err 是没有本地库存的卡密组被拒绝的错误。
	if _, err := service.RecordManualSale(ctx, 7, 8, ManualSaleInput{Content: "a"}); !errors.Is(err, ErrManualSaleNotData) {
		t.Fatal(err)
	}
}

// TestServiceSaleCosts 验证单条修改、批量预览与提交的金额换算、默认成本和校验。
func TestServiceSaleCosts(t *testing.T) {
	// repository 预设两条命中记录；service 是被测服务。
	repository := &cardRepositoryStub{card: Card{ID: 8, UserID: 7, Type: "api", UnitCostCents: 300}, costSummary: SaleCostSummary{Records: 2, Orders: 1, OldCostCents: 10, Fingerprint: "T"}}
	// service 是依赖上述仓储替身的被测服务。
	service := NewService(repository)
	// ctx 是测试根上下文。
	ctx := context.Background()
	// err 是正常修改单条成本的错误，应为空。
	if err := service.UpdateSaleCost(ctx, 7, 8, 4, "0.5"); err != nil || repository.costCents != 50 || repository.costRecordID != 4 {
		t.Fatalf("单条: %d %v", repository.costCents, err)
	}
	// err 是无效记录标识的错误。
	if err := service.UpdateSaleCost(ctx, 7, 8, 0, "1"); !errors.Is(err, ErrSaleRecordNotFound) {
		t.Fatal(err)
	}
	// err 是负数成本的校验错误。
	if err := service.UpdateSaleCost(ctx, 7, 8, 4, "-1"); !errors.As(err, new(*ValidationError)) {
		t.Fatal(err)
	}
	// err 是其他用户修改成本的归属错误。
	if err := service.UpdateSaleCost(ctx, 9, 8, 4, "1"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}

	// preview 是使用卡密组当前成本的预览。
	preview, err := service.PreviewSaleCosts(ctx, 7, 8, SaleCostInput{SoldFrom: 1, SoldBefore: 9, OnlyZero: true})
	if err != nil || preview.UnitCostCents != 300 || preview.NewCostCents != 600 || preview.Records != 2 || !repository.costScope.OnlyZero || repository.costScope.SoldBefore != 9 {
		t.Fatalf("预览: %+v %v", preview, err)
	}
	if preview, _ = service.PreviewSaleCosts(ctx, 7, 8, SaleCostInput{UnitCost: textPointer("")}); preview.NewCostCents != 0 {
		t.Fatalf("清零预览: %+v", preview)
	}
	for /* input 是无效条件 */ _, input := range []SaleCostInput{{SoldFrom: 5, SoldBefore: 5}, {SoldFrom: -1}, {UnitCost: textPointer("1.234")}} {
		if _, err := service.PreviewSaleCosts(ctx, 7, 8, input); !errors.As(err, new(*ValidationError)) {
			t.Fatalf("%+v: %v", input, err)
		}
		// err 是预览拒绝无效条件的校验错误。
		if _, err := service.ApplySaleCosts(ctx, 7, 8, input, "T"); !errors.As(err, new(*ValidationError)) {
			t.Fatalf("%+v: %v", input, err)
		}
	}
	// updated 是提交的记录数。
	updated, err := service.ApplySaleCosts(ctx, 7, 8, SaleCostInput{UnitCost: textPointer("3")}, preview.Fingerprint)
	if err != nil || updated != 2 || repository.costCents != 300 || repository.costToken != "T" {
		t.Fatalf("提交: %d %+v %v", updated, repository.costToken, err)
	}
	// 缺少明确成本或空范围不得提交。
	if _, err := service.ApplySaleCosts(ctx, 7, 8, SaleCostInput{}, "T"); !errors.As(err, new(*ValidationError)) {
		t.Fatal(err)
	}
	// err 是提交时缺少明确成本的校验错误。
	if _, err := service.ApplySaleCosts(ctx, 7, 8, SaleCostInput{UnitCost: textPointer("3")}, ""); !errors.As(err, new(*ValidationError)) {
		t.Fatal(err)
	}
	repository.saleErr = ErrSaleCostChanged
	// err 是预览为空时提交的校验错误。
	if _, err := service.ApplySaleCosts(ctx, 7, 8, SaleCostInput{UnitCost: textPointer("3")}, "T"); !errors.Is(err, ErrSaleCostChanged) {
		t.Fatal(err)
	}
	// err 是仓储返回的范围变化错误，应原样透传。
	if _, err := service.PreviewSaleCosts(ctx, 7, 8, SaleCostInput{}); !errors.Is(err, ErrSaleCostChanged) {
		t.Fatal(err)
	}
	// err 是预览阶段的仓储错误，应原样透传。
	if _, err := service.PreviewSaleCosts(ctx, 9, 8, SaleCostInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	// err 是其他用户预览的归属错误。
	if _, err := service.ApplySaleCosts(ctx, 9, 8, SaleCostInput{}, ""); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

package security

import (
	"context"
	"errors"
	"testing"
)

// fakeSecurityRepository 是安全中心应用服务测试使用的内存仓储，记录归属判断和详情查询入参。
type fakeSecurityRepository struct {
	// owned 是 OwnsAccount 返回的归属判断结果。
	owned bool
	// ownsErr 是 OwnsAccount 返回的读取错误。
	ownsErr error
	// detail 是 FetchViolationDetail 返回的违规详情。
	detail ViolationDetail
	// detailErr 是 FetchViolationDetail 返回的平台错误。
	detailErr error
	// detailQueries 记录收到的详情查询参数，用于断言用例已校验后的透传结果。
	detailQueries []DetailQuery
}

// OwnsAccount 返回注入的归属判断结果。
func (r *fakeSecurityRepository) OwnsAccount(context.Context, int64, string) (bool, error) {
	return r.owned, r.ownsErr
}

// FetchViolations 是安全中心应用服务测试的空实现，违规详情用例不调用。
func (r *fakeSecurityRepository) FetchViolations(context.Context, Query) (Page, error) {
	return Page{}, nil
}

// FetchViolationDetail 记录查询参数并返回注入的违规详情。
func (r *fakeSecurityRepository) FetchViolationDetail(_ context.Context, query DetailQuery) (ViolationDetail, error) {
	r.detailQueries = append(r.detailQueries, query)
	return r.detail, r.detailErr
}

// TestFetchViolationDetailValidation 验证违规详情用例在进入仓储前校验用户、账号与正整数违规编号。
func TestFetchViolationDetailValidation(t *testing.T) {
	// repository 是记录调用的假仓储。
	repository := &fakeSecurityRepository{owned: true}
	// service 是待测安全中心应用服务。
	service := NewService(repository)
	// cases 保存非法输入与期望错误。
	cases := []struct {
		// name 是当前子用例名称。
		name string
		// query 是待校验的详情查询参数。
		query DetailQuery
		// wantErr 是期望返回的校验错误。
		wantErr error
	}{
		{name: "用户无效", query: DetailQuery{UserID: 0, CookieID: "cid", PunishID: 1}, wantErr: ErrInvalidUser},
		{name: "账号为空", query: DetailQuery{UserID: 1, CookieID: " ", PunishID: 1}, wantErr: ErrInvalidCookie},
		{name: "违规编号非正数", query: DetailQuery{UserID: 1, CookieID: "cid", PunishID: 0}, wantErr: ErrInvalidPunishID},
	}
	// testCase 是当前遍历的校验用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// _, err 是违规详情查询结果与校验错误。
			if _, err := service.FetchViolationDetail(context.Background(), testCase.query); !errors.Is(err, testCase.wantErr) {
				t.Fatalf("err=%v want=%v", err, testCase.wantErr)
			}
		})
	}
	if len(repository.detailQueries) != 0 {
		t.Fatalf("非法输入不应调用仓储，实际调用 %d 次", len(repository.detailQueries))
	}
}

// TestFetchViolationDetailOwnershipAndPassthrough 验证非所有者被拒绝，所有者查询原样透传到仓储。
func TestFetchViolationDetailOwnershipAndPassthrough(t *testing.T) {
	// query 是合法的违规详情查询参数。
	query := DetailQuery{UserID: 7, CookieID: "cid", PunishID: 1206345041129}
	// deniedRepository 是账号不属于当前用户的假仓储。
	deniedRepository := &fakeSecurityRepository{owned: false}
	// _, err 是非所有者查询的错误。
	if _, err := NewService(deniedRepository).FetchViolationDetail(context.Background(), query); !errors.Is(err, ErrNotOwned) {
		t.Fatalf("非所有者应返回 ErrNotOwned，实际 %v", err)
	}
	// allowedRepository 是账号属于当前用户的假仓储。
	allowedRepository := &fakeSecurityRepository{owned: true, detail: ViolationDetail{PunishID: "1206345041129", ItemID: "1108876813178", ItemTitle: "商品名称"}}
	// detail、err 是所有者查询的结果与错误。
	detail, err := NewService(allowedRepository).FetchViolationDetail(context.Background(), query)
	if err != nil || detail != allowedRepository.detail {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	if len(allowedRepository.detailQueries) != 1 || allowedRepository.detailQueries[0] != query {
		t.Fatalf("查询参数未原样透传: %+v", allowedRepository.detailQueries)
	}
}

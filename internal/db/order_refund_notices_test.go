package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
)

// TestMultiDB_OrderRefundNotices 覆盖退款提醒登记的缺失、写入、整行覆盖、账号隔离、内容损坏与删除账号后的清理。
func TestMultiDB_OrderRefundNotices(t *testing.T) {
	// tg 是当前方言的测试数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本用例共用的上下文；s 是当前方言的仓储集合。
			ctx, s := context.Background(), tg.store
			// uid 是本用例独占的用户名。
			uid := fmt.Sprintf("%s_notice_user_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			// ok、err 表示创建测试用户的结果与错误。
			ok, err := s.Users.Create(ctx, uid, uid+"@e.com", "pw")
			if err != nil || !ok {
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user 是账号外键所需的用户。
			user, _ := s.Users.GetByUsername(ctx, uid)
			// cid 是退款提醒登记依附的账号。
			cid := fmt.Sprintf("%s_notice_cookie_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			if err = s.Cookies.Save(ctx, cid, "cv", user.ID); err != nil {
				t.Fatalf("save cookie: %v", err)
			}
			// repository 是被测仓储。
			repository := s.RefundNotices
			if _, err = repository.Get(ctx, cid, "order"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("没有登记应返回 ErrNotFound：%v", err)
			}
			// notice 是依次写入的登记；第二次验证冲突时整行覆盖。
			for _, notice := range []OrderRefundNotice{
				{CookieID: cid, OrderID: "order", PendingAt: 1_800_000_000_000, PendingKeys: []string{"p1"}},
				{CookieID: cid, OrderID: "order", MessageKeys: []string{"m1", "m2"}, NotifiedAt: 1_800_000_000_001, StatusMergeUntil: 1_800_000_000_002, CardMergeUntil: 1_800_000_000_003, CardSentAt: 1_800_000_000_004},
			} {
				if err = repository.Save(ctx, notice); err != nil {
					t.Fatal(err)
				}
				// stored、readErr 是读回的登记与错误。
				stored, readErr := repository.Get(ctx, cid, "order")
				if readErr != nil || !reflect.DeepEqual(stored, notice) {
					t.Fatalf("读回登记不一致：%+v err=%v", stored, readErr)
				}
			}
			if _, err = repository.Get(ctx, cid+"-other", "order"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("其他账号不应读到登记：%v", err)
			}
			// status 依次是未同步完成与已确认的订单状态，数字码 5 表示退款中。
			for _, status := range []string{"shipped", "5", "cancelled"} {
				// confirmedID 是当前状态对应的独占订单号。
				confirmedID := fmt.Sprintf("%s_%s_%s", cid, "order", status)
				if err = s.Orders.Upsert(ctx, confirmedID, OrderUpsertOpts{CookieID: cid, OrderStatus: status}); err != nil {
					t.Fatal(err)
				}
				if err = repository.Save(ctx, OrderRefundNotice{CookieID: cid, OrderID: confirmedID, PendingAt: 1}); err != nil {
					t.Fatal(err)
				}
			}
			// pending、listErr 是待补发且订单已确认的登记与查询错误。
			pending, listErr := repository.ListPendingConfirmed(ctx, 10)
			if listErr != nil || len(pending) != 2 || pending[0].OrderID != cid+"_order_5" || pending[1].OrderID != cid+"_order_cancelled" {
				t.Fatalf("待补发登记错误：%+v err=%v", pending, listErr)
			}
			if pending, listErr = repository.ListPendingConfirmed(ctx, 1); listErr != nil || len(pending) != 1 {
				t.Fatalf("应遵守条数上限：%+v err=%v", pending, listErr)
			}
			// column 是内容损坏时必须报错的列。
			for _, column := range []string{"pending_keys", "message_keys"} {
				if _, err = s.DB.ExecContext(ctx, `UPDATE order_refund_notices SET `+column+`='broken' WHERE cookie_id=?`, cid); err != nil {
					t.Fatal(err)
				}
				if _, err = repository.Get(ctx, cid, "order"); err == nil || errors.Is(err, ErrNotFound) {
					t.Fatalf("损坏的登记应返回解析错误：%v", err)
				}
			}
			if _, err = s.DB.ExecContext(ctx, `UPDATE order_refund_notices SET message_keys='broken' WHERE cookie_id=?`, cid); err != nil {
				t.Fatal(err)
			}
			if _, err = repository.Get(ctx, cid, "order"); err == nil || errors.Is(err, ErrNotFound) {
				t.Fatalf("损坏的登记应返回解析错误：%v", err)
			}
			if err = s.Cookies.Delete(ctx, cid); err != nil {
				t.Fatal(err)
			}
			if _, err = repository.Get(ctx, cid, "order"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("删除账号后应清理登记：%v", err)
			}
		})
	}
}

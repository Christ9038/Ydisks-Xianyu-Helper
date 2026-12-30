package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/money"
)

// orderAmountPattern 用于本次流程后续判断的订单AmountPattern
var orderAmountPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

// groupedOrderAmountPattern 用于本次流程后续判断的grouped订单AmountPattern
var groupedOrderAmountPattern = regexp.MustCompile(`^[0-9]{1,3}(?:,[0-9]{3})+(?:\.[0-9]+)?$`)

// ErrOrderConflict 用于本次流程后续判断的Err订单Conflict
var ErrOrderConflict = errors.New("订单被并发更新，请重试")

// maxOrderUpsertRetries 限制单次订单写入在乐观锁竞争下的总尝试次数，避免持续竞争无限占用请求协程。
const maxOrderUpsertRetries = 8

// maxOrderUpsertRetryDelay 限制同一订单竞争时的单次退避时长；上限保持写入恢复及时，同时打破无间隔重试造成的活锁。
const maxOrderUpsertRetryDelay = 16 * time.Millisecond

// Order 对应 orders 表。
type Order struct {
	OrderID             string
	ItemID              string
	BuyerID             string
	SpecName            string
	SpecValue           string
	Quantity            string
	Amount              string
	OrderStatus         string
	CookieID            string
	IsBargain           int
	ReceiverName        string
	ReceiverPhone       string
	ReceiverAddr        string
	ReceiverCity        string
	Version             int
	ChatID              string
	SystemShipped       bool
	PaidAt              string
	ShippedAt           string
	CompletedAt         string
	BuyerReviewedAt     string
	LastReviewRequestAt string
	ReviewRequestCount  int
	CreatedAt           string
	UpdatedAt           string
	// HasRefund 表示平台标注交易成功后有退款；RefundedCents 是已退金额（分），HasRefund 为真而金额为 0 表示平台未给出金额。
	HasRefund     bool
	RefundedCents int64
	// CancelledByUser 表示当前“已取消”由用户手动修改，而不是订单同步写入。
	CancelledByUser bool
}

// Orders 订单操作。
type Orders struct {
	DB      *sql.DB
	Dialect Dialect
	// statusObserverMu 保护 statusObserver 的并发读写；持锁期间不执行回调。
	statusObserverMu sync.Mutex
	// statusObserver 在订单状态写入提交成功后接收退款/取消迁移事件。
	statusObserver OrderStatusObserver
}

// OrderPatch 区分“字段未提供”(nil)与“显式清空”(指向空字符串)。
type OrderPatch struct {
	OrderStatus, ItemID, BuyerID, SpecName, SpecValue *string
	Quantity, Amount, ReceiverName, ReceiverPhone     *string
	ReceiverAddr, ReceiverCity, ChatID                *string
	SystemShipped                                     *bool
}

// sqlExecer 用于本次流程后续判断的sqlExecer
type sqlExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// sqlQueryExecer 用于本次流程后续判断的sql查询Execer
type sqlQueryExecer interface {
	sqlExecer
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Patch 按请求中实际出现的字段更新订单，允许显式清空字符串字段。
func (o *Orders) Patch(ctx context.Context, orderID string, patch OrderPatch) error {
	return patchOrder(ctx, o.DB, orderID, patch)
}

// PatchTx 封装PatchTx业务协调。
func (o *Orders) PatchTx(ctx context.Context, tx *sql.Tx, orderID string, patch OrderPatch) error {
	return patchOrder(ctx, tx, orderID, patch)
}

// patchOrder 封装patch订单业务协调。
func patchOrder(ctx context.Context, execer sqlExecer, orderID string, patch OrderPatch) error {
	if patch.Amount != nil {
		// normalized、ok 用于本次流程后续判断的normalized、ok
		normalized, ok := NormalizeOrderAmount(*patch.Amount)
		if !ok {
			return errors.New("订单金额必须是普通格式的非负有限数字")
		}
		patch.Amount = &normalized
	}
	// set 用于本次流程后续判断的set
	set := []string{}
	// args 用于本次流程后续判断的args
	args := []any{}
	// addString 用于本次流程后续判断的addString
	addString := func(column string, value *string) {
		if value != nil {
			set = append(set, column+"=?")
			args = append(args, *value)
		}
	}
	if patch.OrderStatus != nil {
		// assignment、statusArgs 维护手动取消标记，必须先于 order_status 赋值。
		assignment, statusArgs := cancelledByUserPatch(*patch.OrderStatus)
		set, args = append(set, assignment), append(args, statusArgs...)
	}
	addString("order_status", patch.OrderStatus)
	addString("item_id", patch.ItemID)
	addString("buyer_id", patch.BuyerID)
	addString("spec_name", patch.SpecName)
	addString("spec_value", patch.SpecValue)
	addString("quantity", patch.Quantity)
	addString("amount", patch.Amount)
	addString("receiver_name", patch.ReceiverName)
	addString("receiver_phone", patch.ReceiverPhone)
	addString("receiver_address", patch.ReceiverAddr)
	addString("receiver_city", patch.ReceiverCity)
	addString("chat_id", patch.ChatID)
	if patch.SystemShipped != nil {
		set = append(set, "system_shipped=?")
		args = append(args, boolToInt(*patch.SystemShipped))
	}
	if len(set) == 0 {
		return nil
	}
	// 版本必须一并递增，否则并发的 Upsert 会用旧快照通过版本检查并覆盖本次修改。
	set = append(set, "version=version+1", "updated_at=CURRENT_TIMESTAMP")
	args = append(args, orderID)
	// err 用于本次流程后续判断的err
	_, err := execer.ExecContext(ctx, `UPDATE orders SET `+joinSet(set)+` WHERE order_id=?`, args...)
	return err
}

// Upsert 插入或更新订单。仅更新提供的非零字段（INSERT OR IGNORE 占位 + 动态 UPDATE）。
// version 参与乐观锁，保证 WebSocket、浏览器同步和 HTTP 并发更新不会绕过状态防倒退规则。
// 写入成功后若状态从已知非退款态进入退款中或已取消，则触发已注册的状态观察者。
func (o *Orders) Upsert(ctx context.Context, orderID string, opts OrderUpsertOpts) error {
	// change、err 保存本次写入产生的状态迁移事实与执行错误。
	change, err := upsertOrder(ctx, o.DB, o.Dialect, orderID, opts)
	if err != nil {
		return err
	}
	if change != nil {
		o.notifyOrderStatusChange(*change)
	}
	return nil
}

// UpsertTx 在调用方事务内插入或更新订单。
// 事务尚未提交，因此本方法不在事务内触发状态观察者，避免事务回滚导致误通知。
func (o *Orders) UpsertTx(ctx context.Context, tx *sql.Tx, orderID string, opts OrderUpsertOpts) error {
	// err 保存事务内订单写入错误；状态观察者不在未提交事务内触发。
	_, err := upsertOrder(ctx, tx, o.Dialect, orderID, opts)
	return err
}

// BatchOrderUpsert 描述订单刷新批量 UPSERT 的一行数据。
type BatchOrderUpsert struct {
	// OrderID 是订单业务标识。
	OrderID string
	// Options 是订单可选字段集合；空字符串字段不会覆盖已有值。
	Options OrderUpsertOpts
}

// UpsertMany 为 o 的订单仓储逐条执行归属与版本 CAS；ctx 控制取消，rows 任一失败会回滚整批并返回错误。
// 仅在整批事务提交成功后，才逐条触发状态观察者，保证回滚时不会误发通知。
func (o *Orders) UpsertMany(ctx context.Context, rows []BatchOrderUpsert) error {
	if len(rows) == 0 {
		return nil
	}
	// tx、err 保存整批共用的事务及开启错误，防止后续订单冲突留下半批数据。
	tx, err := o.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// changes、err 保存批量写入记录的状态迁移事实与错误，任何单条冲突都必须使事务失败。
	changes, err := upsertManyOrders(ctx, tx, o.Dialect, rows)
	if err != nil {
		return err
	}
	// err 保存整批事务提交结果；仅提交成功后才向外触发观察者。
	if err := tx.Commit(); err != nil {
		return err
	}
	// change 保存当前已提交的订单状态迁移事实。
	for _, change := range changes {
		o.notifyOrderStatusChange(change)
	}
	return nil
}

// UpsertManyTx 使用 o 的方言在 tx 内逐单写入 rows；ctx 控制取消，错误由调用方负责回滚事务。
// 事务尚未提交，因此本方法不在事务内触发状态观察者。
func (o *Orders) UpsertManyTx(ctx context.Context, tx *sql.Tx, rows []BatchOrderUpsert) error {
	// err 保存事务内批量写入错误；观察者不在未提交事务内触发。
	_, err := upsertManyOrders(ctx, tx, o.Dialect, rows)
	return err
}

// upsertManyOrders 在调用方事务中逐单复用版本与归属 CAS；任一冲突必须返回错误，由调用方回滚整批。
// ctx 控制 SQL 与有界重试；execer 是事务执行器，dialect 决定占位插入语法，rows 保持原输入顺序。
// 返回本批产生的状态迁移事实列表，由外层在事务提交成功后触发观察者。
func upsertManyOrders(ctx context.Context, execer sqlQueryExecer, dialect Dialect, rows []BatchOrderUpsert) ([]OrderStatusChange, error) {
	// seen 在写入前拒绝同批重复订单，保持原有批量输入契约。
	seen := make(map[string]struct{}, len(rows))
	// row 是当前验证订单；先验证整批以避免无效输入产生中间写入。
	for _, row := range rows {
		if strings.TrimSpace(row.OrderID) == "" {
			return nil, errors.New("order_id 不能为空")
		}
		// exists 表示当前标识已出现，同号重复输入必须明确失败。
		if _, exists := seen[row.OrderID]; exists {
			return nil, fmt.Errorf("批量订单包含重复 order_id: %s", row.OrderID)
		}
		seen[row.OrderID] = struct{}{}
		if row.Options.Amount != "" {
			// valid 表示金额符合通用订单金额规则。
			if _, valid := NormalizeOrderAmount(row.Options.Amount); !valid {
				return nil, errors.New("订单金额必须是普通格式的非负有限数字")
			}
		}
	}
	// changes 汇总本批发生状态更新的订单，等待外层事务提交后统一通知。
	var changes []OrderStatusChange
	// row 是当前被事务保护的订单，任何写入失败都向批量调用方传播。
	for _, row := range rows {
		// 历史批量只合并订单详情和已明确匹配的会话，不写系统履约状态；未匹配会话的空值不会覆盖旧值。
		row.Options.SystemShipped = nil
		// 空状态不覆盖已有状态；占位插入为新订单提供 unknown。
		if row.Options.OrderStatus == "unknown" {
			row.Options.OrderStatus = ""
		}
		// 历史批量写入只推进砍价标记，显式 false 也不清除已有 true。
		if row.Options.IsBargain != nil && !*row.Options.IsBargain {
			row.Options.IsBargain = nil
		}
		// change、err 保存单条 CAS 写入的状态迁移事实与错误，失败时回滚整批。
		change, err := upsertOrder(ctx, execer, dialect, row.OrderID, row.Options)
		if err != nil {
			return nil, err
		}
		if change != nil {
			changes = append(changes, *change)
		}
	}
	return changes, nil
}

// SoftDelete 将订单标记为逻辑删除，保留历史数据供审计和后续恢复。
func (o *Orders) SoftDelete(ctx context.Context, orderID string) (bool, error) {
	// result、err 用于本次流程后续判断的result、err
	result, err := o.DB.ExecContext(ctx,
		`UPDATE orders SET deleted_at=CURRENT_TIMESTAMP, updated_at=CURRENT_TIMESTAMP
		  WHERE order_id=? AND deleted_at IS NULL`, orderID)
	if err != nil {
		return false, err
	}
	// changed、err 用于本次流程后续判断的changed、err
	changed, err := result.RowsAffected()
	return changed > 0, err
}

// upsertOrder 写入一条订单并以版本列防止并发更新覆盖状态推进。
// ctx 控制数据库操作及竞争退避；同一版本竞争会在有界、可取消的等待后重读并重试，超出次数返回 ErrOrderConflict。
// execer 为连接池或调用方事务，dialect 决定插入语法；orderID 标识订单，opts 仅合并提供字段，跨账号返回 ErrForbidden。
// 当 CAS 命中且本次写入携带新状态时返回对应的状态迁移事实，供外层在事务提交后触发观察者。
func upsertOrder(ctx context.Context, execer sqlQueryExecer, dialect Dialect, orderID string, opts OrderUpsertOpts) (*OrderStatusChange, error) {
	if orderID == "" {
		return nil, errors.New("order_id 不能为空")
	}
	opts.ItemID = strings.TrimSpace(opts.ItemID)
	if opts.Amount != "" {
		// normalized、ok 保存无货币符号的金额及合法性，拒绝非有限值与歧义格式。
		normalized, ok := NormalizeOrderAmount(opts.Amount)
		if !ok {
			return nil, errors.New("订单金额必须是普通格式的非负有限数字")
		}
		opts.Amount = normalized
	}
	// err 保存初始占位插入失败；主键冲突不授权覆盖，仍须经过下方归属和版本检查。
	_, err := execer.ExecContext(ctx,
		dialectInsertIgnorePrefix(dialect)+` INTO orders (order_id, item_id, buyer_id, cookie_id, order_status, version)
		 VALUES (?, ?, ?, ?, 'unknown', 1)`+dialectInsertIgnore(dialect, []string{"order_id"}),
		orderID, opts.ItemID, opts.BuyerID, opts.CookieID)
	if err != nil {
		return nil, err
	}

	// inTx 表示写入发生在调用方事务内。
	_, inTx := execer.(*sql.Tx)
	for // attempt 是本次有界 CAS 尝试序号，最后一次失败不再退避。
	attempt := 0; attempt < maxOrderUpsertRetries; attempt++ {
		// refundFacts 是本地已保存的退款相关事实。
		var refundFacts storedRefundFacts
		// existingCookie、existingStatus、deletedAt、existingCompletedAt 保存当前归属、阶段、软删除标记与已有确认收货时间。
		var existingCookie, existingStatus, deletedAt, existingCompletedAt sql.NullString
		// version 是读取快照的版本，必须与实际 UPDATE 时的版本匹配。
		var version int
		// snapshotQuery 读取当前归属与版本；MySQL 可重复读事务的普通读取始终返回旧快照，
		// 冲突重试必须改用加锁读取才能看到并发提交后的最新版本。
		snapshotQuery := `SELECT cookie_id,order_status,version,deleted_at,COALESCE(completed_at,''),COALESCE(amount,''),has_refund,cancelled_by_user FROM orders WHERE order_id=?`
		if attempt > 0 && inTx && dialect == DialectMySQL {
			snapshotQuery += ` FOR UPDATE`
		}
		if // err 保存占位插入后的快照读取失败，失败时不执行猜测性更新。
		err := execer.QueryRowContext(ctx, snapshotQuery, orderID).
			Scan(&existingCookie, &existingStatus, &version, &deletedAt, &existingCompletedAt, &refundFacts.amount, &refundFacts.hasRefund, &refundFacts.cancelledByUser); err != nil {
			return nil, err
		}
		if opts.CookieID != "" && existingCookie.Valid && existingCookie.String != "" && existingCookie.String != opts.CookieID {
			return nil, ErrForbidden
		}

		// current 是过滤状态倒退与已有事件时间后的候选字段，不修改调用方传入的 opts。
		current := opts
		if current.OrderStatus != "" && !shouldUpdateOrderStatus(existingStatus.String, current.OrderStatus, current.PlatformSnapshot) {
			current.OrderStatus = ""
		}
		refundFacts.status = existingStatus.String
		current = protectRefundFacts(refundFacts, current)
		// 列表同步带来的确认收货时间只用于补记刚漏掉的确认收货事件，其余一律丢弃，避免历史订单进入自动化。
		if current.CompletedAt != "" && !shouldBackfillCompletedAt(existingStatus.String, existingCompletedAt.String, current, time.Now()) {
			current.CompletedAt = ""
		}
		// set、args 保存本次合并字段和参数，最终追加旧版本及旧账号作原子写入条件。
		set, args := orderUpsertAssignments(current)
		if deletedAt.Valid && deletedAt.String != "" {
			set = append(set, "deleted_at=NULL")
		}
		if len(set) == 0 {
			return nil, nil
		}
		set = append(set, "version=version+1", "updated_at=CURRENT_TIMESTAMP")
		args = append(args, orderID, version, existingCookie.String)
		// res、err 保存带旧账号和版本条件的 UPDATE 结果，不能仅依赖前置 SELECT 授权。
		res, err := execer.ExecContext(ctx,
			`UPDATE orders SET `+joinSet(set)+` WHERE order_id=? AND version=? AND COALESCE(cookie_id,'')=?`, args...)
		if err != nil {
			return nil, err
		}
		// n、rowsErr 保存实际 CAS 命中行数及驱动错误；零行必须重读归属，不能当作写入成功。
		n, rowsErr := res.RowsAffected()
		if rowsErr != nil {
			return nil, rowsErr
		}
		if n == 1 {
			if current.OrderStatus == "" {
				return nil, nil
			}
			return &OrderStatusChange{
				OrderID:   orderID,
				CookieID:  cookieIDOf(opts.CookieID, existingCookie.String),
				OldStatus: existingStatus.String,
				NewStatus: current.OrderStatus,
				ItemID:    current.ItemID,
				BuyerID:   current.BuyerID,
				Amount:    current.Amount,
				Quantity:  current.Quantity,
				Version:   version + 1,
				// 只有本次写入首次带来退款标记才算新的退款事实。
				RefundRecorded: current.HasRefund && refundFacts.hasRefund == 0,
			}, nil
		}
		if attempt+1 < maxOrderUpsertRetries {
			// retryErr 保存等待下一次乐观锁读取期间的取消错误；调用方取消后不得继续占用数据库连接。
			retryErr := waitOrderUpsertRetry(ctx, attempt)
			if retryErr != nil {
				return nil, retryErr
			}
		}
	}
	return nil, ErrOrderConflict
}

// soldCompletionBackfillWindow 是允许由订单列表补记确认收货时间的最长延迟，与自动求小红花窗口一致。
const soldCompletionBackfillWindow = AutoFlowerWindow

// shouldBackfillCompletedAt 判断订单列表给出的确认收货时间能否写入：本地原本跟踪着待发货或已发货的订单，
// 本次变为交易成功、本地尚无确认收货时间，且该时间在 now 之前的补记窗口内。新发现的订单占位状态为 unknown，因此不会写入。
func shouldBackfillCompletedAt(existingStatus, existingCompletedAt string, candidate OrderUpsertOpts, now time.Time) bool {
	if candidate.OrderStatus != "completed" || strings.TrimSpace(existingCompletedAt) != "" {
		return false
	}
	// status 是去除首尾空白的本地原状态，兼容历史数字码。
	status := strings.TrimSpace(existingStatus)
	if status != "shipped" && status != "3" && !slices.Contains(pendingShipStatuses, status) {
		return false
	}
	// completedAt、err 是解析后的确认收货时间及格式错误。
	completedAt, err := time.Parse(time.RFC3339, candidate.CompletedAt)
	return err == nil && now.Sub(completedAt) <= soldCompletionBackfillWindow
}

// waitOrderUpsertRetry 在订单版本比较失败后执行有上限的指数退避。
// ctx 由 Upsert 调用方拥有；返回其取消或截止错误，成功返回 nil 供调用方重新读取最新版本。
func waitOrderUpsertRetry(ctx context.Context, attempt int) error {
	// delay 保存本次冲突后的等待时间，避免两个写入协程立即重复读取同一旧版本。
	delay := orderUpsertRetryDelay(attempt)
	// timer 负责在退避到期后唤醒当前调用；函数返回前停止计时器以释放运行时资源。
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// orderUpsertRetryDelay 根据已经失败的次数计算下一次订单乐观锁重试的等待时间。
// attempt 小于零按首次失败处理；返回值不超过 maxOrderUpsertRetryDelay，避免高竞争时产生不可接受的请求延迟。
func orderUpsertRetryDelay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	// delay 保存以 1ms 为起点的指数退避时间；超过上限时统一使用上限，防止位移计算放大等待。
	delay := time.Millisecond << min(attempt, 4)
	if delay > maxOrderUpsertRetryDelay {
		return maxOrderUpsertRetryDelay
	}
	return delay
}

// orderUpsertAssignments 封装订单UpsertAssignments业务协调。
func orderUpsertAssignments(opts OrderUpsertOpts) ([]string, []any) {
	// set 用于本次流程后续判断的set
	set := []string{}
	// args 用于本次流程后续判断的args
	args := []any{}
	// add 用于本次流程后续判断的add
	add := func(column string, value any, present bool) {
		if present {
			set = append(set, column+"=?")
			args = append(args, value)
		}
	}
	if opts.SystemShipped != nil {
		add("system_shipped", boolToInt(*opts.SystemShipped), true)
	}
	if opts.IsBargain != nil {
		add("is_bargain", boolToInt(*opts.IsBargain), true)
	}
	// 退款标记只增不减；列表同步不带金额时保留已保存的金额，详情读不出唯一金额时改为未知。
	add("has_refund", 1, opts.HasRefund)
	add("refunded_cents", opts.RefundedCents, opts.HasRefund && (opts.RefundedCents > 0 || opts.RefundAmountRead))
	// 订单离开“已取消”后手动取消标记失效，之后由同步写入的取消不得沿用。
	add("cancelled_by_user", 0, opts.OrderStatus != "" && NormalizeOrderStatus(opts.OrderStatus) != "cancelled")
	add("chat_id", opts.ChatID, opts.ChatID != "")
	add("item_id", opts.ItemID, opts.ItemID != "")
	add("buyer_id", opts.BuyerID, opts.BuyerID != "")
	add("cookie_id", opts.CookieID, opts.CookieID != "")
	add("created_at", opts.CreatedAt, opts.CreatedAt != "")
	add("completed_at", opts.CompletedAt, opts.CompletedAt != "")
	add("order_status", opts.OrderStatus, opts.OrderStatus != "")
	add("spec_name", opts.SpecName, opts.SpecName != "")
	add("spec_value", opts.SpecValue, opts.SpecValue != "")
	add("quantity", opts.Quantity, opts.Quantity != "")
	add("amount", opts.Amount, opts.Amount != "")
	add("receiver_name", opts.ReceiverName, opts.ReceiverName != "")
	add("receiver_phone", opts.ReceiverPhone, opts.ReceiverPhone != "")
	add("receiver_address", opts.ReceiverAddr, opts.ReceiverAddr != "")
	add("receiver_city", opts.ReceiverCity, opts.ReceiverCity != "")
	return set, args
}

// NormalizeOrderAmount 把货币符号和千位分隔符规范为数据库及统计接口共同使用的十进制格式。
func NormalizeOrderAmount(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "¥") {
		raw = strings.TrimSpace(strings.TrimPrefix(raw, "¥"))
	} else if strings.HasPrefix(raw, "￥") {
		raw = strings.TrimSpace(strings.TrimPrefix(raw, "￥"))
	}
	if raw == "" {
		return "", true
	}
	if strings.Contains(raw, ",") {
		if !groupedOrderAmountPattern.MatchString(raw) {
			return "", false
		}
		raw = strings.ReplaceAll(raw, ",", "")
	} else if !orderAmountPattern.MatchString(raw) {
		return "", false
	}
	// 金额以整数分校验：格式非法、非有限值或超过 money.MaxOrderAmountCents（1000 万元）一律拒绝，防止异常金额进入统计。
	if _, err := money.ParseOrderAmountCents(raw); err != nil {
		return "", false
	}
	return raw, true
}

// shouldUpdateOrderStatus 判断 incoming 能否覆盖 current，防止延迟或重复的事件把订单阶段回退。
// platformSnapshot 表示 incoming 是刚从闲鱼订单列表或详情读取的平台当前状态：只有它能让“退款中”回到
// “待发货”（买家在发货前撤回退款），也只有它能把“已取消”改成“退款中”或“已完成”；WebSocket 等事件
// 来源可能迟到，不能做这两类改写。其余阶段倒退对两类来源一律拦截，避免旧快照重新触发自动发货。
func shouldUpdateOrderStatus(current, incoming string, platformSnapshot bool) bool {
	current = NormalizeOrderStatus(current)
	incoming = NormalizeOrderStatus(incoming)
	if current == incoming || current == "unknown" {
		return true
	}
	if current == "refunding" && incoming == "pending_ship" {
		return platformSnapshot
	}
	if current == "cancelled" && (incoming == "refunding" || incoming == "completed") {
		return platformSnapshot
	}
	// early 用于本次流程后续判断的early
	early := incoming == "processing" || incoming == "paid" || incoming == "pending_ship"
	// advanced 用于本次流程后续判断的advanced
	// 部分发货状态与付款门禁（paidDeliveryBlockedReason）语义一致：已有发货副作用，迟到的待发货事件不得回退并再次触发发卡。
	advanced := current == "shipped" || current == "completed" || current == "refunding" || current == "cancelled" ||
		current == "partial_success" || current == "partial_pending_finalize"
	if early && advanced {
		return false
	}
	if incoming == "shipped" && (current == "completed" || current == "cancelled") {
		return false
	}
	return true
}

// OrderUpsertOpts Upsert 的可选字段。
type OrderUpsertOpts struct {
	ItemID   string
	BuyerID  string
	CookieID string
	// CreatedAt 是平台订单创建时间；为空时不覆盖数据库已有时间。
	CreatedAt string
	// CompletedAt 是平台订单确认收货时间（RFC3339 UTC）；仅在 shouldBackfillCompletedAt 允许时写入。
	CompletedAt   string
	OrderStatus   string
	SpecName      string
	SpecValue     string
	Quantity      string
	Amount        string
	ReceiverName  string
	ReceiverPhone string
	ReceiverAddr  string
	ReceiverCity  string
	ChatID        string
	IsBargain     *bool
	SystemShipped *bool
	// PlatformSnapshot 表示 OrderStatus 是刚从闲鱼订单列表或详情读取的平台当前状态，而非可能迟到的事件推断；
	// 只有平台快照能把“退款中”恢复为“待发货”或改写已取消订单，规则见 shouldUpdateOrderStatus。
	PlatformSnapshot bool
	// HasRefund 表示平台标注交易成功后有退款；RefundedCents 是已退金额（分），0 表示平台未给出金额。
	HasRefund     bool
	RefundedCents int64
	// RefundAmountRead 表示退款信息来自订单详情，此时金额 0 是“平台未给出唯一金额”，应清除旧金额；列表同步不提供金额，必须为 false。
	RefundAmountRead bool
}

// maxOrderBatchLookupSize 限制批量订单查询的 IN 参数数量，兼容 SQLite 参数上限。
const maxOrderBatchLookupSize = 500

// FindByIDs 为 o 的兼容调用方批量读取未删除 orderIDs；ctx 控制取消，调用方负责授权，返回按订单索引的结果或错误。
func (o *Orders) FindByIDs(ctx context.Context, orderIDs []string) (map[string]*Order, error) {
	return o.findByIDs(ctx, nil, orderIDs)
}

// FindByIDsForAccount 为 o 的账号查询在 SQL 内限制 cookieID，避免预检与完整读取间的归属变化泄漏收货信息。
// ctx 控制取消；orderIDs 去重分片读取，返回未删除且仍属于指定账号的订单或错误，空账号也不会取消过滤。
func (o *Orders) FindByIDsForAccount(ctx context.Context, cookieID string, orderIDs []string) (map[string]*Order, error) {
	return o.findByIDs(ctx, &cookieID, orderIDs)
}

// findByIDs 为 o 共用批量扫描；ctx 控制取消，accountFilter 为 nil 仅供原兼容方法，非 nil 必须在 SQL 内限制归属。
// orderIDs 是待查标识；结果不包含软删除订单，任何查询或扫描错误向调用方传播。
func (o *Orders) findByIDs(ctx context.Context, accountFilter *string, orderIDs []string) (map[string]*Order, error) {
	// result 保存按订单标识索引的本地订单。
	result := make(map[string]*Order, len(orderIDs))
	// normalizedIDs 保存去重后的非空订单标识。
	normalizedIDs := make([]string, 0, len(orderIDs))
	// seen 保存已经加入查询的订单标识。
	seen := make(map[string]struct{}, len(orderIDs))
	// orderID 是当前待规范化的订单标识。
	for _, orderID := range orderIDs {
		orderID = strings.TrimSpace(orderID)
		if orderID == "" {
			continue
		}
		// exists 表示当前订单标识是否已经加入批量查询。
		if _, exists := seen[orderID]; exists {
			continue
		}
		seen[orderID] = struct{}{}
		normalizedIDs = append(normalizedIDs, orderID)
	}
	// start 是当前批量查询的起始下标。
	for start := 0; start < len(normalizedIDs); start += maxOrderBatchLookupSize {
		// end 保存当前批量查询的结束下标。
		end := start + maxOrderBatchLookupSize
		if end > len(normalizedIDs) {
			end = len(normalizedIDs)
		}
		// batchIDs 保存当前批量查询的订单标识。
		batchIDs := normalizedIDs[start:end]
		// placeholders 保存当前查询的占位符。
		placeholders := make([]string, len(batchIDs))
		// args 保存当前查询的订单标识参数。
		args := make([]any, len(batchIDs))
		// index、orderID 保存当前查询参数的下标和订单标识。
		for index, orderID := range batchIDs {
			placeholders[index] = "?"
			args[index] = orderID
		}
		// query 保存当前批量订单查询 SQL。
		query := `SELECT order_id,item_id,buyer_id,quantity,amount,order_status,cookie_id,is_bargain,
		        receiver_name,receiver_phone,receiver_address,receiver_city,created_at,has_refund,refunded_cents,cancelled_by_user
		 FROM orders WHERE order_id IN (` + strings.Join(placeholders, ",") + `) AND deleted_at IS NULL`
		if accountFilter != nil {
			query += ` AND cookie_id=?`
			args = append(args, *accountFilter)
		}
		// rows 保存当前批量订单查询结果集。
		rows, err := o.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		// rowOrder 保存当前结果集扫描出的订单。
		for rows.Next() {
			// orderIDValue、itemID、buyerID、quantity、amount、status、cookieID、receiverName、receiverPhone、receiverAddr、receiverCity、createdAt 保存可空订单文本字段。
			var orderIDValue, itemID, buyerID, quantity, amount, status, cookieID, receiverName, receiverPhone, receiverAddr, receiverCity, createdAt sql.NullString
			// refundedCents 是已退金额（分）。
			var refundedCents int64
			// hasRefund、cancelledByUser 是退款标记与手动取消标记的数据库整数值，非零为真。
			var hasRefund, cancelledByUser int
			// isBargain 保存当前订单砍价标记。
			var isBargain sql.NullInt64
			// scanErr 保存当前订单行扫描错误。
			if scanErr := rows.Scan(&orderIDValue, &itemID, &buyerID, &quantity, &amount, &status, &cookieID, &isBargain, &receiverName, &receiverPhone, &receiverAddr, &receiverCity, &createdAt, &hasRefund, &refundedCents, &cancelledByUser); scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			// rowOrder 保存当前结果集扫描出的订单。
			rowOrder := &Order{OrderID: orderIDValue.String, ItemID: itemID.String, BuyerID: buyerID.String, Quantity: quantity.String, Amount: amount.String, OrderStatus: status.String, CookieID: cookieID.String, IsBargain: int(isBargain.Int64), ReceiverName: receiverName.String, ReceiverPhone: receiverPhone.String, ReceiverAddr: receiverAddr.String, ReceiverCity: receiverCity.String, CreatedAt: createdAt.String, HasRefund: hasRefund != 0, RefundedCents: refundedCents, CancelledByUser: cancelledByUser != 0}
			result[rowOrder.OrderID] = rowOrder
		}
		// rowsErr 保存当前批量订单结果集遍历错误。
		rowsErr := rows.Err()
		_ = rows.Close()
		if rowsErr != nil {
			return nil, rowsErr
		}
	}
	return result, nil
}

// Get 按 order_id 查询。
func (o *Orders) Get(ctx context.Context, orderID string) (*Order, error) {
	// ord 用于本次流程后续判断的ord
	var ord Order
	// isBargain、version、sysShipped、hasRefund、cancelledByUser 是砍价标记、乐观锁版本、系统发货标记、退款标记与手动取消标记的数据库整数值。
	var isBargain, version, sysShipped, hasRefund, cancelledByUser int
	// itemID、buyerID、specName、specValue、qty、amount、status、cookieID、receiverName、receiverPhone、receiverAddr、receiverCity、chatID、paidAt、shippedAt、completedAt、buyerReviewedAt、lastReviewRequestAt、createdAt、updatedAt 保存商品ID、buyerID、specName、specValue、qty、amount、status、cookieID、receiverName、receiverPhone、receiverAddr、receiverCity、chatID、paidAt、shippedAt、completedAt、buyerReviewedAt、lastReview请求At、createdAt、updatedAt，供当前处理流程使用
	var itemID, buyerID, specName, specValue, qty, amount, status, cookieID, receiverName, receiverPhone, receiverAddr, receiverCity, chatID, paidAt, shippedAt, completedAt, buyerReviewedAt, lastReviewRequestAt, createdAt, updatedAt sql.NullString
	// err 用于本次流程后续判断的err
	err := o.DB.QueryRowContext(ctx,
		`SELECT order_id, item_id, buyer_id, spec_name, spec_value, quantity, amount,
		        order_status, cookie_id, is_bargain, receiver_name, receiver_phone, receiver_address,
		        receiver_city, version, chat_id, system_shipped,
		        COALESCE(paid_at,''),COALESCE(shipped_at,''),COALESCE(completed_at,''),
		        COALESCE(buyer_reviewed_at,''),COALESCE(last_review_request_at,''),review_request_count,
		        created_at, updated_at, has_refund, refunded_cents, cancelled_by_user
		 FROM orders WHERE order_id=? AND deleted_at IS NULL`, orderID).Scan(
		&ord.OrderID, &itemID, &buyerID, &specName, &specValue, &qty, &amount,
		&status, &cookieID, &isBargain, &receiverName, &receiverPhone, &receiverAddr,
		&receiverCity, &version, &chatID, &sysShipped, &paidAt, &shippedAt, &completedAt,
		&buyerReviewedAt, &lastReviewRequestAt, &ord.ReviewRequestCount, &createdAt, &updatedAt,
		&hasRefund, &ord.RefundedCents, &cancelledByUser)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	ord.ItemID = itemID.String
	ord.BuyerID = buyerID.String
	ord.SpecName = specName.String
	ord.SpecValue = specValue.String
	ord.Quantity = qty.String
	ord.Amount = amount.String
	ord.OrderStatus = status.String
	ord.CookieID = cookieID.String
	ord.IsBargain = isBargain
	ord.ReceiverName = receiverName.String
	ord.ReceiverPhone = receiverPhone.String
	ord.ReceiverAddr = receiverAddr.String
	ord.ReceiverCity = receiverCity.String
	ord.Version = version
	ord.ChatID = chatID.String
	ord.SystemShipped = sysShipped != 0
	ord.PaidAt = paidAt.String
	ord.ShippedAt = shippedAt.String
	ord.CompletedAt = completedAt.String
	ord.BuyerReviewedAt = buyerReviewedAt.String
	ord.LastReviewRequestAt = lastReviewRequestAt.String
	ord.CreatedAt = createdAt.String
	ord.UpdatedAt = updatedAt.String
	ord.HasRefund = hasRefund != 0
	ord.CancelledByUser = cancelledByUser != 0
	return &ord, nil
}

// boolToInt 封装boolToInt业务协调。
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// joinSet 封装joinSet业务协调。
func joinSet(parts []string) string {
	// out 用于本次流程后续判断的out
	out := ""
	// i、p 表示当前遍历过程中的i、p
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}

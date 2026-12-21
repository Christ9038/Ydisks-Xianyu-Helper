package db

import (
	"context"
	"testing"
	"time"
)

// TestNotificationOutboxLeaseFencesStaleWorker 封装Test通知OutboxLeaseFencesStale工作器业务协调。
func TestNotificationOutboxLeaseFencesStaleWorker(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	if // ok、err 用于本次流程后续判断的ok、err
	ok, err := store.Users.Create(ctx, "notify-owner", "notify-owner@example.com", "pw"); err != nil || !ok {
		t.Fatalf("create owner: ok=%v err=%v", ok, err)
	}
	// owner 用于本次流程后续判断的所有者
	owner, _ := store.Users.GetByUsername(ctx, "notify-owner")
	// result、err 用于本次流程后续判断的result、err
	result, err := store.DB.ExecContext(ctx, `INSERT INTO notification_channels (name,type,config,enabled,user_id) VALUES (?,?,?,1,?)`, "test", "webhook", `{}`, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	// channelID 用于本次流程后续判断的渠道ID
	channelID, _ := result.LastInsertId()
	if // err 用于本次流程后续判断的err
	err := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{{ChannelID: channelID, EventType: "test", Body: "body"}}); err != nil {
		t.Fatal(err)
	}
	// status、workerToken、lastError 用于本次流程后续判断的status、workerToken、last错误
	var status, workerToken, lastError string
	// attempts 用于本次流程后续判断的尝试次数
	var attempts int
	// nextAttemptAt、leaseExpiresAt 用于本次流程后续判断的next尝试次数At、leaseExpiresAt
	var nextAttemptAt, leaseExpiresAt int64
	if // err 用于本次流程后续判断的err
	err := store.DB.QueryRowContext(ctx, `SELECT status,attempt_count,next_attempt_at,lease_expires_at,worker_token,last_error
		FROM notification_outbox WHERE channel_id=?`, channelID).
		Scan(&status, &attempts, &nextAttemptAt, &leaseExpiresAt, &workerToken, &lastError); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || attempts != 0 || nextAttemptAt != 0 || leaseExpiresAt != 0 || workerToken != "" || lastError != "" {
		t.Fatalf("unexpected initial outbox state: status=%q attempts=%d next=%d lease=%d worker=%q error=%q",
			status, attempts, nextAttemptAt, leaseExpiresAt, workerToken, lastError)
	}
	// now 用于本次流程后续判断的now
	now := time.Unix(100, 0)
	// first、err 用于本次流程后续判断的first、err
	first, err := store.Notifications.ClaimOutbox(ctx, "worker-1", now, 10)
	if err != nil || len(first) != 1 || first[0].AttemptCount != 1 {
		t.Fatalf("first claim: messages=%+v err=%v", first, err)
	}
	// second、err 用于本次流程后续判断的second、err
	second, err := store.Notifications.ClaimOutbox(ctx, "worker-2", now.Add(time.Minute), 10)
	if err != nil || len(second) != 1 || second[0].AttemptCount != 2 {
		t.Fatalf("reclaim: messages=%+v err=%v", second, err)
	}
	if // completed、err 用于本次流程后续判断的completed、err
	completed, err := store.Notifications.CompleteOutbox(ctx, first[0].ID, "worker-1"); err != nil || completed {
		t.Fatalf("stale completion: completed=%v err=%v", completed, err)
	}
	// staleUncertain、err 保存旧 worker 尝试隔离当前消息的结果和数据库错误。
	staleUncertain, err := store.Notifications.MarkOutboxUncertain(ctx, first[0].ID, "worker-1", "旧 worker 确认失败")
	if err != nil || staleUncertain {
		t.Fatalf("stale uncertain: uncertain=%v err=%v", staleUncertain, err)
	}
	if // retried、err 用于本次流程后续判断的retried、err
	retried, err := store.Notifications.RetryOutbox(ctx, second[0].ID, "worker-2", "temporary", now.Add(2*time.Minute).Unix(), false); err != nil || !retried {
		t.Fatalf("retry: retried=%v err=%v", retried, err)
	}
	if // early、err 用于本次流程后续判断的early、err
	early, err := store.Notifications.ClaimOutbox(ctx, "worker-3", now.Add(90*time.Second), 10); err != nil || len(early) != 0 {
		t.Fatalf("early retry claim: messages=%+v err=%v", early, err)
	}
	// due、err 用于本次流程后续判断的due、err
	due, err := store.Notifications.ClaimOutbox(ctx, "worker-3", now.Add(3*time.Minute), 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due retry claim: messages=%+v err=%v", due, err)
	}
	// uncertain、err 保存不确定状态隔离结果和数据库错误。
	uncertain, err := store.Notifications.MarkOutboxUncertain(ctx, due[0].ID, "worker-3", "本地确认失败")
	if err != nil || !uncertain {
		t.Fatalf("mark uncertain: uncertain=%v err=%v", uncertain, err)
	}
	// status、workerToken、lastError、uncertainAt 保存隔离后的状态、租约和诊断信息。
	var uncertainStatus, uncertainWorkerToken, uncertainLastError string
	// uncertainAt 保存消息进入不确定隔离态的 Unix 时间戳。
	var uncertainAt int64
	// queryErr 保存读取不确定状态时的数据库错误。
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT status,worker_token,last_error,uncertain_at
		FROM notification_outbox WHERE id=?`, due[0].ID).
		Scan(&uncertainStatus, &uncertainWorkerToken, &uncertainLastError, &uncertainAt); queryErr != nil {
		t.Fatal(queryErr)
	}
	if uncertainStatus != "uncertain" || uncertainWorkerToken != "" || uncertainLastError != "本地确认失败" || uncertainAt == 0 {
		t.Fatalf("unexpected uncertain state: status=%q worker=%q error=%q at=%d", uncertainStatus, uncertainWorkerToken, uncertainLastError, uncertainAt)
	}
	// afterUncertain、err 保存隔离消息再次领取的结果，确保不会自动重发。
	afterUncertain, err := store.Notifications.ClaimOutbox(ctx, "worker-4", now.Add(4*time.Minute), 10)
	if err != nil || len(afterUncertain) != 0 {
		t.Fatalf("uncertain message was claimable: messages=%+v err=%v", afterUncertain, err)
	}
}

// TestNotificationOutboxIdempotencyKeepsUncertainMessage 验证同一业务投递键不会重复入队，
// 且外部发送成功后本地确认失败形成 uncertain 时，恢复扫描也不能把它重新变为可发送状态。
func TestNotificationOutboxIdempotencyKeepsUncertainMessage(t *testing.T) {
	// store、cleanup 保存带完整迁移的 SQLite 存储与关闭责任。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 限制本测试所有数据库操作的生命周期。
	ctx := context.Background()
	// created、createErr 保存测试用户创建结果和数据库错误。
	created, createErr := store.Users.Create(ctx, "notify-idempotency", "notify-idempotency@example.com", "pw")
	if createErr != nil || !created {
		t.Fatalf("create owner: created=%v err=%v", created, createErr)
	}
	// owner、ownerErr 保存通知渠道所属用户和读取错误。
	owner, ownerErr := store.Users.GetByUsername(ctx, "notify-idempotency")
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	// channelResult、channelErr 保存测试通知渠道插入结果和数据库错误。
	channelResult, channelErr := store.DB.ExecContext(ctx, `INSERT INTO notification_channels (name,type,config,enabled,user_id) VALUES (?,?,?,1,?)`, "idempotency", "webhook", `{}`, owner.ID)
	if channelErr != nil {
		t.Fatal(channelErr)
	}
	// channelID、channelIDErr 保存测试渠道主键和读取错误。
	channelID, channelIDErr := channelResult.LastInsertId()
	if channelIDErr != nil {
		t.Fatal(channelIDErr)
	}
	// input 表示同一自动化运行成功终态对该渠道的稳定投递事实。
	input := NotificationOutboxInput{ChannelID: channelID, EventType: "delivery_result", Body: "自动化结果", IdempotencyKey: "automation-run:42:success"}
	// enqueueErr 保存首次持久化业务投递键时的数据库错误。
	if enqueueErr := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{input}); enqueueErr != nil {
		t.Fatal(enqueueErr)
	}
	// enqueueErr 保存同一业务投递键重复入队时的数据库错误；冲突应被仓储忽略而非作为错误返回。
	if enqueueErr := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{input}); enqueueErr != nil {
		t.Fatal(enqueueErr)
	}
	// queued 保存第一次重复入队后的记录数；同一渠道只能保留一条该业务键。
	var queued int
	// queryErr 保存读取去重后记录数时的数据库错误。
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM notification_outbox WHERE channel_id=? AND idempotency_key=?`, channelID, input.IdempotencyKey).Scan(&queued); queryErr != nil {
		t.Fatal(queryErr)
	}
	if queued != 1 {
		t.Fatalf("duplicate queue count=%d want 1", queued)
	}
	// claimed、claimErr 保存本次投递领取的记录和数据库错误。
	claimed, claimErr := store.Notifications.ClaimOutbox(ctx, "idempotency-worker", time.Now(), 1)
	if claimErr != nil || len(claimed) != 1 {
		t.Fatalf("claim: messages=%+v err=%v", claimed, claimErr)
	}
	// isolated、isolateErr 保存外部投递成功但本地确认失败后的隔离结果和数据库错误。
	isolated, isolateErr := store.Notifications.MarkOutboxUncertain(ctx, claimed[0].ID, "idempotency-worker", "local completion failed")
	if isolateErr != nil || !isolated {
		t.Fatalf("mark uncertain: isolated=%v err=%v", isolated, isolateErr)
	}
	// enqueueErr 保存 uncertain 运行被恢复流程再次报告时的数据库错误；同一键必须继续被忽略。
	if enqueueErr := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{input}); enqueueErr != nil {
		t.Fatal(enqueueErr)
	}
	// status 保存恢复后仍应保留的 uncertain 状态，禁止重新变为 pending。
	var status string
	// queryErr 保存读取 uncertain 状态时的数据库错误。
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT status FROM notification_outbox WHERE channel_id=? AND idempotency_key=?`, channelID, input.IdempotencyKey).Scan(&status); queryErr != nil {
		t.Fatal(queryErr)
	}
	if status != "uncertain" {
		t.Fatalf("status=%q want uncertain", status)
	}
	// recoveredClaim、recoveredErr 保存重复恢复后可领取消息和数据库错误；uncertain 消息必须不可领取。
	recoveredClaim, recoveredErr := store.Notifications.ClaimOutbox(ctx, "recovery-worker", time.Now().Add(time.Hour), 10)
	if recoveredErr != nil || len(recoveredClaim) != 0 {
		t.Fatalf("uncertain message became claimable: messages=%+v err=%v", recoveredClaim, recoveredErr)
	}
}

// TestNotificationOutboxPermanentRetry 将达到重试上限的发送失败消息标记为 dead 隔离。
func TestNotificationOutboxPermanentRetry(t *testing.T) {
	// store、cleanup 保存测试数据库及其关闭责任。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存本测试使用的根上下文。
	ctx := context.Background()
	// ok、err 保存测试用户创建结果和数据库错误。
	ok, err := store.Users.Create(ctx, "notify-dead", "notify-dead@example.com", "pw")
	if err != nil || !ok {
		t.Fatalf("create owner: ok=%v err=%v", ok, err)
	}
	// owner、ownerErr 保存通知渠道所属用户和查询错误。
	owner, ownerErr := store.Users.GetByUsername(ctx, "notify-dead")
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	// result、err 保存通知渠道插入结果和数据库错误。
	result, err := store.DB.ExecContext(ctx, `INSERT INTO notification_channels (name,type,config,enabled,user_id) VALUES (?,?,?,?,?)`, "dead", "webhook", `{}`, 1, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	// channelID、err 保存渠道标识和读取标识时的错误。
	channelID, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	// enqueueErr 保存写入待发送消息时的数据库错误。
	if enqueueErr := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{{ChannelID: channelID, EventType: "test", Body: "body"}}); enqueueErr != nil {
		t.Fatal(enqueueErr)
	}
	// claimed、err 保存领取到的消息和数据库错误。
	claimed, err := store.Notifications.ClaimOutbox(ctx, "worker-dead", time.Unix(100, 0), 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: messages=%+v err=%v", claimed, err)
	}
	// updated、err 保存永久失败状态更新结果和数据库错误。
	updated, err := store.Notifications.RetryOutbox(ctx, claimed[0].ID, "worker-dead", "远端发送失败", time.Unix(200, 0).Unix(), true)
	if err != nil || !updated {
		t.Fatalf("retry dead: updated=%v err=%v", updated, err)
	}
	// status 保存永久失败消息的最终隔离状态。
	var status string
	// queryErr 保存读取永久失败状态时的数据库错误。
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT status FROM notification_outbox WHERE id=?`, claimed[0].ID).Scan(&status); queryErr != nil {
		t.Fatal(queryErr)
	}
	if status != "dead" {
		t.Fatalf("status=%q want dead", status)
	}
}

// TestNotificationUncertainOutboxScope 验证不确定通知按用户隔离、管理员可汇总且不返回正文。
func TestNotificationUncertainOutboxScope(t *testing.T) {
	// store、cleanup 保存测试数据库及其关闭责任。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存本测试使用的根上下文。
	ctx := context.Background()
	// createUser 创建隔离测试用户并返回其数据库标识。
	createUser := func(username string) int64 {
		// ok、err 保存用户创建结果和数据库错误。
		ok, err := store.Users.Create(ctx, username, username+"@example.com", "pw")
		if err != nil || !ok {
			t.Fatalf("create user %s: ok=%v err=%v", username, ok, err)
		}
		// user、err 保存新用户实体及查询错误。
		user, err := store.Users.GetByUsername(ctx, username)
		if err != nil {
			t.Fatalf("get user %s: %v", username, err)
		}
		return user.ID
	}
	// userOneID、userTwoID 保存两个相互隔离的渠道所属用户。
	userOneID, userTwoID := createUser("uncertain-one"), createUser("uncertain-two")
	// createChannel 创建属于指定用户的通知渠道并返回渠道标识。
	createChannel := func(userID int64) int64 {
		// result、err 保存通知渠道插入结果和数据库错误。
		result, err := store.DB.ExecContext(ctx, `INSERT INTO notification_channels (name,type,config,enabled,user_id) VALUES (?,?,?,?,?)`, "ops", "webhook", `{}`, 1, userID)
		if err != nil {
			t.Fatalf("create channel: %v", err)
		}
		// channelID、err 保存新渠道标识和读取标识错误。
		channelID, err := result.LastInsertId()
		if err != nil {
			t.Fatalf("channel id: %v", err)
		}
		return channelID
	}
	// channelOneID、channelTwoID 保存两个用户各自拥有的渠道。
	channelOneID, channelTwoID := createChannel(userOneID), createChannel(userTwoID)
	// enqueueAndMarkUncertain 写入一条带敏感正文的 outbox 并推进到 uncertain 状态。
	enqueueAndMarkUncertain := func(channelID int64, eventType string) {
		// err 保存通知 outbox 写入错误。
		if err := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{{ChannelID: channelID, EventType: eventType, Body: "不应出现在运维响应中的正文"}}); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		// claimed、err 保存 worker 抢占结果和数据库错误。
		claimed, err := store.Notifications.ClaimOutbox(ctx, "worker-"+eventType, time.Unix(100, 0), 10)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim: messages=%+v err=%v", claimed, err)
		}
		// marked、err 保存不确定状态转移结果和数据库错误。
		marked, err := store.Notifications.MarkOutboxUncertain(ctx, claimed[0].ID, "worker-"+eventType, "含凭证的远端错误不应暴露")
		if err != nil || !marked {
			t.Fatalf("mark uncertain: marked=%v err=%v", marked, err)
		}
	}
	enqueueAndMarkUncertain(channelOneID, "user-one-event")
	enqueueAndMarkUncertain(channelTwoID, "user-two-event")

	// userOneItems、err 保存用户一可见摘要和查询错误。
	userOneItems, err := store.Notifications.ListUncertainOutboxForUser(ctx, userOneID, 10)
	if err != nil || len(userOneItems) != 1 || userOneItems[0].OwnerUserID != userOneID || userOneItems[0].EventType != "user-one-event" || !userOneItems[0].HasError {
		t.Fatalf("user scope: items=%+v err=%v", userOneItems, err)
	}
	// userOneTotal、err 保存用户一的不确定通知数量和统计错误。
	userOneTotal, err := store.Notifications.CountUncertainOutboxForUser(ctx, userOneID)
	if err != nil || userOneTotal != 1 {
		t.Fatalf("user count=%d err=%v", userOneTotal, err)
	}
	// defaultLimitItems、err 保存使用非法分页值时回退默认上限的结果和查询错误。
	defaultLimitItems, err := store.Notifications.ListUncertainOutboxForUser(ctx, userOneID, 0)
	if err != nil || len(defaultLimitItems) != 1 {
		t.Fatalf("default limit items=%+v err=%v", defaultLimitItems, err)
	}
	// adminItems、err 保存管理员可见的全局摘要和查询错误。
	adminItems, err := store.Notifications.ListUncertainOutboxForAdmin(ctx, 101)
	if err != nil || len(adminItems) != 2 {
		t.Fatalf("admin scope: items=%+v err=%v", adminItems, err)
	}
	// adminTotal、err 保存管理员全局统计数量和统计错误。
	adminTotal, err := store.Notifications.CountUncertainOutboxForAdmin(ctx)
	if err != nil || adminTotal != 2 {
		t.Fatalf("admin count=%d err=%v", adminTotal, err)
	}
	// item 表示当前遍历到的管理员可见通知摘要。
	for _, item := range adminItems {
		if item.OwnerUserID == 0 || item.EventType == "" || item.AttemptCount == 0 || item.UncertainAt == 0 {
			t.Fatalf("incomplete non-sensitive summary: %+v", item)
		}
	}
}

// TestNotificationOutboxClaimsByIDPerChannel 验证按 id 领取（到期重试不会被新消息排到后面），且可按渠道限定领取。
func TestNotificationOutboxClaimsByIDPerChannel(t *testing.T) {
	// store、cleanup 保存测试数据库及其关闭责任。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试使用的根上下文。
	ctx := context.Background()
	// ok、err 保存测试用户创建结果和数据库错误。
	ok, err := store.Users.Create(ctx, "notify-order", "notify-order@example.com", "pw")
	if err != nil || !ok {
		t.Fatalf("create owner: ok=%v err=%v", ok, err)
	}
	// owner、err 保存渠道所属用户和查询错误。
	owner, err := store.Users.GetByUsername(ctx, "notify-order")
	if err != nil {
		t.Fatal(err)
	}
	// addChannel 创建一个测试渠道并返回主键。
	addChannel := func(name string) int64 {
		// result、insertErr 保存渠道插入结果和数据库错误。
		result, insertErr := store.DB.ExecContext(ctx, `INSERT INTO notification_channels (name,type,config,enabled,user_id) VALUES (?,?,?,1,?)`, name, "webhook", `{}`, owner.ID)
		if insertErr != nil {
			t.Fatal(insertErr)
		}
		// id、idErr 保存渠道主键和读取错误。
		id, idErr := result.LastInsertId()
		if idErr != nil {
			t.Fatal(idErr)
		}
		return id
	}
	// first、second 是两个相互独立的渠道。
	first, second := addChannel("first"), addChannel("second")
	// enqueue 向指定渠道写入一条待发送消息。
	enqueue := func(channelID int64, body string) {
		// enqueueErr 保存入队错误。
		if enqueueErr := store.Notifications.EnqueueOutbox(ctx, []NotificationOutboxInput{{ChannelID: channelID, EventType: "test", Body: body}}); enqueueErr != nil {
			t.Fatal(enqueueErr)
		}
	}
	// now 是固定的测试时刻。
	now := time.Unix(1000, 0)
	enqueue(first, "old")
	// old、err 保存首次领取的旧消息。
	old, err := store.Notifications.ClaimOutbox(ctx, "w1", now, 1)
	if err != nil || len(old) != 1 {
		t.Fatalf("claim old: %+v %v", old, err)
	}
	// err 保存重试写入错误。
	if _, err := store.Notifications.RetryOutbox(ctx, old[0].ID, "w1", "boom", now.Unix(), false); err != nil {
		t.Fatal(err)
	}
	enqueue(first, "new")
	enqueue(second, "other")
	// due、err 保存到期渠道列表。
	due, err := store.Notifications.DueOutboxChannels(ctx, now)
	if err != nil || len(due) != 2 {
		t.Fatalf("due channels: %v %v", due, err)
	}
	// body 是按领取顺序期望得到的正文；第一个渠道按 id 先旧后新，且不会带出其他渠道。
	for _, body := range []string{"old", "new"} {
		// claimed、claimErr 保存限定渠道的单条领取结果。
		claimed, claimErr := store.Notifications.ClaimOutbox(ctx, "w2", now, 1, first)
		if claimErr != nil || len(claimed) != 1 || claimed[0].Body != body {
			t.Fatalf("want %q got %+v %v", body, claimed, claimErr)
		}
	}
	// due、err 在第一个渠道全部领取后只应剩第二个渠道。
	due, err = store.Notifications.DueOutboxChannels(ctx, now)
	if err != nil || len(due) != 1 || due[0] != second {
		t.Fatalf("remaining channels: %v %v", due, err)
	}
}

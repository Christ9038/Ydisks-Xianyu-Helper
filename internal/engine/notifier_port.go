// notifier_port.go 引擎可选的人工介入通知端口。
// 引擎包不直接依赖 notify 实现，由组合根在构造期注入满足该接口的通知器；
// nil 注入时引擎安全跳过通知，不影响回复主链路。

package engine

import "context"

// ManualInterventionNotifier 是引擎需要发送告警或人工介入提醒时使用的通知端口；
// *notify.Notifier 结构性实现该接口，注入方负责渠道筛选、幂等去重和异步投递。
type ManualInterventionNotifier interface {
	// NotifyManualIntervention 按稳定业务幂等键发送一条通知。
	// triggerType 标识事件类别，idempotencyKey 必须由稳定业务事实构成。
	NotifyManualIntervention(ctx context.Context, triggerType, accountID, orderID, itemID, buyerID, action, reason, chatID, idempotencyKey string)
}

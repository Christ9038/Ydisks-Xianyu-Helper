import { describe, expect, test } from 'vitest';
import type { ConversationOrder, RefundCheckResult } from './models';
import {
  PENDING_SYNC, UNKNOWN_QUANTITY, formatYuan, isRefundRequestMessage, itemPageURL, maskPhone, orderStatusLabel, orderTimeLabel, peerRoleLabel, quantityLabel,
  refundCheckReason, refundDecision, refundDecisionView, refundMessageStatusLabel, messageSeconds, refundNoticeOrders, resolveSelectedOrderID, sellerRefundURL, specLabel,
} from './orderSummary';

/** makeOrder 构造带默认空字段的会话订单，覆盖字段用于具体用例。 */
const makeOrder = (patch: Partial<ConversationOrder>): ConversationOrder => ({
  order_id: 'o1', match: 'buyer', order_status: 'shipped', amount: '', quantity: '', spec_name: '', spec_value: '', item_id: '', item_title: '', item_image: '',
  item_price: '', chat_id: '', created_at: '', paid_at: '', shipped_at: '', receiver_name: '', receiver_phone: '', receiver_address: '', receiver_city: '',
  api_delivered: false, refund_api_configured: false, api_card_groups: 0, refund_configured_groups: 0, refund_checks: [], ...patch,
});

/** makeCheck 构造指定状态的退款回调结论。 */
const makeCheck = (status: RefundCheckResult['status'], patch: Partial<RefundCheckResult> = {}): RefundCheckResult => ({
  card_id: 1, event_key: '', status, message: '', message_status: '', http_status: 0, error_reason: '', attempts: 1, updated_at: 0, ...patch,
});

describe('会话订单摘要格式化', /* 验证缺失字段提示与格式化。 */ () => {
  test('缺失字段显示待同步或未知，份数不默认 1', () => {
    expect(formatYuan('')).toBe(PENDING_SYNC);
    expect(formatYuan(' ￥4.40 ')).toBe('¥4.40');
    expect(quantityLabel('')).toBe(UNKNOWN_QUANTITY);
    expect(quantityLabel('0')).toBe(UNKNOWN_QUANTITY);
    expect(quantityLabel('abc')).toBe(UNKNOWN_QUANTITY);
    expect(quantityLabel('5')).toBe('5 份');
    expect(orderStatusLabel('unknown')).toBe(PENDING_SYNC);
    expect(orderStatusLabel('')).toBe(PENDING_SYNC);
    expect(orderStatusLabel('shipped')).toBe('已发货');
    expect(orderStatusLabel('custom')).toBe('custom');
    expect(specLabel({ spec_name: '', spec_value: '' })).toBe(PENDING_SYNC);
    expect(specLabel({ spec_name: '版本', spec_value: '月卡' })).toBe('版本：月卡');
    expect(specLabel({ spec_name: '', spec_value: '月卡' })).toBe('月卡');
    expect(specLabel({ spec_name: '版本', spec_value: '' })).toBe('版本');
    expect(orderTimeLabel('')).toBe(PENDING_SYNC);
    // createdAt 是运行环境本地时区 2026-12-21 03:26 对应的 UTC 时间文本，使断言不依赖机器时区。
    const createdAt = new Date(2026, 11, 21, 3, 26).toISOString();
    expect(orderTimeLabel(createdAt)).toBe('2026-12-21 03:26:00');
  } /* 断言缺数据时的明确提示。 */);

  test('手机号收起时遮挡中间位', () => {
    expect(maskPhone('')).toBe(PENDING_SYNC);
    expect(maskPhone('1234')).toBe('****');
    expect(maskPhone('13800001234')).toBe('138****1234');
  } /* 断言手机号遮挡规则。 */);

  test('识别退款申请文案并生成跳转地址', () => {
    expect(isRefundRequestMessage('[我发起了退款申请]')).toBe(true);
    expect(isRefundRequestMessage('[买家申请退款]')).toBe(true);
    expect(isRefundRequestMessage('[你已发货]')).toBe(false);
    expect(sellerRefundURL(' 4410 ')).toBe('https://seller.goofish.com/?site=COMMONPRO&spm=a21107h.42826273.0.0#/seller-trade/order-manage/order-detail?orderId=4410');
    expect(itemPageURL('')).toBe('');
    expect(itemPageURL('9')).toBe('https://www.goofish.com/item?id=9');
  } /* 断言退款识别和外链。 */);
});

describe('退款判断汇总', /* 验证退款结论汇总与文案。 */ () => {
  test('按 API 发货、配置与回调结论给出结论，失败不视为可退', () => {
    // api 是两组 API 卡密都配置了退款 API 的订单字段。
    const api = { api_delivered: true, refund_api_configured: true, api_card_groups: 2, refund_configured_groups: 2 };
    expect(refundDecision(makeOrder({}))).toBe('not_api');
    expect(refundDecision(makeOrder({ api_delivered: true, api_card_groups: 1 }))).toBe('unconfigured');
    expect(refundDecision(makeOrder(api))).toBe('waiting');
    expect(refundDecision(makeOrder({ ...api, refund_checks: [makeCheck('refundable'), makeCheck('failed')] }))).toBe('unknown');
    expect(refundDecision(makeOrder({ ...api, refund_checks: [makeCheck('refundable'), makeCheck('pending')] }))).toBe('pending');
    expect(refundDecision(makeOrder({ ...api, refund_checks: [makeCheck('failed'), makeCheck('not_refundable')] }))).toBe('not_refundable');
    expect(refundDecision(makeOrder({ ...api, refund_checks: [makeCheck('refundable')] }))).toBe('waiting');
    expect(refundDecision(makeOrder({ ...api, refund_checks: [makeCheck('refundable'), makeCheck('refundable', { card_id: 2 })] }))).toBe('refundable');
  } /* 断言结论汇总优先级。 */);

  test('部分卡密组未配置退款 API 时不给出可以退款', () => {
    // partial 是两组 API 卡密只有一组配置了退款 API 的订单字段。
    const partial = { api_delivered: true, refund_api_configured: true, api_card_groups: 2, refund_configured_groups: 1 };
    expect(refundDecision(makeOrder({ ...partial, refund_checks: [makeCheck('refundable')] }))).toBe('partial');
    expect(refundDecision(makeOrder({ ...partial, refund_checks: [makeCheck('not_refundable')] }))).toBe('not_refundable');
    expect(refundDecisionView('partial').tone).toBe('attention');
  } /* 断言部分配置的保守结论。 */);

  test('每种结论都有文案，失败原因带状态码', () => {
    for (const /* decision 是当前检查的结论。 */ decision of ['not_api', 'unconfigured', 'partial', 'waiting', 'pending', 'unknown', 'not_refundable', 'refundable'] as const) {
      expect(refundDecisionView(decision).title).not.toBe('');
    }
    expect(refundDecisionView('refundable').tone).toBe('positive');
    expect(refundDecisionView('unknown').tone).toBe('attention');
    expect(refundCheckReason(makeCheck('failed', { error_reason: 'http_status', http_status: 502 }))).toBe('接口返回错误状态（HTTP 502）');
    expect(refundCheckReason(makeCheck('failed', { error_reason: 'timeout' }))).toBe('请求超时');
    expect(refundCheckReason(makeCheck('refundable'))).toBe('');
    expect(refundMessageStatusLabel('sent')).toBe('已回复买家');
    expect(refundMessageStatusLabel('failed')).toBe('回复买家失败');
    expect(refundMessageStatusLabel('')).toBe('');
  } /* 断言展示文案。 */);
});

describe('多笔订单选择', /* 验证订单选择与退款提示的订单范围。 */ () => {
  test('保留仍存在的选择，否则取第一笔', () => {
    // orders 是排序后的两笔订单。
    const orders = [makeOrder({ order_id: 'a' }), makeOrder({ order_id: 'b' })];
    expect(resolveSelectedOrderID(orders, 'b')).toBe('b');
    expect(resolveSelectedOrderID(orders, 'gone')).toBe('a');
    expect(resolveSelectedOrderID([], 'b')).toBe('');
  } /* 断言选择保持与回退。 */);

  test('退款提示优先按消息 ID 对应订单，否则按毫秒消息时间匹配，旧消息不借用新结论', () => {
    // sentAt 是退款申请消息的 Unix 秒；聊天消息实际以毫秒下发。
    const sentAt = 1_800_000_000;
    // sentAtMs 是同一时间的毫秒值。
    const sentAtMs = sentAt * 1000;
    // orders 是一笔无结论、一笔在消息后回调的订单，一笔消息之后才下单的订单，以及一笔回调明确指向另一条消息的订单。
    const orders = [
      makeOrder({ order_id: 'a', created_at: '2026-01-01T00:00:00Z' }),
      makeOrder({ order_id: 'b', api_delivered: true, refund_checks: [makeCheck('refundable', { updated_at: sentAt + 5 })] }),
      makeOrder({ order_id: 'later', created_at: new Date((sentAt + 3600) * 1000).toISOString(), refund_checks: [makeCheck('refundable', { updated_at: sentAt + 5 })] }),
      makeOrder({ order_id: 'keyed', refund_checks: [makeCheck('not_refundable', { event_key: 'pnm-2', updated_at: sentAt + 5 })] }),
    ];
    // ids 提取结果订单号。
    const ids = (result: ConversationOrder[]) => result.map(/* order 是结果订单。 */ order => order.order_id);
    expect(ids(refundNoticeOrders(orders, 'a', 'pnm-2', sentAtMs, false))).toEqual(['keyed']);
    expect(ids(refundNoticeOrders(orders, 'a', 'pnm-1', sentAtMs, false))).toEqual(['b']);
    expect(ids(refundNoticeOrders(orders, 'a', 'pnm-1', sentAt, false))).toEqual(['b']);
    expect(ids(refundNoticeOrders(orders, 'a', 'pnm-0', sentAtMs - 86_400_000, false))).toEqual([]);
    expect(ids(refundNoticeOrders(orders, 'a', 'pnm-0', sentAtMs - 86_400_000, true))).toEqual(['b', 'keyed']);
    expect(ids(refundNoticeOrders([makeOrder({ order_id: 'a' })], 'a', '', sentAtMs, true))).toEqual(['a']);
    expect(refundNoticeOrders([makeOrder({ order_id: 'a' })], 'x', '', sentAtMs, true)).toEqual([]);
    // only 是会话中唯一且没有回调结论的订单，旧退款消息也能对应。
    const only = [makeOrder({ order_id: 'only' })];
    expect(ids(refundNoticeOrders(only, '', 'pnm-0', sentAtMs, false))).toEqual(['only']);
    expect(refundNoticeOrders([orders[1]], '', 'pnm-0', sentAtMs - 86_400_000, false)).toEqual([]);
    expect(messageSeconds(sentAtMs)).toBe(sentAt);
    expect(messageSeconds(sentAt)).toBe(sentAt);
  } /* 断言退款提示的订单选择。 */);
});

test('只有对方是卖家时才标注身份', /* 对方是买家或身份未知时不标注。 */ () => {
  expect(peerRoleLabel('buyer')).toBe('卖家');
  expect(peerRoleLabel('seller')).toBe('');
  expect(peerRoleLabel('unknown')).toBe('');
  expect(peerRoleLabel(undefined)).toBe('');
});

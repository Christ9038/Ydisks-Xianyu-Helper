import { formatLocalDateTime } from '../../../dateTime';
import type { ChatSession, ConversationOrder, RefundCheckResult } from './models';

// PENDING_SYNC 是本地尚未同步字段的统一提示文案。
export const PENDING_SYNC = '待同步';
// UNKNOWN_QUANTITY 是缺少购买份数时的提示文案；份数绝不默认为 1。
export const UNKNOWN_QUANTITY = '未知';

// orderStatusLabels 把归一化订单状态映射为中文标签。
const orderStatusLabels: Record<string, string> = {
  processing: '处理中', pending_ship: '待发货', shipped: '已发货', completed: '已完成', cancelled: '已关闭', refunding: '退款中',
};

/** 返回订单状态中文标签；unknown 或空值显示待同步，未登记的状态原样显示。 */
export const orderStatusLabel = (status: string): string => {
  // normalized 是去除空白后的状态值。
  const normalized = status.trim();
  if (!normalized || normalized === 'unknown') return PENDING_SYNC;
  return orderStatusLabels[normalized] || normalized;
};

/** 把金额文本格式化为带人民币符号的展示值；空值显示待同步。 */
export const formatYuan = (value: string): string => {
  // amount 是去除空白和已有人民币符号后的金额文本。
  const amount = value.trim().replace(/^[¥￥]/, '').trim();
  return amount ? `¥${amount}` : PENDING_SYNC;
};

/** 返回购买份数标签；缺失或非正数时显示未知，不默认填 1。 */
export const quantityLabel = (value: string): string => {
  // quantity 是去除空白后的份数文本。
  const quantity = value.trim();
  if (!quantity || !/^\d+$/.test(quantity) || Number(quantity) <= 0) return UNKNOWN_QUANTITY;
  return `${quantity} 份`;
};

/** 返回规格标签；名称和值都缺失时显示待同步。 */
export const specLabel = (order: Pick<ConversationOrder, 'spec_name' | 'spec_value'>): string => {
  // name、value 是去除空白后的规格名称与值。
  const name = order.spec_name.trim();
  // value 是规格值。
  const value = order.spec_value.trim();
  if (!value) return name || PENDING_SYNC;
  return name ? `${name}：${value}` : value;
};

/** 格式化订单时间；空值显示待同步。 */
export const orderTimeLabel = (value: string): string => (value.trim() ? formatLocalDateTime(value) : PENDING_SYNC);

/** 在收起状态下遮挡手机号中间位，空值显示待同步。 */
export const maskPhone = (phone: string): string => {
  // digits 是去除空白后的手机号。
  const digits = phone.trim();
  if (!digits) return PENDING_SYNC;
  if (digits.length <= 4) return '****';
  return `${digits.slice(0, 3)}****${digits.slice(-4)}`;
};

/** 返回对方的身份标签：只在对方是卖家（我方是买家）时标注，对方是买家或身份未知时返回空字符串。 */
export const peerRoleLabel = (accountRole: ChatSession['account_role']): string => (accountRole === 'buyer' ? '卖家' : '');

// refundRequestPatterns 是平台退款申请卡片的展示文案。
const refundRequestPatterns = ['我发起了退款申请', '买家申请退款'];

/** 判断一条系统消息是否为买家退款申请，用于醒目展示。 */
export const isRefundRequestMessage = (content: string): boolean => refundRequestPatterns.some(/* pattern 是当前比较的退款文案。 */ pattern => content.includes(pattern));

/** 订单层面的退款判断结论。 */
export type RefundDecision = 'not_api' | 'unconfigured' | 'partial' | 'waiting' | 'pending' | 'unknown' | 'not_refundable' | 'refundable';

/** 汇总订单全部 API 卡密组的退款判断：任一不可退即不可退；仍在回调为查询中；失败为无法判断；
 *  有卡密组未配置退款 API 或尚无结论时不得给出“可以退款”，只有每个 API 卡密组都明确可退才返回 refundable。 */
export const refundDecision = (order: Pick<ConversationOrder, 'api_delivered' | 'refund_api_configured' | 'api_card_groups' | 'refund_configured_groups' | 'refund_checks'>): RefundDecision => {
  if (!order.api_delivered) return 'not_api';
  // statuses 是全部回调状态。
  const statuses = order.refund_checks.map(/* check 是当前读取状态的回调结论。 */ check => check.status);
  if (statuses.includes('not_refundable')) return 'not_refundable';
  if (statuses.includes('pending')) return 'pending';
  if (statuses.includes('failed')) return 'unknown';
  // configured 是启用了退款 API 的卡密组数。
  const configured = order.refund_api_configured ? Math.max(order.refund_configured_groups, 1) : 0;
  if (configured <= 0) return 'unconfigured';
  if (order.refund_checks.length === 0) return 'waiting';
  // groups 是以 API 方式发货的卡密组数，至少不少于已配置的数量。
  const groups = Math.max(order.api_card_groups, configured);
  if (configured < groups) return 'partial';
  if (order.refund_checks.length < configured) return 'waiting';
  return 'refundable';
};

/** 退款结论的展示文案与色调。 */
export interface RefundDecisionView {
  /** 标题文案。 */ title: string;
  /** 补充说明。 */ hint: string;
  /** 色调。 */ tone: 'positive' | 'negative' | 'attention' | 'neutral';
}

/** 返回退款结论的展示文案；failed 明确提示人工判断，不暗示可退。 */
export const refundDecisionView = (decision: RefundDecision): RefundDecisionView => {
  switch (decision) {
    case 'refundable': return { title: '退款 API：可以退款', hint: '卡密未被使用，可去鱼小铺完成退款。', tone: 'positive' };
    case 'not_refundable': return { title: '退款 API：不可退款', hint: '退款接口判断卡密已被使用，请人工确认后再处理。', tone: 'negative' };
    case 'pending': return { title: '退款 API：正在查询', hint: '已收到退款申请，正在回调退款接口。', tone: 'neutral' };
    case 'unknown': return { title: '退款 API：无法判断', hint: '退款接口超时、出错或返回格式不符，请人工判断。', tone: 'attention' };
    case 'waiting': return { title: '退款 API：尚未回调', hint: '已配置退款接口，收到退款申请后会自动回调。', tone: 'neutral' };
    case 'partial': return { title: '退款 API：只能判断部分卡密', hint: '订单里有卡密组未配置退款 API，接口无法判断全部卡密，请人工确认。', tone: 'attention' };
    case 'unconfigured': return { title: '未配置退款 API，无法判断能否退款', hint: '该订单由 API 卡发货，可在卡密设置里配置退款 API。', tone: 'neutral' };
    default: return { title: '非 API 发货订单，无法判断能否退款', hint: '该订单不是 API 卡发货，请人工判断是否退款。', tone: 'neutral' };
  }
};

// refundReasonLabels 把固定失败类别映射为中文说明。
const refundReasonLabels: Record<string, string> = {
  timeout: '请求超时', network: '网络连接失败', interrupted: '回调中断（超过 5 分钟未完成）', http_status: '接口返回错误状态', invalid_response: '返回格式不符', config_invalid: '退款配置无效',
};

/** 返回单次回调失败原因的中文说明，含 HTTP 状态码。 */
export const refundCheckReason = (check: RefundCheckResult): string => {
  // label 是失败类别的中文说明。
  const label = refundReasonLabels[check.error_reason] || check.error_reason;
  if (!label) return '';
  return check.http_status ? `${label}（HTTP ${check.http_status}）` : label;
};

/** 返回回复买家文案的发送状态说明。 */
export const refundMessageStatusLabel = (status: RefundCheckResult['message_status']): string => {
  if (status === 'sent') return '已回复买家';
  if (status === 'failed') return '回复买家失败';
  return '';
};

// sellerRefundBase 是鱼小铺订单详情页地址前缀，订单号拼在末尾。
const sellerRefundBase = 'https://seller.goofish.com/?site=COMMONPRO&spm=a21107h.42826273.0.0#/seller-trade/order-manage/order-detail?orderId=';

/** 返回鱼小铺订单详情页地址，卖家在该页手动完成退款。 */
export const sellerRefundURL = (orderID: string): string => sellerRefundBase + encodeURIComponent(orderID.trim());

/** 返回商品在闲鱼的公开详情页地址；商品标识为空时返回空字符串。 */
export const itemPageURL = (itemID: string): string => (itemID.trim() ? `https://www.goofish.com/item?id=${encodeURIComponent(itemID.trim())}` : '');

/** 选择当前显示的订单：保留用户已选且仍存在的订单，否则取排序后的第一笔。 */
export const resolveSelectedOrderID = (orders: ConversationOrder[], selected: string): string => {
  if (selected && orders.some(/* order 是当前比较的订单。 */ order => order.order_id === selected)) return selected;
  return orders[0]?.order_id || '';
};

// refundCheckWindowBefore、refundCheckWindowAfter 是把退款回调结论关联到某条退款申请消息的时间窗口（秒）：
// 回调在收到退款卡片后立即领取，最长 60 秒超时，回复买家后还会再更新一次时间。
const refundCheckWindowBefore = 120;
// refundCheckWindowAfter 是消息之后仍视为同一次申请的秒数。
const refundCheckWindowAfter = 600;

/** 把聊天消息时间统一为 Unix 秒：消息时间是毫秒，历史旧数据可能是秒，按数值大小兼容。 */
export const messageSeconds = (sentAt: number): number => (sentAt >= 10_000_000_000 ? Math.floor(sentAt / 1000) : sentAt);

// orderCreatedAtSeconds 把订单下单时间解析为 Unix 秒；无法解析时返回 null。
const orderCreatedAtSeconds = (value: string): number | null => {
  // parsed 是解析出的毫秒时间戳。
  const parsed = Date.parse(value);
  return Number.isNaN(parsed) ? null : Math.floor(parsed / 1000);
};

/** 返回某条退款申请消息应展示的订单。退款消息本身不带订单号，因此：
 *  1. 回调记录的退款卡片消息 ID 与这条消息的 message_key 相同时，直接对应；
 *  2. 否则排除下单时间晚于消息的订单，取回调结论时间落在该消息附近的订单；
 *  3. 只有最新一条退款申请消息才回退到“有结论的订单”或当前选中订单，旧消息不借用新结论；唯一且没有回调结论的订单不会混淆，旧消息也可使用；
 *  订单号总是显示，多笔候选时各自列出，不合并金额。sentAt 是消息时间（毫秒或秒均可）。 */
export const refundNoticeOrders = (orders: ConversationOrder[], selected: string, messageKey: string, sentAt: number, latest: boolean): ConversationOrder[] => {
  // keyed 是回调记录明确指向这条消息的订单。
  const keyed = messageKey ? orders.filter(/* order 是当前判断的订单。 */ order => order.refund_checks.some(/* check 是当前比较消息 ID 的回调结论。 */ check => check.event_key === messageKey)) : [];
  if (keyed.length > 0) return keyed;
  // messageSentAt 是消息的 Unix 秒。
  const messageSentAt = messageSeconds(sentAt);
  // candidates 是下单时间不晚于消息的订单；下单时间未同步时保留。
  const candidates = orders.filter(/* order 是当前判断的订单。 */ order => {
    // createdAt 是订单下单的 Unix 秒。
    const createdAt = orderCreatedAtSeconds(order.created_at);
    return createdAt === null || !messageSentAt || createdAt <= messageSentAt + refundCheckWindowBefore;
  });
  // matched 是回调结论时间落在消息附近、且没有明确指向别的消息的订单。
  const matched = messageSentAt ? candidates.filter(/* order 是当前判断的订单。 */ order => order.refund_checks.some(/* check 是当前比较时间的回调结论。 */ check =>
    !check.event_key && check.updated_at >= messageSentAt - refundCheckWindowBefore && check.updated_at <= messageSentAt + refundCheckWindowAfter)) : [];
  if (matched.length > 0) return matched;
  if (!latest) return candidates.length === 1 && candidates[0].refund_checks.length === 0 ? candidates : [];
  // checked 是已有退款回调结论的订单。
  const checked = candidates.filter(/* order 是当前判断的订单。 */ order => order.refund_checks.length > 0);
  if (checked.length > 0) return checked;
  // current 是当前选中订单。
  const current = candidates.find(/* order 是当前比较的订单。 */ order => order.order_id === selected);
  return current ? [current] : [];
};

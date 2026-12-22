import { formatLocalDateTime } from '../../../dateTime';
import type { ConversationOrder, RefundCheckResult } from './models';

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

// refundRequestPatterns 是平台退款申请卡片的展示文案。
const refundRequestPatterns = ['我发起了退款申请', '买家申请退款'];

/** 判断一条系统消息是否为买家退款申请，用于醒目展示。 */
export const isRefundRequestMessage = (content: string): boolean => refundRequestPatterns.some(/* pattern 是当前比较的退款文案。 */ pattern => content.includes(pattern));

/** 订单层面的退款判断结论。 */
export type RefundDecision = 'not_api' | 'unconfigured' | 'waiting' | 'pending' | 'unknown' | 'not_refundable' | 'refundable';

/** 汇总一笔订单的退款判断：任一卡密组不可退即不可退；只有全部明确可退才是可退；失败只算无法判断。 */
export const refundDecision = (order: Pick<ConversationOrder, 'api_delivered' | 'refund_api_configured' | 'refund_checks'>): RefundDecision => {
  if (!order.api_delivered) return 'not_api';
  if (order.refund_checks.length === 0) return order.refund_api_configured ? 'waiting' : 'unconfigured';
  // statuses 是全部回调状态。
  const statuses = order.refund_checks.map(/* check 是当前读取状态的回调结论。 */ check => check.status);
  if (statuses.includes('not_refundable')) return 'not_refundable';
  if (statuses.includes('pending')) return 'pending';
  if (statuses.includes('failed')) return 'unknown';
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
    case 'unconfigured': return { title: '未配置退款 API', hint: '该订单由 API 卡发货，可在卡密设置里配置退款 API。', tone: 'neutral' };
    default: return { title: '非 API 发货订单', hint: '该订单不是 API 卡发货，请人工判断是否退款。', tone: 'neutral' };
  }
};

// refundReasonLabels 把固定失败类别映射为中文说明。
const refundReasonLabels: Record<string, string> = {
  timeout: '请求超时', network: '网络连接失败', http_status: '接口返回错误状态', invalid_response: '返回格式不符', config_invalid: '退款配置无效',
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

/** 返回退款提示应展示的订单：优先有回调结论的 API 订单，其次当前选中订单。 */
export const refundNoticeOrders = (orders: ConversationOrder[], selected: string): ConversationOrder[] => {
  // checked 是已有退款回调结论的订单。
  const checked = orders.filter(/* order 是当前判断的订单。 */ order => order.refund_checks.length > 0);
  if (checked.length > 0) return checked;
  // current 是当前选中订单。
  const current = orders.find(/* order 是当前比较的订单。 */ order => order.order_id === selected);
  return current ? [current] : [];
};

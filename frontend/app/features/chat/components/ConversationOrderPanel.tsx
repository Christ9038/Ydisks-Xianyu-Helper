import { ChevronDown, ChevronUp, ExternalLink, Eye, EyeOff, Loader2, Package } from 'lucide-react';
import React from 'react';
import type { ChatSession, ConversationOrder, ConversationOrders } from '../models';
import { PENDING_SYNC, formatYuan, itemPageURL, maskPhone, orderStatusLabel, orderTimeLabel, quantityLabel, specLabel } from '../orderSummary';

/** 会话订单面板的输入。 */
export interface ConversationOrderPanelProps {
  /** 当前会话，用于商品卡片的兜底标题与主图。 */ session: ChatSession;
  /** 会话订单读取结果；尚未读取时为空。 */ data: ConversationOrders | null;
  /** 是否正在读取。 */ loading: boolean;
  /** 读取失败提示。 */ error: string;
  /** 当前选中的订单号。 */ selectedOrderID: string;
  /** 切换订单。 */ onSelectOrder: (orderID: string) => void;
}

/** 订单详情中的一行字段。 */
const DetailRow: React.FC<{ /** 字段名。 */ label: string; /** 字段值。 */ children: React.ReactNode }> = ({ label, children }) => (
  <div className="flex min-w-0 gap-2 py-0.5">
    <dt className="w-16 shrink-0 text-slate-400">{label}</dt>
    <dd className="min-w-0 flex-1 break-words text-slate-700 [overflow-wrap:anywhere]">{children}</dd>
  </div>
);

/** 可展开的订单详情；手机号和地址默认收起，点开才显示。 */
const OrderDetails: React.FC<{ /** 当前订单。 */ order: ConversationOrder }> = ({ order }) => {
  // revealed/setRevealed 表示是否显示完整手机号与地址；切换订单时由父组件按 key 重建而复位。
  const [revealed, setRevealed] = React.useState(false);
  // hasPrivate 表示订单里是否已有手机号或地址可显示。
  const hasPrivate = Boolean(order.receiver_phone.trim() || order.receiver_address.trim());
  // address 是城市与详细地址拼接后的完整地址。
  const address = [order.receiver_city.trim(), order.receiver_address.trim()].filter(Boolean).join(' ');
  return (
    <dl className="mt-2 rounded-xl border border-slate-200 bg-slate-50 px-3 py-2 text-xs">
      <DetailRow label="订单号">{order.order_id}</DetailRow>
      <DetailRow label="商品">{order.item_title.trim() || order.item_id || PENDING_SYNC}</DetailRow>
      <DetailRow label="规格">{specLabel(order)}</DetailRow>
      <DetailRow label="商品标价">{formatYuan(order.item_price)}</DetailRow>
      <DetailRow label="实付">{formatYuan(order.amount)}</DetailRow>
      <DetailRow label="份数">{quantityLabel(order.quantity)}</DetailRow>
      <DetailRow label="下单时间">{orderTimeLabel(order.created_at)}</DetailRow>
      <DetailRow label="付款时间">{orderTimeLabel(order.paid_at)}</DetailRow>
      <DetailRow label="收货人">{order.receiver_name.trim() || PENDING_SYNC}</DetailRow>
      <DetailRow label="手机号">{revealed ? (order.receiver_phone.trim() || PENDING_SYNC) : maskPhone(order.receiver_phone)}</DetailRow>
      <DetailRow label="收货地址">{revealed ? (address || PENDING_SYNC) : (address ? '已收起' : PENDING_SYNC)}</DetailRow>
      {hasPrivate && <button type="button" onClick={/* 切换手机号与地址的显示状态。 */ () => setRevealed(/* value 是切换前的显示状态。 */ value => !value)} className="mt-1 inline-flex items-center gap-1 font-bold text-sky-600 hover:text-sky-700">
        {revealed ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}{revealed ? '收起电话和地址' : '显示电话和地址'}
      </button>}
    </dl>
  );
};

/** 会话顶部的商品卡片、订单摘要、多笔订单切换和可展开订单详情；只展示本地已同步数据，缺失字段明确提示。 */
const ConversationOrderPanel: React.FC<ConversationOrderPanelProps> = ({ session, data, loading, error, selectedOrderID, onSelectOrder }) => {
  // detailsOpen/setDetailsOpen 表示订单详情是否展开。
  const [detailsOpen, setDetailsOpen] = React.useState(false);
  // orders 是当前会话的订单列表。
  const orders = data?.orders || [];
  // order 是当前选中的订单。
  const order = orders.find(/* candidate 是当前比较的订单。 */ candidate => candidate.order_id === selectedOrderID);
  // itemTitle、itemImage、itemPrice 是商品卡片字段：优先本地商品信息，其次会话摘要。
  const itemTitle = data?.item?.title.trim() || session.item_title?.trim() || '';
  // itemImage 是商品主图。
  const itemImage = data?.item?.image.trim() || session.item_image_url?.trim() || '';
  // itemPrice 是商品标价。
  const itemPrice = data?.item?.price || '';
  // itemURL 是商品公开详情页地址。
  const itemURL = itemPageURL(session.item_id || '');
  if (!session.item_id && orders.length === 0 && !loading && !error) return null;
  return (
    <section aria-label="商品与订单" className="shrink-0 border-b border-slate-200 bg-white px-2 py-2 sm:px-5">
      {session.item_id && <div className="flex items-center gap-3 rounded-xl border border-amber-200 bg-amber-50/60 p-2">
        <div className="h-12 w-12 shrink-0 overflow-hidden rounded-lg bg-slate-100">
          {itemImage ? <img src={itemImage} alt={itemTitle || '商品'} className="h-full w-full object-cover" /> : <Package className="m-3 h-6 w-6 text-slate-400" />}
        </div>
        <div className="min-w-0 flex-1">
          <div className="truncate text-xs font-semibold text-slate-700">{itemTitle || PENDING_SYNC}</div>
          <div className="mt-0.5 text-sm font-black text-amber-700" title="商品标价">{formatYuan(itemPrice)}</div>
        </div>
        {itemURL && <a href={itemURL} target="_blank" rel="noopener noreferrer" title="在闲鱼打开商品" aria-label="在闲鱼打开商品" className="rounded-lg p-2 text-amber-700 hover:bg-amber-100"><ExternalLink className="h-4 w-4" /></a>}
      </div>}
      <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
        {loading && !data && <span className="flex items-center gap-1 text-slate-400"><Loader2 className="h-3.5 w-3.5 animate-spin" />正在读取订单</span>}
        {error && <span className="text-red-600">订单读取失败：{error}</span>}
        {data && orders.length === 0 && !error && <span className="text-slate-500">订单：{PENDING_SYNC}（本地暂无该买家的订单）</span>}
        {order && <>
          <span className="font-bold text-slate-700">订单</span>
          <span className="font-bold text-slate-900">{orderStatusLabel(order.order_status)}</span>
          <span className="text-slate-600">实付 <b className="text-slate-900">{formatYuan(order.amount)}</b></span>
          <span className="text-slate-600">{quantityLabel(order.quantity)}</span>
          <span className="min-w-0 max-w-full truncate text-slate-600" title={specLabel(order)}>规格 {specLabel(order)}</span>
          <button type="button" aria-expanded={detailsOpen} onClick={/* 展开或收起订单详情。 */ () => setDetailsOpen(/* value 是切换前的展开状态。 */ value => !value)} className="inline-flex items-center gap-0.5 font-bold text-slate-700 underline underline-offset-2 hover:text-sky-600">
            订单详情{detailsOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
          </button>
        </>}
      </div>
      {orders.length > 1 && <div className="mt-1.5 flex gap-1 overflow-x-auto" role="tablist" aria-label="切换订单">
        {orders.map(/* candidate 是可切换的一笔订单；金额和份数按订单分别展示，不合并。 */ (candidate, index) => (
          <button key={candidate.order_id} type="button" role="tab" aria-selected={candidate.order_id === selectedOrderID} onClick={/* 切换到这笔订单。 */ () => onSelectOrder(candidate.order_id)}
            className={`shrink-0 rounded-lg border px-2 py-1 text-[11px] font-bold ${candidate.order_id === selectedOrderID ? 'border-sky-300 bg-sky-50 text-sky-700' : 'border-slate-200 text-slate-500 hover:border-sky-200'}`}>
            订单 {index + 1} · {orderStatusLabel(candidate.order_status)} · {formatYuan(candidate.amount)}{candidate.match === 'chat' ? ' · 本会话' : ''}
          </button>
        ))}
      </div>}
      {order && detailsOpen && <OrderDetails key={order.order_id} order={order} />}
    </section>
  );
};

export default ConversationOrderPanel;

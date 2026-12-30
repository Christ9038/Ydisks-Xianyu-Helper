import { ChevronDown, ChevronUp, ExternalLink, Eye, EyeOff, Package } from 'lucide-react';
import React from 'react';
import type { ChatSession, ConversationOrder, ConversationOrders } from '../models';
import { PENDING_SYNC, formatYuan, itemPageURL, maskPhone, orderStatusLabel, orderTimeLabel, quantityLabel, specLabel } from '../orderSummary';

/** 会话头部的输入。 */
export interface ConversationHeaderProps {
  /** 当前会话，提供我方身份以及商品卡片的兜底标题与主图。 */ session: ChatSession;
  /** 会话订单读取结果；尚未读取或我方是买家时为空。 */ data: ConversationOrders | null;
  /** 是否正在读取。 */ loading: boolean;
  /** 读取失败提示。 */ error: string;
  /** 当前选中的订单号。 */ selectedOrderID: string;
  /** 切换订单。 */ onSelectOrder: (orderID: string) => void;
  /** 打开指定待发货订单的发货弹窗；缺省时不显示发货入口。 */ onShipOrder?: (order: ConversationOrder) => void;
  /** 头部最左侧的对方昵称、身份与账号状态。 */ peer: React.ReactNode;
  /** 与商品订单卡片各占一半的用户备注；没有备注入口时卡片占满整个区域。 */ note?: React.ReactNode;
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
    <dl className="mt-1.5 grid gap-x-6 rounded-lg border border-slate-200 bg-slate-50 px-3 py-2 text-xs sm:grid-cols-2">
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
      {hasPrivate && <button type="button" onClick={/* 切换手机号与地址的显示状态。 */ () => setRevealed(/* value 是切换前的显示状态。 */ value => !value)} className="mt-1 inline-flex items-center gap-1 justify-self-start font-bold text-sky-600 hover:text-sky-700">
        {revealed ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}{revealed ? '收起电话和地址' : '显示电话和地址'}
      </button>}
    </dl>
  );
};

/** 会话头部：昵称、商品与订单卡片、用户备注同处一行，只有展开订单详情时才占用下方整行。
 *  换行由聊天区实际宽度决定：放不下时卡片与备注整体换到第二行，手机宽度下两者再各占一行。
 *  我方是买家时只显示商品；身份未知且没有订单时不提示订单状态。 */
const ConversationHeader: React.FC<ConversationHeaderProps> = ({ session, data, loading, error, selectedOrderID, onSelectOrder, onShipOrder, peer, note }) => {
  // sessionKey 是当前会话的复合身份。
  const sessionKey = JSON.stringify([session.account_id, session.chat_id]);
  // expandedKey/setExpandedKey 保存展开了订单详情的会话；切换会话后键不再匹配，详情自动收起。
  const [expandedKey, setExpandedKey] = React.useState('');
  // role 是我方在当前商品会话中的身份。
  const role = session.account_role || 'unknown';
  // orders 是当前会话的卖出订单；我方是买家时不展示任何订单。
  const orders = role === 'buyer' ? [] : data?.orders || [];
  // order 是当前选中的订单。
  const order = orders.find(/* candidate 是当前比较的订单。 */ candidate => candidate.order_id === selectedOrderID);
  // otherPending 是选中订单无需发货时，同一买家其余的待发货订单；默认选中的可能是更早关联到本会话的已发货订单。
  const otherPending = onShipOrder && order && order.order_status !== 'pending_ship' ? orders.filter(/* candidate 是当前判断发货状态的订单。 */ candidate => candidate.order_status === 'pending_ship') : [];
  // detailsOpen 表示当前会话的订单详情是否展开。
  const detailsOpen = Boolean(order) && expandedKey === sessionKey;
  // itemID 是会话关联商品。
  const itemID = session.item_id?.trim() || '';
  // itemTitle 是商品标题：优先本地商品信息，其次会话摘要，都没有时只写商品号。
  const itemTitle = data?.item?.title.trim() || session.item_title?.trim() || (itemID ? `商品 ${itemID}` : '');
  // itemImage 是商品主图。
  const itemImage = data?.item?.image.trim() || session.item_image_url?.trim() || '';
  // itemPrice 是商品标价；对方的商品本地没有标价，此时不显示。
  const itemPrice = data?.item?.price.trim() || '';
  // itemURL 是商品公开详情页地址。
  const itemURL = itemPageURL(itemID);
  // orderNotice 是没有订单可展示时的提示；仅确认我方是卖家时才说明读取进度或暂无订单。
  const orderNotice = role !== 'seller' || order || error ? '' : loading && !data ? '正在读取订单' : data ? '暂无订单' : '';
  // showCard 表示是否有商品或订单内容可放进卡片。
  const showCard = Boolean(itemID || order || (error && role !== 'buyer'));
  return (
    <header className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-b border-slate-200 bg-white px-2 py-2 sm:px-4">
      {peer}
      <div className="flex min-w-0 flex-[1_1_30rem] flex-wrap items-stretch gap-2 empty:hidden">
        {showCard && <section aria-label="商品与订单" className="flex min-w-0 flex-[1_1_14rem] items-center gap-2 rounded-lg border border-slate-200 px-2 py-1.5">
          <div className="h-9 w-9 shrink-0 overflow-hidden rounded-md bg-slate-100">
            {itemImage ? <img src={itemImage} alt={itemTitle || '商品'} className="h-full w-full object-cover" /> : <Package className="m-2 h-5 w-5 text-slate-400" />}
          </div>
          <div className="min-w-0 flex-1 text-xs leading-5">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="truncate font-semibold text-slate-700" title={itemTitle}>{itemTitle || '商品未知'}</span>
              {itemPrice && <span className="shrink-0 font-bold text-amber-700" title="商品标价">{formatYuan(itemPrice)}</span>}
              {itemURL && <a href={itemURL} target="_blank" rel="noopener noreferrer" title="在闲鱼打开商品" aria-label="在闲鱼打开商品" className="shrink-0 text-slate-400 hover:text-sky-600"><ExternalLink className="h-3.5 w-3.5" /></a>}
              {order && <button type="button" aria-label="订单详情" aria-expanded={detailsOpen} onClick={/* 展开或收起当前会话的订单详情。 */ () => setExpandedKey(detailsOpen ? '' : sessionKey)} className="ml-auto inline-flex shrink-0 items-center gap-0.5 font-bold text-sky-600 hover:text-sky-700">
                详情{detailsOpen ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
              </button>}
            </div>
            {orderNotice && <div className="text-slate-400">{orderNotice}</div>}
            {error && role !== 'buyer' && <div className="truncate text-red-600" title={error}>订单读取失败：{error}</div>}
            {order && <div className="flex min-w-0 flex-wrap items-center gap-x-1.5 text-slate-600">
              <span className="font-bold text-slate-900">{orderStatusLabel(order.order_status)}</span>
              <span>实付 <b className="text-slate-900">{formatYuan(order.amount)}</b></span>
              <span>{quantityLabel(order.quantity)}</span>
              {orders.length > 1 && <span title={`共 ${orders.length} 笔订单`}>{orders.length} 笔</span>}
              {onShipOrder && order.order_status === 'pending_ship' && <button type="button" onClick={/* 对当前选中的待发货订单打开发货弹窗。 */ () => onShipOrder(order)} className="ml-auto shrink-0 rounded-md bg-sky-500 px-2.5 py-0.5 font-bold text-white transition hover:bg-sky-600">立即发货</button>}
              {otherPending.length > 0 && <button type="button" title="切换到待发货订单" onClick={/* 切换到第一笔待发货订单，由用户核对后再发货。 */ () => onSelectOrder(otherPending[0].order_id)} className="ml-auto shrink-0 font-bold text-amber-700 hover:text-amber-800">另有 {otherPending.length} 笔待发货</button>}
            </div>}
          </div>
        </section>}
        {note}
      </div>
      {order && detailsOpen && <div className="max-h-[45vh] basis-full overflow-y-auto">
        {orders.length > 1 && <div className="flex gap-1 overflow-x-auto" role="tablist" aria-label="切换订单">
          {orders.map(/* candidate 是可切换的一笔订单；金额和份数按订单分别展示，不合并。 */ (candidate, index) => (
            <button key={candidate.order_id} type="button" role="tab" aria-selected={candidate.order_id === selectedOrderID} onClick={/* 切换到这笔订单。 */ () => onSelectOrder(candidate.order_id)}
              className={`shrink-0 rounded-lg border px-2 py-1 text-[11px] font-bold ${candidate.order_id === selectedOrderID ? 'border-sky-300 bg-sky-50 text-sky-700' : 'border-slate-200 text-slate-500 hover:border-sky-200'}`}>
              订单 {index + 1} · {orderStatusLabel(candidate.order_status)} · {formatYuan(candidate.amount)}{candidate.match === 'chat' ? ' · 本会话' : ''}
            </button>
          ))}
        </div>}
        <OrderDetails key={order.order_id} order={order} />
      </div>}
    </header>
  );
};

export default ConversationHeader;

import { AlertTriangle, ExternalLink } from 'lucide-react';
import React from 'react';
import type { ConversationOrder } from '../models';
import { formatYuan, refundCheckReason, refundDecision, refundDecisionView, refundMessageStatusLabel, sellerRefundURL } from '../orderSummary';

/** 退款申请提示的输入。 */
export interface RefundRequestNoticeProps {
  /** 退款系统消息正文。 */ content: React.ReactNode;
  /** 消息时间文本。 */ time: string;
  /** 需要展示退款判断的订单。 */ orders: ConversationOrder[];
}

// toneClasses 把结论色调映射为徽标样式。
const toneClasses = {
  positive: 'border-emerald-200 bg-emerald-50 text-emerald-800',
  negative: 'border-red-200 bg-red-50 text-red-800',
  attention: 'border-amber-300 bg-amber-50 text-amber-900',
  neutral: 'border-slate-200 bg-white text-slate-700',
} as const;

/** 单笔订单的退款判断与跳转按钮；只有退款 API 明确返回全部可退时才显示“去鱼小铺退货”。 */
const RefundOrderResult: React.FC<{ /** 当前订单。 */ order: ConversationOrder; /** 是否显示订单号前缀。 */ showOrderID: boolean }> = ({ order, showOrderID }) => {
  // decision 是订单的退款判断。
  const decision = refundDecision(order);
  // view 是判断的展示文案。
  const view = refundDecisionView(decision);
  return (
    <div className={`rounded-lg border px-3 py-2 text-left ${toneClasses[view.tone]}`}>
      <div className="text-xs font-black">{showOrderID ? `订单 ${order.order_id}（实付 ${formatYuan(order.amount)}）：` : ''}{view.title}</div>
      <div className="mt-0.5 text-[11px] opacity-80">{view.hint}</div>
      {order.refund_checks.map(/* check 是一次退款 API 回调结论。 */ check => (
        <div key={check.card_id} className="mt-1 text-[11px]">
          {check.message && <div className="whitespace-pre-wrap break-words">接口说明：{check.message}</div>}
          {refundCheckReason(check) && <div>失败原因：{refundCheckReason(check)}</div>}
          {refundMessageStatusLabel(check.message_status) && <div className="opacity-80">{refundMessageStatusLabel(check.message_status)}</div>}
        </div>
      ))}
      {decision === 'refundable' && <a href={sellerRefundURL(order.order_id)} target="_blank" rel="noopener noreferrer"
        className="mt-2 inline-flex items-center gap-1 rounded-lg bg-emerald-600 px-3 py-1.5 text-xs font-bold text-white shadow-sm hover:bg-emerald-700">
        去鱼小铺退货<ExternalLink className="h-3.5 w-3.5" />
      </a>}
    </div>
  );
};

/** 醒目展示买家退款申请系统消息，并附上 API 发货订单的退款 API 判断结果，方便人工决定是否退款。 */
const RefundRequestNotice: React.FC<RefundRequestNoticeProps> = ({ content, time, orders }) => (
  <div className="flex justify-center py-1" role="note" aria-label="买家退款申请">
    <div className="w-full max-w-[calc(100%-1rem)] rounded-xl border-2 border-amber-400 bg-amber-50 px-3 py-2 text-center shadow-sm sm:max-w-[82%] sm:px-4">
      <div className="flex items-center justify-center gap-1.5 text-sm font-black text-amber-900"><AlertTriangle className="h-4 w-4" />{content}</div>
      <div className="mt-0.5 text-[10px] text-amber-700">{time}</div>
      {orders.length > 0 && <div className="mt-2 space-y-1.5">
        {orders.map(/* order 是需要展示退款判断的订单。 */ order => <RefundOrderResult key={order.order_id} order={order} showOrderID={orders.length > 1} />)}
      </div>}
    </div>
  </div>
);

export default RefundRequestNotice;

import { AlertTriangle, ExternalLink } from 'lucide-react';
import React from 'react';
import type { ConversationOrder } from '../models';
import { formatYuan, refundCheckReason, refundDecision, refundDecisionView, refundMessageStatusLabel, sellerRefundURL } from '../orderSummary';

/** 退款申请提示的输入。 */
export interface RefundRequestNoticeProps {
  /** 退款系统消息正文。 */ content: React.ReactNode;
  /** 消息时间文本。 */ time: string;
  /** 需要展示退款判断的订单。 */ orders: ConversationOrder[];
  /** 没有对应订单时的说明；订单读取中传空字符串，暂不显示结论。 */ emptyText: string;
}

// toneClasses 把结论色调映射为文字颜色。
const toneClasses = {
  positive: 'text-emerald-700', negative: 'text-red-700', attention: 'text-amber-800', neutral: 'text-slate-600',
} as const;

/** 单笔订单的退款结论；只有退款 API 明确返回全部可退时才显示“去鱼小铺退货”。 */
const RefundOrderResult: React.FC<{ /** 当前订单。 */ order: ConversationOrder }> = ({ order }) => {
  // decision 是订单的退款判断。
  const decision = refundDecision(order);
  // view 是判断的展示文案。
  const view = refundDecisionView(decision);
  // paid 是有退款 API 结论时附带的实付金额；无法判断的订单只提示原因。
  const paid = decision === 'not_api' || decision === 'unconfigured' ? '' : `（实付 ${formatYuan(order.amount)}）`;
  return (
    <div className="mt-1 border-t border-amber-200 pt-1">
      <div className={`font-bold ${toneClasses[view.tone]}`} title={view.hint}>{`订单 ${order.order_id}${paid}：`}{view.title}</div>
      {order.refund_checks.map(/* check 是一次退款 API 回调结论。 */ check => (
        <div key={check.card_id} className="text-[11px] text-slate-600">
          {check.message && <div>接口说明：{check.message}</div>}
          {refundCheckReason(check) && <div>失败原因：{refundCheckReason(check)}</div>}
          {refundMessageStatusLabel(check.message_status) && <div>{refundMessageStatusLabel(check.message_status)}</div>}
        </div>
      ))}
      {decision === 'refundable' && <a href={sellerRefundURL(order.order_id)} target="_blank" rel="noopener noreferrer"
        className="mt-1 inline-flex items-center gap-1 rounded-md bg-emerald-600 px-2 py-0.5 text-[11px] font-bold text-white hover:bg-emerald-700">
        去鱼小铺退货<ExternalLink className="h-3 w-3" />
      </a>}
    </div>
  );
};

/** 用与普通系统消息同尺寸的黄色气泡提示买家申请退款；始终附上每笔订单能否判断退款的结论。 */
const RefundRequestNotice: React.FC<RefundRequestNoticeProps> = ({ content, time, orders, emptyText }) => (
  <div className="flex justify-center py-1" role="note" aria-label="买家退款申请">
    <div className="max-w-[calc(100%-1rem)] whitespace-pre-wrap break-words rounded-xl border border-amber-300 bg-amber-50 px-3 py-2 text-center text-xs leading-5 text-amber-900 [overflow-wrap:anywhere] sm:max-w-[82%] sm:px-4">
      <div><AlertTriangle className="mr-1 inline h-3.5 w-3.5 align-[-2px]" />{content}</div>
      {orders.map(/* order 是需要展示退款判断的订单。 */ order => <RefundOrderResult key={order.order_id} order={order} />)}
      {orders.length === 0 && emptyText && <div className="mt-1 border-t border-amber-200 pt-1 font-bold text-slate-600">{emptyText}</div>}
      <div className="mt-1 text-[10px] text-amber-700">{time}</div>
    </div>
  </div>
);

export default RefundRequestNotice;

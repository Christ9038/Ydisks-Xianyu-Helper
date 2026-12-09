import React from 'react';
import { useOrderReviewGift } from '../reviewGift';

// ReviewGiftSectionProps 描述补发评价赠品区块需要的订单信息。
export interface ReviewGiftSectionProps {
  // orderId 是被查看的订单号；组件以它作为 key 挂载，切换订单会丢弃旧实例的提交结果。
  orderId: string;
}

// confirmText 是补发前的二次确认说明，强调只在买家确实已评价时使用以及不会重复发送。
const confirmText =
  '确认买家已经在闲鱼完成评价？\n\n' +
  '系统没有收到这笔订单的评价通知时才需要补发。将按“评价后发送赠品”规则发送一次赠品；' +
  '同一订单只会发送一次，之后即使评价通知迟到也不会重复发送。';

// ReviewGiftSection 在已完成订单的详情中提供“补发评价赠品”入口，仅在用户点击并确认后发起一次请求。
export const ReviewGiftSection: React.FC<ReviewGiftSectionProps> = ({ orderId }) => {
  // state 是该订单的补发状态。
  const state = useOrderReviewGift(orderId);

  // submit 二次确认后提交补发。
  const submit = () => {
    if (!window.confirm(confirmText)) return;
    void state.send();
  };

  return (
    <div className="space-y-3">
      <h4 className="text-lg font-bold text-gray-800">评价赠品</h4>
      <p className="text-xs text-gray-500">买家已评价但规则日志里没有“买家评价”记录、赠品没有自动发出时，可在这里补发一次。</p>
      {state.error && <div role="alert" className="text-sm text-red-600">{state.error}</div>}
      {state.result && (
        <div role="status" className="rounded-xl bg-green-50 p-3 text-sm text-green-800">
          {state.result.status === 'queued' ? '赠品已进入延迟队列，将按规则延迟发送。' : '已补发评价赠品。'}
        </div>
      )}
      <button type="button" disabled={state.busy || state.result !== null} onClick={submit}
        className="rounded-xl bg-gray-900 px-4 py-2 text-sm font-bold text-white disabled:opacity-40">
        {state.busy ? '正在补发…' : '补发评价赠品'}
      </button>
    </div>
  );
};

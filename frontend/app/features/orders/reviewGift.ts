import { useCallback,useEffect,useRef,useState } from 'react';
import { sendOrderReviewGift } from './api';
import type { OrderReviewGiftResult } from './models';

// ReviewGiftState 描述订单详情中“补发评价赠品”的提交状态与操作。
export interface ReviewGiftState {
  // busy 表示补发请求正在提交，期间禁止重复提交。
  busy: boolean;
  // result 是最近一次成功补发的结果，未补发或失败后为 null。
  result: OrderReviewGiftResult | null;
  // error 是最近一次补发失败的提示，成功后清空。
  error: string | null;
  // send 提交一次补发；服务端防重，同一订单同一规则最多发送一次。
  send: () => Promise<void>;
}

// reviewGiftFailureMessage 把未知异常转换为可展示文案。
const reviewGiftFailureMessage = (failure: unknown): string =>
  failure instanceof Error && failure.message ? failure.message : '补发评价赠品失败';

// useOrderReviewGift 管理单个订单的评价赠品补发。调用方必须以订单号作为 key 挂载：切换订单会卸载旧实例，
// 卸载后到达的结果被丢弃，不会写入新订单的界面。补发本身只在用户点击时发起，不会自动请求。
export const useOrderReviewGift = (orderId: string): ReviewGiftState => {
  // busy 表示提交进行中。
  const [busy, setBusy] = useState(false);
  // result 保存最近一次成功结果。
  const [result, setResult] = useState<OrderReviewGiftResult | null>(null);
  // error 保存最近一次失败提示。
  const [error, setError] = useState<string | null>(null);
  // alive 标记实例是否仍挂载，卸载后丢弃提交结果。
  const alive = useRef(true);
  // submitting 是同步提交闸门，防止状态更新前的重复点击。
  const submitting = useRef(false);

  useEffect(
    // 挂载状态副作用：卸载时标记实例失效。
    () => {
      alive.current = true;
      // 清理函数：卸载后丢弃仍在途的补发结果。
      return /* 标记实例已卸载。 */ () => { alive.current = false; };
    },
    [],
  );

  // send 串行提交一次补发。
  const send = useCallback(/* sendAction 提交补发评价赠品。 */ async () => {
    if (submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError(null);
    try {
      // next 是服务端返回的补发结果。
      const next = await sendOrderReviewGift(orderId);
      if (alive.current) setResult(next);
    } catch (/* failure 是补发失败原因。 */ failure: unknown) {
      if (alive.current) {
        setResult(null);
        setError(reviewGiftFailureMessage(failure));
      }
    } finally {
      submitting.current = false;
      if (alive.current) setBusy(false);
    }
  }, [orderId]);

  return { busy, result, error, send };
};

import { useCallback,useEffect,useRef,useState } from 'react';
import { approveOrderOwnership,getOrderOwnershipApproval,revokeOrderOwnership } from './api';
import type { OrderOwnershipApproval } from './models';

// OwnershipApprovalState 描述订单详情中“改挂到真实卖家账号”的状态与操作。
export interface OwnershipApprovalState {
  // approval 是待执行的改挂确认；没有确认时为 null。
  approval: OrderOwnershipApproval | null;
  // loading 表示首次读取或重新读取仍在进行。
  loading: boolean;
  // error 是读取或提交失败的提示，成功后清空。
  error: string | null;
  // busy 表示确认或撤销请求正在提交，期间禁止重复提交。
  busy: boolean;
  // approve 确认把订单改挂到 targetCookieId；只记录确认，不请求平台。
  approve: (targetCookieId: string) => Promise<void>;
  // revoke 撤销当前确认。
  revoke: () => Promise<void>;
  // reload 重新读取当前确认。
  reload: () => void;
}

// failureMessage 把未知异常转换为可展示文案；fallback 是没有可用信息时的提示。
const failureMessage = (failure: unknown, fallback: string): string =>
  failure instanceof Error && failure.message ? failure.message : fallback;

// useOrderOwnershipApproval 管理单个订单的改挂确认。调用方必须以订单号作为 key 挂载：切换订单会卸载旧实例，
// 读取请求被取消，未完成的确认或撤销结果在卸载后被丢弃，不会写入新订单的界面。
export const useOrderOwnershipApproval = (orderId: string): OwnershipApprovalState => {
  // approval 保存最近一次读取或提交得到的确认。
  const [approval, setApproval] = useState<OrderOwnershipApproval | null>(null);
  // loading 表示读取进行中。
  const [loading, setLoading] = useState(true);
  // error 保存最近一次失败提示。
  const [error, setError] = useState<string | null>(null);
  // busy 表示提交进行中。
  const [busy, setBusy] = useState(false);
  // reloadToken 递增时重新读取。
  const [reloadToken, setReloadToken] = useState(0);
  // alive 标记实例是否仍挂载，卸载后丢弃提交结果。
  const alive = useRef(true);
  // submitting 是同步提交闸门，防止状态更新前的重复点击。
  const submitting = useRef(false);

  useEffect(
    // 挂载状态副作用：卸载时标记实例失效。
    () => {
      alive.current = true;
      // 清理函数：卸载后丢弃仍在途的提交结果。
      return /* 标记实例已卸载。 */ () => { alive.current = false; };
    },
    [],
  );

  useEffect(
    // 读取副作用：订单或重载令牌变化时读取确认，清理函数取消旧请求。
    () => {
      // controller 绑定本次读取请求的生命周期。
      const controller = new AbortController();
      setLoading(true);
      setError(null);
      getOrderOwnershipApproval(orderId, { signal: controller.signal })
        .then(/* result 是本次读取的确认，请求已取消时丢弃。 */ result => {
          if (!controller.signal.aborted) setApproval(result);
        })
        .catch(/* failure 是读取失败原因，请求已取消时不展示。 */ failure => {
          if (!controller.signal.aborted) setError(failureMessage(failure, '读取改挂确认失败'));
        })
        .finally(/* 仅当前请求结束时关闭加载状态。 */ () => {
          if (!controller.signal.aborted) setLoading(false);
        });
      // 清理函数：切换订单或卸载时中止读取。
      return /* 中止未完成的读取。 */ () => controller.abort();
    },
    [orderId, reloadToken],
  );

  // submit 串行执行一次确认或撤销；action 返回新的确认（撤销时为 null），fallback 是失败兜底文案。
  const submit = useCallback(/* submitAction 执行一次改挂提交。 */ async (action: () => Promise<OrderOwnershipApproval | null>, fallback: string) => {
    if (submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError(null);
    try {
      // next 是提交成功后的确认状态。
      const next = await action();
      if (alive.current) setApproval(next);
    } catch (/* failure 是提交失败原因。 */ failure: unknown) {
      if (alive.current) setError(failureMessage(failure, fallback));
    } finally {
      submitting.current = false;
      if (alive.current) setBusy(false);
    }
  }, []);

  // approve 确认改挂到 targetCookieId。
  const approve = useCallback(/* approveAction 提交改挂确认。 */ (targetCookieId: string) =>
    submit(/* 调用确认接口。 */ () => approveOrderOwnership(orderId, targetCookieId), '保存改挂确认失败'), [orderId, submit]);

  // revoke 撤销当前确认。
  const revoke = useCallback(/* revokeAction 撤销改挂确认。 */ () =>
    submit(/* 调用撤销接口，成功后没有确认。 */ async () => { await revokeOrderOwnership(orderId); return null; }, '撤销改挂确认失败'), [orderId, submit]);

  // reload 递增重载令牌；previous 是上一个令牌值。
  const reload = useCallback(/* reloadAction 重新读取确认。 */ () => setReloadToken(/* previous 是上一个令牌值。 */ previous => previous + 1), []);

  return { approval, loading, error, busy, approve, revoke, reload };
};

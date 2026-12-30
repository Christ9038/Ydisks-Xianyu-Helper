import { useCallback,useEffect,useRef,useState,type RefObject } from 'react';
import { manualShipOrder } from './api';

// OrderShipMode 表示订单发货操作的两种业务模式。
export type OrderShipMode = 'status_only' | 'full_delivery';

// OrderShipResult 描述订单发货弹窗展示的结果信息。
export interface OrderShipResult {
  // success 表示发货操作是否成功。
  success: boolean;
  // message 保存发货操作的用户可见说明。
  message: string;
}

// orderErrorMessage 将未知异常转换为稳定的订单动作提示。
export const orderErrorMessage = (error: unknown, fallback: string): string => error instanceof Error ? error.message : fallback;

// ClosedDialogReporter 提供弹窗类平台动作共用的挂载标记和迟到结果处理。
export interface ClosedDialogReporter {
  // mounted 表示所属页面是否仍挂载；卸载后不得再写入状态或弹出提示。
  mounted: RefObject<boolean>;
  // reportClosedDialogResult 刷新订单，并在动作失败时提示用户。
  reportClosedDialogResult: (succeeded: boolean, message: string) => void;
}

// useClosedDialogReporter 处理弹窗关闭后才返回的平台动作；onChanged 重新读取订单，不取消已提交的动作。
export const useClosedDialogReporter = (onChanged: () => void | Promise<void>): ClosedDialogReporter => {
  // mounted 防止平台动作完成后写入已卸载页面。
  const mounted = useRef(true);
  useEffect(/* 挂载周期只控制本地展示，不撤销已提交的平台动作。 */ () => {
    mounted.current = true;
    return /* 卸载后丢弃所有迟到结果。 */ () => { mounted.current = false; };
  }, []);
  // reportClosedDialogResult 处理弹窗关闭或换单后才返回的平台动作：动作本身已经生效，因此仍刷新订单，失败时单独提示。
  const reportClosedDialogResult = useCallback(/* succeeded 是动作是否成功；message 是带订单号的结果说明。 */ (succeeded: boolean, message: string): void => {
    if (!mounted.current) return;
    void onChanged();
    if (!succeeded) alert(message);
  }, [onChanged]);

  return { mounted, reportClosedDialogResult };
};

// OrderShipState 暴露发货弹窗的状态与动作。
export interface OrderShipState {
  // showShipModal 表示订单发货弹窗是否打开。
  showShipModal: boolean;
  // shipOrderId 保存当前待发货订单号。
  shipOrderId: string;
  // shipLoading 表示发货请求是否正在执行；关闭弹窗后仍保持到请求收束。
  shipLoading: boolean;
  // shipResult 保存最近一次发货操作结果。
  shipResult: OrderShipResult | null;
  // handleShip 打开指定订单的发货弹窗。
  handleShip: (orderId: string) => void;
  // executeShip 按指定模式提交当前订单的发货。
  executeShip: (mode: OrderShipMode) => Promise<void>;
  // closeShipModal 关闭订单发货弹窗并清理结果。
  closeShipModal: () => void;
}

// useOrderShip 管理单笔订单的手动发货；使用方在请求未结束前必须保持挂载，否则重复提交保护会丢失。
// onChanged 在订单可能变化后触发，引用应保持稳定。
export const useOrderShip = ({ onChanged }: { /** 重新读取订单。 */ onChanged: () => void | Promise<void> }): OrderShipState => {
  // showShipModal 表示订单发货弹窗是否打开。
  const [showShipModal, setShowShipModal] = useState(false);
  // shipOrderId 保存当前待发货订单号。
  const [shipOrderId, setShipOrderId] = useState('');
  // shipLoading 表示发货请求是否正在执行。
  const [shipLoading, setShipLoading] = useState(false);
  // shipResult 保存最近一次发货操作结果。
  const [shipResult, setShipResult] = useState<OrderShipResult | null>(null);
  // shipGeneration 绑定当前发货弹窗；关闭、换单或卸载会使旧结果失效，平台动作本身继续完成。
  const shipGeneration = useRef(0);
  // shipBusy 防止同一 Hook 在发货未收束前重复提交；弹窗切换不会取消外部发货。
  const shipBusy = useRef(false);
  // mounted、reportClosedDialogResult 处理页面卸载和弹窗关闭后才返回的发货结果。
  const { mounted, reportClosedDialogResult } = useClosedDialogReporter(onChanged);

  useEffect(/* 卸载时使弹窗结果失效，不假装撤销已提交的发货。 */ () => {
    return /* 在途动作仍由服务端负责完成。 */ () => { shipGeneration.current += 1; };
  }, []);

  // handleShip 打开发货弹窗并选择待发货订单。
  const handleShip = useCallback(/* shipAction 打开发货弹窗并保存订单号。 */ (orderId: string) => {
    shipGeneration.current += 1;
    setShipOrderId(orderId);
    setShipResult(null);
    setShowShipModal(true);
  }, []);

  // executeShip 执行指定模式的订单发货并更新结果。
  const executeShip = useCallback(/* executeShipAction 执行指定模式的订单发货。 */ async (mode: OrderShipMode) => {
    if (shipBusy.current) return;
    shipBusy.current = true;
    // generation 是提交时弹窗代次，只有同一弹窗可展示结果。
    const generation = shipGeneration.current;
    setShipLoading(true);
    setShipResult(null);
    try {
      // response 保存订单批量发货接口响应。
      let response = await manualShipOrder([shipOrderId], mode);
      // result 保存当前订单的发货结果行。
      let result = response.results?.[0];
      if (generation !== shipGeneration.current) {
        reportClosedDialogResult(result?.success === true, `订单 ${shipOrderId}：${result?.message || '发货失败'}`);
        return;
      }
      if (result?.status === 'needs_confirmation') {
        // 订单曾发过货（可能来自改挂前的账号），用户二次确认后才带确认标记重新提交，否则不执行任何动作。
        if (!window.confirm(`${result.message}\n\n确定仍要完整发货吗？`)) {
          setShipResult({ success: false, message: '已取消：订单曾发过货，未重复发货' });
          return;
        }
        response = await manualShipOrder([shipOrderId], mode, true);
        result = response.results?.[0];
        if (generation !== shipGeneration.current) {
          reportClosedDialogResult(result?.success === true, `订单 ${shipOrderId}：${result?.message || '发货失败'}`);
          return;
        }
      }
      if (result?.success) {
        setShipResult({ success: true, message: result.message });
        void onChanged();
      } else {
        setShipResult({ success: false, message: result?.message || '发货失败' });
      }
    } catch (/* error 表示订单发货请求异常。 */ error: unknown) {
      // message 是发货请求失败的用户可见原因。
      const message = orderErrorMessage(error, '请求失败');
      if (generation !== shipGeneration.current) {
        reportClosedDialogResult(false, `订单 ${shipOrderId} 发货失败：${message}`);
        return;
      }
      setShipResult({ success: false, message });
    } finally {
      shipBusy.current = false;
      if (mounted.current) setShipLoading(false);
    }
  }, [mounted, onChanged, reportClosedDialogResult, shipOrderId]);

  // closeShipModal 关闭订单发货弹窗并清理结果。
  const closeShipModal = useCallback(/* closeShipAction 关闭订单发货弹窗。 */ () => {
    shipGeneration.current += 1;
    setShowShipModal(false);
    setShipResult(null);
  }, []);

  return { showShipModal, shipOrderId, shipLoading, shipResult, handleShip, executeShip, closeShipModal };
};

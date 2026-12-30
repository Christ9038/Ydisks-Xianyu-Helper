import React,{ useEffect } from 'react';
import type { OrderShipHostProps } from '../../../../shared/ui/orderShip';
import { useOrderShip } from '../orderShip';
import { OrderShipDialog } from './OrderShipDialog';

/** OrderShipHost 供其他功能页复用订单发货弹窗；弹窗关闭后组件仍须挂载，以保留在途发货的重复提交保护。 */
const OrderShipHost: React.FC<OrderShipHostProps> = ({ target, onChanged, onClosed }) => {
  // shipState 保存发货弹窗状态与动作。
  const { showShipModal, shipLoading, shipResult, handleShip, executeShip, closeShipModal } = useOrderShip({ onChanged });
  // requestId、orderID 标识最近一次打开请求。
  const { requestId, orderID } = target;
  useEffect(/* 每个新的打开请求切换到对应订单；换单会使旧弹窗的迟到结果失效，没有需要释放的资源。 */ () => {
    handleShip(orderID);
  }, [handleShip, orderID, requestId]);
  if (!showShipModal) return null;
  return <OrderShipDialog loading={shipLoading} result={shipResult} summary={target} onShip={/* mode 是用户选择的发货方式。 */ mode => void executeShip(mode)}
    onClose={/* 关闭弹窗并通知调用方刷新可能过期的订单状态。 */ () => { closeShipModal(); onClosed(); }} />;
};

export default OrderShipHost;

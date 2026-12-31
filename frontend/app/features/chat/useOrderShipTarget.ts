import { useCallback, useState } from 'react';
import type { OrderShipTarget } from '../../../shared/ui/orderShip';
import type { ConversationOrder } from './models';
import { PENDING_SYNC, formatYuan, quantityLabel, specLabel } from './orderSummary';

/** 发货请求 Hook 的返回值。 */
export interface OrderShipTargetState {
  /** 最近一次发货弹窗请求；从未点击发货时为空。 */ shipTarget: OrderShipTarget | null;
  /** 为指定订单发起新的发货弹窗请求。 */ openShip: (order: ConversationOrder) => void;
}

/** 把聊天页订单转换为发货弹窗请求；摘要取订单自身的商品而非会话商品，避免同一买家多件商品时发错订单。 */
export const useOrderShipTarget = (): OrderShipTargetState => {
  // shipTarget/setShipTarget 保存最近一次请求；关闭弹窗后不清空，使发货宿主保持挂载。
  const [shipTarget, setShipTarget] = useState<OrderShipTarget | null>(null);
  // openShip 每次点击都递增请求编号，因此同一订单关闭后可以再次打开。
  const openShip = useCallback(/* order 是用户点击发货的订单。 */ (order: ConversationOrder) => setShipTarget(/* current 是上一次请求，仅用于递增编号。 */ current => ({
    requestId: (current?.requestId || 0) + 1, orderID: order.order_id, itemTitle: order.item_title.trim() || order.item_id || PENDING_SYNC,
    spec: specLabel(order), quantity: quantityLabel(order.quantity), amount: formatYuan(order.amount),
  })), []);
  return { shipTarget, openShip };
};

import type { ComponentType } from 'react';

/** OrderShipSummary 是发货弹窗展示的订单核对信息；同一买家可能有多件商品的订单，发货前必须能看清是哪一笔。 */
export interface OrderShipSummary {
  /** orderID 是平台订单号。 */
  orderID: string;
  /** itemTitle 是订单自身的商品标题，不是当前会话的商品标题。 */
  itemTitle: string;
  /** spec 是已格式化的规格文案。 */
  spec: string;
  /** quantity 是已格式化的购买份数文案，未知时不默认为 1。 */
  quantity: string;
  /** amount 是已格式化的实付金额文案。 */
  amount: string;
}

/** OrderShipTarget 是一次打开发货弹窗的请求。 */
export interface OrderShipTarget extends OrderShipSummary {
  /** requestId 逐次递增，用于区分对同一订单的多次打开。 */
  requestId: number;
}

/** OrderShipHostProps 是应用壳注入其他功能页的发货弹窗属性；宿主必须保持挂载，否则会丢失在途发货的重复提交保护。 */
export interface OrderShipHostProps {
  /** target 是最近一次打开请求；关闭弹窗后仍保留，不表示弹窗打开。 */
  target: OrderShipTarget;
  /** onChanged 在发货可能改变订单后通知调用方重新读取，包括弹窗关闭后才返回的结果。 */
  onChanged: () => void;
  /** onClosed 在用户关闭弹窗后触发，调用方可借此刷新可能过期的订单状态。 */
  onClosed: () => void;
}

/** OrderShipHostComponent 是应用壳按需注入的发货弹窗组件类型。 */
export type OrderShipHostComponent = ComponentType<OrderShipHostProps>;

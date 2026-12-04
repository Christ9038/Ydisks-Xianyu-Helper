import { useCallback,useEffect,useRef,useState,type Dispatch,type SetStateAction } from 'react';
import type { AccountDetail,Order } from './api';
import { adjustOrderPrice,deleteOrder,manualReviewGiftOrder,manualShipOrder,reassignOrder,syncOrders,syncSingleOrder,updateOrder } from './api';
import { parseAdjustPriceInput } from './priceInput';
import { OrderRefreshStillRunningError } from './refreshErrors';
import { formatOrderSyncResult } from './syncResult';

// OrderShipMode 表示订单发货操作的两种业务模式。
export type OrderShipMode = 'status_only' | 'full_delivery';

// OrderShipResult 描述订单发货弹窗展示的结果信息。
export interface OrderShipResult {
  // success 表示发货操作是否成功。
  success: boolean;
  // message 保存发货操作的用户可见说明。
  message: string;
}

// OrderPriceResult 描述改价弹窗展示的结果信息。
export interface OrderPriceResult {
  // success 表示平台是否已确认改价；本地待同步时仍为 true，提示文案说明后续同步。
  success: boolean;
  // message 保存改价操作的用户可见说明。
  message: string;
}

// OrderActionsOptions 描述订单动作协调器依赖的查询状态和页面操作。
export interface OrderActionsOptions {
  // orders 保存当前分页中的订单，用于删除后的分页判断。
  orders: Order[];
  // accounts 保存当前用户的非敏感账号摘要，供改挂选择目标卖家。
  accounts: AccountDetail[];
  // page 保存当前订单列表页码。
  page: number;
  // accountFilter 保存当前账号筛选条件。
  accountFilter: string;
  // filter 保存当前订单状态筛选条件。
  filter: string;
  // searchText 是当前搜索条件，用于隔离搜索切换前的删除结果。
  searchText?: string;
  // setPage 更新订单列表页码。
  setPage: Dispatch<SetStateAction<number>>;
  // loadOrders 刷新当前筛选条件下的订单列表。
  loadOrders: () => Promise<void>;
}

// OrderActionsState 暴露订单页面动作、弹窗状态和异步结果。
export interface OrderActionsState {
  // showDetailModal 表示订单详情弹窗是否打开。
  showDetailModal: boolean;
  // selectedOrder 保存当前查看详情的订单。
  selectedOrder: Order | null;
  // showEditModal 表示订单编辑弹窗是否打开。
  showEditModal: boolean;
  // editingOrder 保存当前编辑中的订单草稿。
  editingOrder: Partial<Order> | null;
  // showShipModal 表示订单发货弹窗是否打开。
  showShipModal: boolean;
  // shipOrderId 保存当前待发货订单号。
  shipOrderId: string;
  // shipLoading 表示发货请求是否正在执行。
  shipLoading: boolean;
  // shipResult 保存最近一次发货操作结果。
  shipResult: OrderShipResult | null;
  // showPriceModal 表示订单改价弹窗是否打开。
  showPriceModal: boolean;
  // priceOrder 保存当前正在改价的订单。
  priceOrder: Order | null;
  // priceDraft 保存改价输入框中的金额文本草稿。
  priceDraft: string;
  // priceLoading 表示改价请求是否正在执行。
  priceLoading: boolean;
  // priceResult 保存最近一次改价操作结果。
  priceResult: OrderPriceResult | null;
  // syncingOrderId 保存当前正在单笔同步的订单号。
  syncingOrderId: string | null;
  // deletingOrderId 保存当前正在删除的订单号。
  deletingOrderId: string | null;
  // reviewGiftLoadingOrderId 保存当前正在补发评价赠品的订单号。
  reviewGiftLoadingOrderId: string | null;
  // reassignLoadingOrderId 保存当前正在改挂的订单号。
  reassignLoadingOrderId: string | null;
  // handleSync 同步当前筛选条件下的订单。
  handleSync: () => Promise<void>;
  // handleShip 打开发货弹窗并选择待发货订单。
  handleShip: (orderId: string) => void;
  // executeShip 执行指定模式的订单发货。
  executeShip: (mode: OrderShipMode) => Promise<void>;
  // handleManualReviewGift 在卖家确认买家已评价后，按规则补发评价赠品。
  handleManualReviewGift: (orderId: string) => Promise<void>;
  // handleReassign 将互拍错绑订单改挂到目标卖家账号。
  handleReassign: (order: Order) => Promise<void>;
  // handleAdjustPrice 打开指定未付款订单的改价弹窗。
  handleAdjustPrice: (order: Order) => void;
  // setPriceDraft 更新改价输入框草稿。
  setPriceDraft: (value: string) => void;
  // executeAdjustPrice 校验并提交当前改价草稿。
  executeAdjustPrice: () => Promise<void>;
  // closePriceModal 关闭订单改价弹窗并清理结果。
  closePriceModal: () => void;
  // handleViewDetail 打开指定订单的详情弹窗。
  handleViewDetail: (order: Order) => void;
  // handleEdit 打开指定订单的编辑弹窗。
  handleEdit: (order: Order) => void;
  // handleSaveEdit 保存当前订单编辑草稿。
  handleSaveEdit: () => Promise<void>;
  // updateEditingOrder 更新当前订单编辑草稿的局部字段。
  updateEditingOrder: (patch: Partial<Order>) => void;
  // handleSyncSingle 同步指定的单笔订单。
  handleSyncSingle: (orderId: string) => Promise<void>;
  // handleDelete 删除指定订单并处理分页回退。
  handleDelete: (orderId: string) => Promise<void>;
  // closeDetailModal 关闭订单详情弹窗。
  closeDetailModal: () => void;
  // closeEditModal 关闭订单编辑弹窗。
  closeEditModal: () => void;
  // closeShipModal 关闭订单发货弹窗并清理结果。
  closeShipModal: () => void;
}

// orderErrorMessage 将未知异常转换为稳定的订单动作提示。
const orderErrorMessage = (error: unknown, fallback: string): string => error instanceof Error ? error.message : fallback;

// accountDisplayName 生成改挂确认中使用的账号展示名。
const accountDisplayName = (account: AccountDetail): string => account.remark || account.nickname || account.username || account.id;

// useOrderActions 集中管理订单同步、发货、编辑、删除和弹窗生命周期。
export const useOrderActions = ({ orders, accounts, page, accountFilter, filter, searchText = '', setPage, loadOrders }: OrderActionsOptions): OrderActionsState => {
  // showDetailModal 表示订单详情弹窗是否打开。
  const [showDetailModal, setShowDetailModal] = useState(false);
  // selectedOrder 保存当前查看详情的订单。
  const [selectedOrder, setSelectedOrder] = useState<Order | null>(null);
  // showEditModal 表示订单编辑弹窗是否打开。
  const [showEditModal, setShowEditModal] = useState(false);
  // editingOrder 保存当前编辑中的订单草稿。
  const [editingOrder, setEditingOrder] = useState<Partial<Order> | null>(null);
  // showShipModal 表示订单发货弹窗是否打开。
  const [showShipModal, setShowShipModal] = useState(false);
  // shipOrderId 保存当前待发货订单号。
  const [shipOrderId, setShipOrderId] = useState('');
  // shipLoading 表示发货请求是否正在执行。
  const [shipLoading, setShipLoading] = useState(false);
  // shipResult 保存最近一次发货操作结果。
  const [shipResult, setShipResult] = useState<OrderShipResult | null>(null);
  // showPriceModal 表示订单改价弹窗是否打开。
  const [showPriceModal, setShowPriceModal] = useState(false);
  // priceOrder 保存当前正在改价的订单。
  const [priceOrder, setPriceOrder] = useState<Order | null>(null);
  // priceDraft 保存改价输入框中的金额文本草稿。
  const [priceDraft, setPriceDraft] = useState('');
  // priceLoading 表示改价请求是否正在执行。
  const [priceLoading, setPriceLoading] = useState(false);
  // priceResult 保存最近一次改价操作结果。
  const [priceResult, setPriceResult] = useState<OrderPriceResult | null>(null);
  // syncingOrderId 保存当前正在单笔同步的订单号。
  const [syncingOrderId, setSyncingOrderId] = useState<string | null>(null);
  // deletingOrderId 保存当前正在删除的订单号。
  const [deletingOrderId, setDeletingOrderId] = useState<string | null>(null);
  // reviewGiftLoadingOrderId 保存当前正在补发评价赠品的订单号，防止同一订单重复提交。
  const [reviewGiftLoadingOrderId, setReviewGiftLoadingOrderId] = useState<string | null>(null);
  // reassignLoadingOrderId 保存当前正在改挂的订单号，防止同一订单重复提交。
  const [reassignLoadingOrderId, setReassignLoadingOrderId] = useState<string | null>(null);
  // syncGeneration 区分连续发起的批量刷新，旧任务完成后不得覆盖最新一次用户操作的列表和提示。
  const syncGeneration = useRef(0);
  // reviewGiftBusy 防止同一 Hook 在评价赠品补发未收束前重复提交。
  const reviewGiftBusy = useRef(false);
  // reassignBusy 防止同一 Hook 在改挂未收束前重复提交。
  const reassignBusy = useRef(false);

  // shipGeneration 绑定当前发货弹窗；关闭、换单或卸载会使旧结果失效，平台动作本身继续完成。
  const shipGeneration = useRef(0);
  // shipBusy 防止同一 Hook 在发货未收束前重复提交；弹窗切换不会取消外部发货。
  const shipBusy = useRef(false);
  // priceGeneration 绑定当前改价弹窗；关闭、换单或卸载使旧结果失效，已提交的平台改价不会被撤销。
  const priceGeneration = useRef(0);
  // priceBusy 防止同一 Hook 在改价未收束前重复提交，避免对平台发出第二次改价请求。
  const priceBusy = useRef(false);
  // mounted 防止外部发货完成后写入已卸载页面。
  const mounted = useRef(true);
  // deleteGeneration 隔离不同页面和连续删除请求的迟到结果。
  const deleteGeneration = useRef(0);

  useEffect(/* 挂载周期只控制本地展示，清理时不假装撤销已提交的发货。 */ () => {
    mounted.current = true;
    return /* 卸载使弹窗结果失效；在途动作仍由服务端负责完成。 */ () => {
      mounted.current = false;
      shipGeneration.current += 1;
      priceGeneration.current += 1;
    };
  }, []);

  useEffect(/* 当前查询条件拥有删除后的分页变化，切换时清除旧页面忙碌状态。 */ () => {
    setDeletingOrderId(null);
    return /* 离开本页使旧删除无法递减新页码、刷新旧列表或清理新请求。 */ () => { deleteGeneration.current += 1; };
  }, [accountFilter, filter, page, searchText]);

  // 筛选切换或卸载时使旧同步代次失效；后台任务继续执行，其晚到结果不能刷新旧列表或提示用户。
  useEffect(/* 同步结果归属于当前账号与状态筛选，cleanup 结束该筛选上下文的所有旧代次。 */ () => {
    return () => { syncGeneration.current += 1; }; // 清理当前筛选上下文，不创建新的后台同步任务。
  }, [accountFilter, filter]);

  // handleSync 同步当前筛选条件下的订单并刷新列表。
  const handleSync = useCallback(/* syncAction 执行当前筛选条件下的订单同步。 */ async () => {
		// generation 是本次批量同步的代次；仅仍为最新代次的结果允许更新界面。
		const generation = ++syncGeneration.current;
    try {
      // result 保存订单同步接口返回的结果说明。
      const result = await syncOrders(accountFilter || undefined, filter);
			if (generation !== syncGeneration.current) return;
      await loadOrders();
			if (generation !== syncGeneration.current) return;
      // message 依据结构化失败和恢复统计生成，避免旧后端成功文案掩盖未完成项。
      const message = formatOrderSyncResult(result);
      if (message) alert(message);
    } catch (/* error 表示订单同步请求异常。 */ error: unknown) {
			if (generation !== syncGeneration.current) return;
      if (error instanceof OrderRefreshStillRunningError) {
        // 后台任务仍在运行且已入库前序订单页：刷新列表展示已同步部分，并说明任务未被取消，不当作失败。
        await loadOrders();
        if (generation !== syncGeneration.current) return;
        alert(error.message);
        return;
      }
      console.error('同步订单失败:', error);
      alert(orderErrorMessage(error, '同步失败，请重试'));
    }
  }, [accountFilter, filter, loadOrders]);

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
      const response = await manualShipOrder([shipOrderId], mode);
      if (generation !== shipGeneration.current) return;
      // result 保存当前订单的发货结果行。
      const result = response.results?.[0];
      if (result?.success) {
        setShipResult({ success: true, message: result.message });
        void loadOrders();
      } else {
        setShipResult({ success: false, message: result?.message || '发货失败' });
      }
    } catch (/* error 表示订单发货请求异常。 */ error: unknown) {
      if (generation !== shipGeneration.current) return;
      setShipResult({ success: false, message: orderErrorMessage(error, '请求失败') });
    } finally {
      shipBusy.current = false;
      if (mounted.current) setShipLoading(false);
    }
  }, [loadOrders, shipOrderId]);

  // handleManualReviewGift 确认后补发评价赠品；平台未推送评价事件时由卖家人工确认触发。
  const handleManualReviewGift = useCallback(/* reviewGiftAction 确认并提交评价赠品补发。 */ async (orderId: string) => {
    if (reviewGiftBusy.current || !orderId) return;
    if (!window.confirm('确认买家已给出评价后补发赠品？请确认本账号已配置“评价后发送赠品”规则，且该订单尚未成功发过赠品。')) {
      return;
    }
    reviewGiftBusy.current = true;
    setReviewGiftLoadingOrderId(orderId);
    try {
      // result 保存评价赠品补发接口归一后的结果。
      const result = await manualReviewGiftOrder(orderId);
      if (!mounted.current) return;
      alert(result.message);
      void loadOrders();
    } catch (/* error 表示评价赠品补发请求异常。 */ error: unknown) {
      if (!mounted.current) return;
      alert(orderErrorMessage(error, '评价赠品补发失败，请重试'));
    } finally {
      reviewGiftBusy.current = false;
      if (mounted.current) setReviewGiftLoadingOrderId(null);
    }
  }, [loadOrders]);

  // handleReassign 确认后把错绑订单改挂到目标卖家账号；优先使用当前筛选账号。
  const handleReassign = useCallback(/* reassignAction 选择目标账号并提交改挂。 */ async (order: Order) => {
    if (reassignBusy.current || !order?.order_id) return;
    // targets 是除当前归属外的可选卖家账号。
    const targets = accounts.filter(/* account 是候选目标账号。 */ account => account.id !== order.cookie_id);
    if (targets.length === 0) {
      alert('没有可改挂的其他账号');
      return;
    }
    // preferred 优先使用上方筛选中的目标卖家账号。
    const preferred = targets.find(/* account 是与当前筛选匹配的目标。 */ account => account.id === accountFilter);
    // target 是最终确认的目标账号。
    let target = preferred || (targets.length === 1 ? targets[0] : null);
    if (!target) {
      // optionsText 列出可选账号供用户输入序号。
      const optionsText = targets.map(/* 当前回调生成序号选项。 */ (account, index) => `${index + 1}. ${accountDisplayName(account)}`).join('\n');
      // picked 是用户输入的序号文本。
      const picked = window.prompt(`该订单当前归属可能有误。请输入要改挂到的卖家账号序号：\n${optionsText}`);
      if (!picked) return;
      // index 是解析后的选项下标。
      const index = Number.parseInt(picked.trim(), 10) - 1;
      if (!Number.isFinite(index) || index < 0 || index >= targets.length) {
        alert('序号无效');
        return;
      }
      target = targets[index];
    }
    if (!window.confirm(`确认把订单改挂到「${accountDisplayName(target)}」？\n改挂只修正本地归属，不请求闲鱼。若此前已发卡，完整发货将被禁用。`)) {
      return;
    }
    reassignBusy.current = true;
    setReassignLoadingOrderId(order.order_id);
    try {
      // result 保存改挂接口归一后的结果。
      const result = await reassignOrder(order.order_id, target.id);
      if (!mounted.current) return;
      alert(result.message);
      void loadOrders();
    } catch (/* error 表示改挂请求异常。 */ error: unknown) {
      if (!mounted.current) return;
      alert(orderErrorMessage(error, '订单改挂失败，请重试'));
    } finally {
      reassignBusy.current = false;
      if (mounted.current) setReassignLoadingOrderId(null);
    }
  }, [accountFilter, accounts, loadOrders]);

  // handleAdjustPrice 打开指定订单的改价弹窗，草稿预填当前金额；换单会使上一弹窗的迟到结果失效。
  const handleAdjustPrice = useCallback(/* adjustPriceOpenAction 打开订单改价弹窗并预填当前金额。 */ (order: Order) => {
    priceGeneration.current += 1;
    setPriceOrder(order);
    setPriceDraft(order.amount);
    setPriceResult(null);
    setShowPriceModal(true);
  }, []);

  // executeAdjustPrice 校验草稿后提交改价；平台动作不可撤销，因此只允许单次在途，关闭弹窗只丢弃结果展示。
  const executeAdjustPrice = useCallback(/* adjustPriceAction 校验并提交订单改价。 */ async () => {
    if (priceBusy.current || !priceOrder) return;
    // parsed 是改价金额输入的校验结果，非法时不发起任何请求。
    const parsed = parseAdjustPriceInput(priceDraft);
    if (!parsed.ok) {
      setPriceResult({ success: false, message: parsed.message });
      return;
    }
    priceBusy.current = true;
    // generation 是提交时弹窗代次，只有同一弹窗可展示结果。
    const generation = priceGeneration.current;
    setPriceLoading(true);
    setPriceResult(null);
    try {
      // result 保存改价接口归一后的结果。
      const result = await adjustOrderPrice(priceOrder.order_id, parsed.price);
      if (generation !== priceGeneration.current) {
        // 弹窗已关闭或换单，平台改价已生效，仍刷新列表让金额与平台一致。
        if (mounted.current) void loadOrders();
        return;
      }
      setPriceResult({ success: true, message: result.message });
      void loadOrders();
    } catch (/* error 表示订单改价请求异常。 */ error: unknown) {
      if (generation !== priceGeneration.current) return;
      setPriceResult({ success: false, message: orderErrorMessage(error, '改价失败，请重试') });
    } finally {
      priceBusy.current = false;
      if (mounted.current) setPriceLoading(false);
    }
  }, [loadOrders, priceDraft, priceOrder]);

  // closePriceModal 关闭订单改价弹窗；使旧结果失效，不假装撤销已提交的改价。
  const closePriceModal = useCallback(/* closePriceAction 关闭订单改价弹窗。 */ () => {
    priceGeneration.current += 1;
    setShowPriceModal(false);
    setPriceResult(null);
  }, []);

  // handleViewDetail 打开指定订单的详情弹窗。
  const handleViewDetail = useCallback(/* detailAction 打开订单详情弹窗。 */ (order: Order) => {
    setSelectedOrder(order);
    setShowDetailModal(true);
  }, []);

  // handleEdit 打开指定订单的编辑弹窗并复制编辑草稿。
  const handleEdit = useCallback(/* editAction 打开订单编辑弹窗。 */ (order: Order) => {
    setEditingOrder({ ...order });
    setShowEditModal(true);
  }, []);

  // updateEditingOrder 使用函数式更新合并订单编辑草稿字段。
  const updateEditingOrder = useCallback(/* draftAction 合并订单编辑草稿字段。 */ (patch: Partial<Order>) => {
    setEditingOrder(/* currentDraft 当前订单编辑草稿。 */ current => current ? { ...current, ...patch } : current);
  }, []);

  // handleSaveEdit 保存当前订单编辑草稿并刷新列表。
  const handleSaveEdit = useCallback(/* saveEditAction 保存订单编辑草稿。 */ async () => {
    if (!editingOrder?.order_id) return;
    try {
      // updateData 保存映射到订单更新接口的字段。
      const updateData: Partial<Order> = {};
      if (editingOrder.status !== undefined) updateData.order_status = editingOrder.status;
      if (editingOrder.buyer_id !== undefined) updateData.buyer_id = editingOrder.buyer_id;
      if (editingOrder.amount !== undefined) updateData.amount = editingOrder.amount;
      if (editingOrder.receiver_name !== undefined) updateData.receiver_name = editingOrder.receiver_name;
      if (editingOrder.receiver_phone !== undefined) updateData.receiver_phone = editingOrder.receiver_phone;
      if (editingOrder.receiver_address !== undefined) updateData.receiver_address = editingOrder.receiver_address;
      if (editingOrder.item_id !== undefined) updateData.item_id = editingOrder.item_id;
      if (editingOrder.quantity !== undefined) updateData.quantity = editingOrder.quantity;
      if (editingOrder.item_title !== undefined) updateData.item_title = editingOrder.item_title;

      await updateOrder(editingOrder.order_id, updateData);
      setShowEditModal(false);
      setEditingOrder(null);
      await loadOrders();
    } catch (/* error 表示订单编辑请求异常。 */ error: unknown) {
      console.error('更新订单失败:', error);
      alert('更新失败，请重试');
    }
  }, [editingOrder, loadOrders]);

  // handleSyncSingle 同步指定的单笔订单并刷新列表。
  const handleSyncSingle = useCallback(/* singleSyncAction 执行单笔订单同步。 */ async (orderId: string) => {
    setSyncingOrderId(orderId);
    try {
      // result 保存单笔订单同步接口响应。
      const result = await syncSingleOrder(orderId);
      if (result.success) {
        await loadOrders();
      } else {
        alert(result.message || '同步失败');
      }
    } catch (/* error 表示单笔订单同步请求异常。 */ error: unknown) {
      console.error('同步订单失败:', error);
      alert(orderErrorMessage(error, '同步失败，请重试'));
    } finally {
      setSyncingOrderId(null);
    }
  }, [loadOrders]);

  // handleDelete 删除指定订单并在当前页为空时回退页码。
  const handleDelete = useCallback(/* deleteAction 删除订单并处理分页回退。 */ async (orderId: string) => {
    if (!confirm('确认删除该订单吗？删除后无法恢复。')) return;
    // generation 是当前页面本次删除的唯一代次，旧结果不能作用于新页面。
    const generation = ++deleteGeneration.current;
    setDeletingOrderId(orderId);
    try {
      await deleteOrder(orderId);
      if (generation !== deleteGeneration.current) return;
      if (orders.length === 1 && page > 1) {
        setPage(/* currentPage 当前订单页码。 */ current => Math.max(1, current - 1));
      } else {
        await loadOrders();
      }
    } catch (/* error 表示订单删除请求异常。 */ error: unknown) {
      if (generation !== deleteGeneration.current) return;
      console.error('删除订单失败:', error);
      alert(orderErrorMessage(error, '删除失败，请重试'));
      await loadOrders();
    } finally {
      if (generation === deleteGeneration.current) setDeletingOrderId(null);
    }
  }, [loadOrders, orders.length, page, setPage]);

  // closeDetailModal 关闭订单详情弹窗。
  const closeDetailModal = useCallback(/* closeDetailAction 关闭订单详情弹窗。 */ () => setShowDetailModal(false), []);
  // closeEditModal 关闭订单编辑弹窗。
  const closeEditModal = useCallback(/* closeEditAction 关闭订单编辑弹窗。 */ () => setShowEditModal(false), []);
  // closeShipModal 关闭订单发货弹窗并清理结果。
  const closeShipModal = useCallback(/* closeShipAction 关闭订单发货弹窗。 */ () => {
    shipGeneration.current += 1;
    setShowShipModal(false);
    setShipResult(null);
  }, []);

  return {
    showDetailModal,
    selectedOrder,
    showEditModal,
    editingOrder,
    showShipModal,
    shipOrderId,
    shipLoading,
    shipResult,
    showPriceModal,
    priceOrder,
    priceDraft,
    priceLoading,
    priceResult,
    syncingOrderId,
    deletingOrderId,
    reviewGiftLoadingOrderId,
    reassignLoadingOrderId,
    handleSync,
    handleShip,
    executeShip,
    handleManualReviewGift,
    handleReassign,
    handleAdjustPrice,
    setPriceDraft,
    executeAdjustPrice,
    closePriceModal,
    handleViewDetail,
    handleEdit,
    handleSaveEdit,
    updateEditingOrder,
    handleSyncSingle,
    handleDelete,
    closeDetailModal,
    closeEditModal,
    closeShipModal,
  };
};

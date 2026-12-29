// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen,waitFor } from '@testing-library/react';
import React from 'react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import type { Order } from '../api';

// orderListMocks 保存订单页面测试使用的 Hook、API 和子组件替身。
const orderListMocks = vi.hoisted(/* orderListMockFactory 创建订单页面共享替身。 */ () => ({
  orders: [] as Order[],
  setFilter: vi.fn(),
  setAccountFilter: vi.fn(),
  setSearchText: vi.fn(),
  setPage: vi.fn(),
  loadOrders: vi.fn(),
  syncOrders: vi.fn(),
  syncSingleOrder: vi.fn(),
  manualShipOrder: vi.fn(),
  updateOrder: vi.fn(),
  deleteOrder: vi.fn(),
  getOrderDeliveredCards: vi.fn(),
  adjustOrderPrice: vi.fn(),
}));

vi.mock('../hooks', /* ordersHooksMockFactory 提供订单查询与导入 Hook 替身。 */ () => ({
  useOrderQuery: /* useOrderQueryMock 返回订单页面固定查询状态。 */ () => ({
    orders: orderListMocks.orders,
    accounts: [{ id: 'account-1', enabled: true, auto_confirm: false, nickname: 'Alpha', remark: '主账号' }],
    filter: 'all',
    setFilter: orderListMocks.setFilter,
    accountFilter: '',
    setAccountFilter: orderListMocks.setAccountFilter,
    searchText: '',
    setSearchText: orderListMocks.setSearchText,
    page: 2,
    setPage: orderListMocks.setPage,
    totalPages: 3,
    loading: false,
    loadOrders: orderListMocks.loadOrders,
    accountName: /* accountNameMock 返回订单筛选账号名称。 */ () => '主账号 · account',
    accountNickname: /* accountNicknameMock 返回订单行账号名称。 */ () => '主账号',
    getItemNameById: /* itemNameMock 返回订单商品名称。 */ (_cookieId: string, _itemId: string, orderItemTitle?: string) => orderItemTitle || '测试商品',
  }),
}));

vi.mock('../api', /* ordersApiMockFactory 提供订单页面动作 API 替身。 */ () => ({
  syncOrders: orderListMocks.syncOrders,
  syncSingleOrder: orderListMocks.syncSingleOrder,
  manualShipOrder: orderListMocks.manualShipOrder,
  updateOrder: orderListMocks.updateOrder,
  deleteOrder: orderListMocks.deleteOrder,
  getOrderDeliveredCards: orderListMocks.getOrderDeliveredCards,
  adjustOrderPrice: orderListMocks.adjustOrderPrice,
  // 归属复核区块读取确认；页面测试只需“没有确认”。
  getOrderOwnershipApproval: vi.fn().mockResolvedValue(null),
  approveOrderOwnership: vi.fn(),
  revokeOrderOwnership: vi.fn(),
  sendOrderReviewGift: vi.fn(),
}));

vi.mock('../components/OrderFilterBar', /* filterBarMockFactory 提供订单筛选栏替身。 */ () => {
  // OrderFilterBarMock 暴露筛选栏的状态切换和输入事件。
  const OrderFilterBarMock: React.FC<any> = (props /* props 表示筛选栏状态和事件回调。 */) => (
    <div data-testid="order-filter-bar">
      <button onClick={/* filterAction 切换待发货筛选。 */ () => props.onFilterChange('pending_ship')}>待发货筛选</button>
      <select aria-label="按账号筛选订单" value={props.accountFilter} onChange={/* accountAction 切换账号筛选。 */ event => props.onAccountFilterChange(event.target.value)}>
        <option value="">全部账号</option>
        <option value="account-1">主账号</option>
      </select>
      <input placeholder="搜索订单号/商品/买家..." value={props.searchText} onChange={/* searchAction 修改订单搜索词。 */ event => props.onSearchChange(event.target.value)} />
    </div>
  );
  return { OrderFilterBar: OrderFilterBarMock };
});

vi.mock('../components/OrderImportModal', /* importModalMockFactory 提供订单导入弹窗替身。 */ () => ({
  OrderImportModal: /* OrderImportModalMock 表示订单导入弹窗替身。 */ (props: any) => props.showImportModal ? <div data-testid="import-modal">订单导入弹窗</div> : null,
}));

import OrderList from './OrderList';
import { OwnershipReviewSection } from '../components/OwnershipReviewSection';
import { ReviewGiftSection } from '../components/ReviewGiftSection';

// orderFixture 表示订单页面测试中的待发货订单。
const orderFixture: Order = {
  id: 'row-1',
  order_id: 'order-1',
  cookie_id: 'account-1',
  item_id: 'item-1',
  item_title: '测试商品',
  item_image: '',
  item_price: '10.00',
  buyer_id: 'buyer-1',
  quantity: 2,
  amount: '20.00',
  status: 'pending_ship',
  receiver_name: '收货人',
  receiver_phone: '13800000000',
  receiver_address: '测试地址',
  created_at: '2026-08-15T10:00:00Z',
};

describe('OrderList 页面组合行为', /* 当前回调验证订单筛选、编辑、发货、同步、删除和分页流程。 */ () => {
  beforeEach(/* 当前回调重置订单页面 API、Hook 状态和浏览器提示替身。 */ () => {
    vi.clearAllMocks();
    orderListMocks.orders = [orderFixture];
    orderListMocks.loadOrders.mockResolvedValue(undefined);
    orderListMocks.syncOrders.mockResolvedValue({ success: true, message: '同步完成' });
    orderListMocks.syncSingleOrder.mockResolvedValue({ success: true, message: '订单已同步' });
    orderListMocks.manualShipOrder.mockResolvedValue({ results: [{ success: true, message: '发货成功' }] });
    orderListMocks.updateOrder.mockResolvedValue({ success: true });
    orderListMocks.deleteOrder.mockResolvedValue({ success: true });
    orderListMocks.getOrderDeliveredCards.mockResolvedValue([]);
    orderListMocks.adjustOrderPrice.mockResolvedValue({ orderId: 'order-1', amount: '8.80', status: 'succeeded', message: '已修改订单价格为 ¥8.80' });
    vi.spyOn(window, 'alert').mockImplementation(/* alertImplementation 屏蔽订单页面提示。 */ () => undefined);
    vi.spyOn(window, 'confirm').mockReturnValue(true);
  });

  afterEach(/* 当前回调清理订单页面 DOM 和浏览器提示替身。 */ () => {
    cleanup();
    vi.restoreAllMocks();
  });

  test('筛选栏和同步保留，人工插入订单入口已移除', /* 当前回调验证订单页面顶部操作组合边界。 */ async () => {
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByText('待发货筛选'));
    expect(orderListMocks.setFilter).toHaveBeenCalledWith('pending_ship');
    expect(orderListMocks.setPage).toHaveBeenCalledWith(1);
    expect(orderListMocks.setSearchText).toHaveBeenCalledWith('');

    fireEvent.change(screen.getByLabelText('按账号筛选订单'), { target: { value: 'account-1' } });
    expect(orderListMocks.setAccountFilter).toHaveBeenCalledWith('account-1');
    fireEvent.change(screen.getByPlaceholderText('搜索订单号/商品/买家...'), { target: { value: 'order-1' } });
    expect(orderListMocks.setSearchText).toHaveBeenCalledWith('order-1');

    fireEvent.click(screen.getByText('一键同步订单'));
    await waitFor(/* syncAssertion 等待订单同步 API 完成。 */ () => expect(orderListMocks.syncOrders).toHaveBeenCalledWith(undefined, 'all'));
    expect(orderListMocks.loadOrders).toHaveBeenCalled();
    expect(window.alert).toHaveBeenCalledWith('同步完成');

    expect(screen.queryByText('插入订单')).toBeNull();
  });

  test('订单详情和编辑保存保持字段映射', /* 当前回调验证订单详情展示和编辑提交边界。 */ async () => {
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByTitle('查看详情'));
    expect(screen.getByText('订单详情')).toBeTruthy();
    // 打开详情时按订单号读取自动发货的卡密，并在没有记录时给出升级前订单的说明。
    await waitFor(/* 等待已发卡密区块加载完成。 */ () => expect(screen.getByText(/暂无自动发货卡密记录/)).toBeTruthy());
    expect(orderListMocks.getOrderDeliveredCards.mock.calls[0][0]).toBe('order-1');
    fireEvent.click(screen.getByText('关闭'));
    expect(screen.queryByText('订单详情')).toBeNull();

    fireEvent.click(screen.getByTitle('编辑订单'));
    fireEvent.change(screen.getByDisplayValue('buyer-1'), { target: { value: 'buyer-2' } });
    fireEvent.change(screen.getByDisplayValue('20.00'), { target: { value: '30.00' } });
    fireEvent.click(screen.getByText('保存更改'));
    await waitFor(/* updateAssertion 等待订单编辑 API 完成。 */ () => expect(orderListMocks.updateOrder).toHaveBeenCalled());
    expect(orderListMocks.updateOrder).toHaveBeenCalledWith('order-1', { buyer_id: 'buyer-2', amount: '30.00' });
    expect(orderListMocks.loadOrders).toHaveBeenCalled();
  });

  test('单笔同步只在平台明确标注交易成功有退款时提示核对', /* 分别验证普通完成和带退款提示的同步结果。 */ async () => {
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    orderListMocks.syncSingleOrder.mockResolvedValueOnce({ success: true, order: { order_status: 'completed' } });
    fireEvent.click(screen.getByTitle('同步订单'));
    await waitFor(/* 等待普通订单刷新列表后再核对提示。 */ () => expect(orderListMocks.loadOrders).toHaveBeenCalledTimes(1));
    expect(window.alert).not.toHaveBeenCalled();

    orderListMocks.syncSingleOrder.mockResolvedValueOnce({ success: true, order: { order_status: 'completed', completed_with_refund: true } });
    fireEvent.click(screen.getByTitle('同步订单'));
    await waitFor(/* 有退款的已完成订单应明确提示，避免误解为整单取消。 */ () => expect(window.alert).toHaveBeenCalledWith(expect.stringContaining('交易成功，有退款')));
    expect(orderListMocks.loadOrders).toHaveBeenCalledTimes(2);
  });

  test('发货、单笔同步和删除操作分别调用对应 API', /* 当前回调验证订单行动作和结果收束。 */ async () => {
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByText('立即发货'));
    expect(screen.getByText('请选择发货方式：')).toBeTruthy();
    fireEvent.click(screen.getByText('仅修改闲鱼发货状态'));
    await waitFor(/* shipAssertion 等待订单发货 API 完成。 */ () => expect(orderListMocks.manualShipOrder).toHaveBeenCalledWith(['order-1'], 'status_only'));
    expect(screen.getByText('✓ 发货成功')).toBeTruthy();
    expect(orderListMocks.loadOrders).toHaveBeenCalled();

    fireEvent.click(screen.getByTitle('同步订单'));
    await waitFor(/* singleSyncAssertion 等待单笔订单同步 API 完成。 */ () => expect(orderListMocks.syncSingleOrder).toHaveBeenCalledWith('order-1'));
    expect(orderListMocks.loadOrders).toHaveBeenCalledTimes(2);

    fireEvent.click(screen.getByTitle('删除订单'));
    await waitFor(/* deleteAssertion 等待订单删除 API 完成。 */ () => expect(orderListMocks.deleteOrder).toHaveBeenCalledWith('order-1'));
    expect(orderListMocks.loadOrders).toHaveBeenCalledTimes(2);
    expect(orderListMocks.setPage).toHaveBeenCalledWith(expect.any(Function));
  });

  test('分页按钮使用函数式更新并遵守边界状态', /* 当前回调验证订单分页控件的可操作边界。 */ () => {
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByRole('button', { name: '上一页' }));
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    expect(orderListMocks.setPage).toHaveBeenCalledWith(expect.any(Function));
    // pageUpdaters 保存页面翻页使用的函数式更新回调。
    const pageUpdaters = orderListMocks.setPage.mock.calls.filter(/* pageUpdaterCall 筛选分页函数式更新调用。 */ call => typeof call[0] === 'function');
    expect(pageUpdaters).toHaveLength(2);
    expect(pageUpdaters[0][0](2)).toBe(1);
    expect(pageUpdaters[1][0](2)).toBe(3);
  });
  test('仅未付款订单显示改价入口，提交后展示结果并刷新列表', /* 验证改价入口门禁、弹窗预填、提交和成功态。 */ async () => {
    // 待发货订单不应出现改价入口。
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    expect(screen.queryByTitle('修改未付款订单价格')).toBeNull();
    cleanup();

    orderListMocks.orders = [{ ...orderFixture, status: 'processing' }];
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByTitle('修改未付款订单价格'));
    // input 是改价金额输入框，应预填订单当前金额。
    const input = screen.getByLabelText('改价后的订单总价（元）') as HTMLInputElement;
    expect(input.value).toBe('20.00');

    fireEvent.change(input, { target: { value: '8.8' } });
    fireEvent.click(screen.getByText('确认改价'));
    await waitFor(/* priceAssertion 等待改价 API 完成。 */ () => expect(orderListMocks.adjustOrderPrice).toHaveBeenCalledWith('order-1', '8.8'));
    expect(await screen.findByText(/已修改订单价格为 ¥8.80/)).toBeTruthy();
    expect(orderListMocks.loadOrders).toHaveBeenCalled();
    // 成功后不再提供第二次提交按钮，避免重复改价。
    expect(screen.queryByText('确认改价')).toBeNull();
    fireEvent.click(screen.getByText('完成'));
    expect(screen.queryByText('修改订单价格')).toBeNull();
  });

  test('改价输入非法或接口失败时展示原因且可重新提交', /* 验证失败态不关闭弹窗。 */ async () => {
    orderListMocks.orders = [{ ...orderFixture, status: 'processing', amount: '' }];
    orderListMocks.adjustOrderPrice.mockRejectedValueOnce(new Error('订单改价失败: 订单已付款'));
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByTitle('修改未付款订单价格'));
    expect(screen.getByText('当前金额: 待获取')).toBeTruthy();

    fireEvent.click(screen.getByText('确认改价'));
    expect(await screen.findByText(/请输入改价后的订单金额/)).toBeTruthy();
    expect(orderListMocks.adjustOrderPrice).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('改价后的订单总价（元）'), { target: { value: '5' } });
    fireEvent.click(screen.getByText('确认改价'));
    expect(await screen.findByText(/订单改价失败: 订单已付款/)).toBeTruthy();
    expect(orderListMocks.loadOrders).not.toHaveBeenCalled();
    // 失败后仍可再次提交。
    fireEvent.click(screen.getByText('确认改价'));
    await waitFor(/* retryAssertion 等待第二次提交成功。 */ () => expect(orderListMocks.adjustOrderPrice).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByLabelText('关闭改价弹窗'));
    expect(screen.queryByText('修改订单价格')).toBeNull();
  });

  test('只有已完成或已发货订单的详情显示补发评价赠品入口', /* 验证补发入口按订单状态显示。 */ async () => {
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByTitle('查看详情'));
    expect(screen.queryByText('补发评价赠品')).toBeNull();
    cleanup();

    orderListMocks.orders = [{ ...orderFixture, status: 'completed' }];
    render(<OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />);
    fireEvent.click(screen.getByTitle('查看详情'));
    expect(await screen.findByRole('button', { name: '补发评价赠品' })).toBeTruthy();
  });
});

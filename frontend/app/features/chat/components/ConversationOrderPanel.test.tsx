// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ChatSession, ConversationOrder } from '../models';
import ConversationOrderPanel from './ConversationOrderPanel';
import RefundRequestNotice from './RefundRequestNotice';

afterEach(/* 每个场景后移除已渲染组件。 */ () => cleanup());

// session 是带商品的当前会话。
const session: ChatSession = { account_id: 'acc', chat_id: 'chat', peer_user_id: 'buyer', peer_name: '买家', item_id: '99', item_title: '会话商品', last_message: '', last_message_at: 0, unread_count: 0 };

/** makeOrder 构造带默认空字段的订单。 */
const makeOrder = (patch: Partial<ConversationOrder>): ConversationOrder => ({
  order_id: 'o1', match: 'chat', order_status: 'shipped', amount: '4.40', quantity: '5', spec_name: '版本', spec_value: '月卡', item_id: '99', item_title: '会话商品',
  item_image: '', item_price: '0.88', chat_id: 'chat', created_at: '', paid_at: '', shipped_at: '', receiver_name: '张三', receiver_phone: '13800001234',
  receiver_address: '某路 1 号', receiver_city: '杭州', api_delivered: false, refund_api_configured: false, api_card_groups: 0, refund_configured_groups: 0, refund_checks: [], ...patch,
});

describe('ConversationOrderPanel', /* 验证商品卡、订单摘要、详情展开与多笔切换。 */ () => {
  test('商品标价与实付分开展示，电话和地址默认收起', /* 验证摘要和隐私收起。 */ () => {
    render(<ConversationOrderPanel session={session} data={{ item: { item_id: '99', title: '本地商品', image: '', price: '0.88' }, orders: [makeOrder({})] }} loading={false} error="" selectedOrderID="o1" onSelectOrder={vi.fn()} />);
    expect(screen.getByTitle('商品标价').textContent).toBe('¥0.88');
    expect(screen.getByText('¥4.40')).toBeTruthy();
    expect(screen.getByText('5 份')).toBeTruthy();
    expect(screen.getByText('规格 版本：月卡')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /订单详情/ }));
    expect(screen.getByText('138****1234')).toBeTruthy();
    expect(screen.queryByText('杭州 某路 1 号')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '显示电话和地址' }));
    expect(screen.getByText('13800001234')).toBeTruthy();
    expect(screen.getByText('杭州 某路 1 号')).toBeTruthy();
  });

  test('缺数据显示待同步与未知，多笔订单可切换且不合并金额', /* 验证缺失提示与切换。 */ () => {
    // onSelectOrder 记录用户切换的订单。
    const onSelectOrder = vi.fn();
    render(<ConversationOrderPanel session={session} data={{ orders: [makeOrder({ order_id: 'a', amount: '', quantity: '', order_status: 'unknown' }), makeOrder({ order_id: 'b', amount: '9.90', match: 'buyer' })] }} loading={false} error="" selectedOrderID="a" onSelectOrder={onSelectOrder} />);
    expect(screen.getByText('未知')).toBeTruthy();
    expect(screen.getAllByText('待同步').length).toBeGreaterThan(0);
    // tabs 是订单切换按钮。
    const tabs = screen.getAllByRole('tab');
    expect(tabs).toHaveLength(2);
    expect(tabs[1].textContent).toContain('¥9.90');
    fireEvent.click(tabs[1]);
    expect(onSelectOrder).toHaveBeenCalledWith('b');
  });

  test('没有订单时明确提示待同步，读取失败显示错误', /* 验证空状态与错误。 */ () => {
    // view 是空订单渲染结果。
    const view = render(<ConversationOrderPanel session={session} data={{ orders: [] }} loading={false} error="" selectedOrderID="" onSelectOrder={vi.fn()} />);
    expect(screen.getByText(/本地暂无该买家的订单/)).toBeTruthy();
    view.rerender(<ConversationOrderPanel session={session} data={null} loading={false} error="网络错误" selectedOrderID="" onSelectOrder={vi.fn()} />);
    expect(screen.getByText('订单读取失败：网络错误')).toBeTruthy();
  });
});

describe('RefundRequestNotice', /* 验证退款申请的醒目展示与跳转按钮。 */ () => {
  test('只有退款 API 明确可退时显示去鱼小铺退货按钮', /* 验证按钮门槛与地址。 */ () => {
    // refundable 是可退订单。
    const refundable = makeOrder({ order_id: '4410', api_delivered: true, refund_api_configured: true, api_card_groups: 1, refund_configured_groups: 1, refund_checks: [{ card_id: 1, event_key: '', status: 'refundable', message: '卡密未使用', message_status: 'sent', http_status: 200, error_reason: '', attempts: 1, updated_at: 0 }] });
    // view 是可退场景渲染结果。
    const view = render(<RefundRequestNotice content="[我发起了退款申请]" time="12/21 11:34" orders={[refundable]} />);
    expect(screen.getByText(/订单 4410.*退款 API：可以退款/)).toBeTruthy();
    expect(screen.getByText('接口说明：卡密未使用')).toBeTruthy();
    expect(screen.getByText('已回复买家')).toBeTruthy();
    expect(screen.getByRole('link', { name: /去鱼小铺退货/ }).getAttribute('href')).toBe('https://seller.goofish.com/?site=COMMONPRO&spm=a21107h.42826273.0.0#/seller-trade/order-manage/order-detail?orderId=4410');
    // failed 是回调失败订单，结论未知时不显示按钮。
    const failed = makeOrder({ order_id: '4411', api_delivered: true, refund_api_configured: true, api_card_groups: 1, refund_configured_groups: 1, refund_checks: [{ card_id: 1, event_key: '', status: 'failed', message: '', message_status: '', http_status: 502, error_reason: 'http_status', attempts: 1, updated_at: 0 }] });
    view.rerender(<RefundRequestNotice content="[我发起了退款申请]" time="" orders={[failed]} />);
    expect(screen.getByText(/订单 4411.*退款 API：无法判断/)).toBeTruthy();
    expect(screen.getByText('失败原因：接口返回错误状态（HTTP 502）')).toBeTruthy();
    expect(screen.queryByRole('link', { name: /去鱼小铺退货/ })).toBeNull();
    // partial 是只有一组卡密配置了退款 API 的订单，接口可退也不能显示按钮。
    const partial = { ...refundable, order_id: '4412', api_card_groups: 2 };
    view.rerender(<RefundRequestNotice content="[我发起了退款申请]" time="" orders={[partial]} />);
    expect(screen.getByText(/订单 4412.*只能判断部分卡密/)).toBeTruthy();
    expect(screen.queryByRole('link', { name: /去鱼小铺退货/ })).toBeNull();
  });
});

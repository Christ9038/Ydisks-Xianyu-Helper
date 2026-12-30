// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { ChatSession, ConversationOrder } from '../models';
import ConversationHeader from './ConversationHeader';
import RefundRequestNotice from './RefundRequestNotice';

afterEach(/* 每个场景后移除已渲染组件。 */ () => cleanup());

// session 是带商品的当前会话。
const session: ChatSession = { account_id: 'acc', chat_id: 'chat', peer_user_id: 'buyer', peer_name: '买家', item_id: '99', item_title: '会话商品', account_role: 'seller', last_message: '', last_message_at: 0, unread_count: 0 };

/** makeOrder 构造带默认空字段的订单。 */
const makeOrder = (patch: Partial<ConversationOrder>): ConversationOrder => ({
  order_id: 'o1', match: 'chat', order_status: 'shipped', amount: '4.40', quantity: '5', spec_name: '版本', spec_value: '月卡', item_id: '99', item_title: '会话商品',
  item_image: '', item_price: '0.88', chat_id: 'chat', created_at: '', paid_at: '', shipped_at: '', receiver_name: '张三', receiver_phone: '13800001234',
  receiver_address: '某路 1 号', receiver_city: '杭州', api_delivered: false, refund_api_configured: false, api_card_groups: 0, refund_configured_groups: 0, refund_checks: [], ...patch,
});

describe('ConversationHeader', /* 验证商品卡、订单摘要、详情展开与多笔切换。 */ () => {
  test('商品标价与实付分开展示，电话和地址默认收起', /* 验证摘要和隐私收起。 */ () => {
    render(<ConversationHeader session={session} data={{ item: { item_id: '99', title: '本地商品', image: '', price: '0.88' }, orders: [makeOrder({})] }} loading={false} error="" selectedOrderID="o1" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.getByTitle('商品标价').textContent).toBe('¥0.88');
    expect(screen.getByText('¥4.40')).toBeTruthy();
    expect(screen.getByText('5 份')).toBeTruthy();
    expect(screen.queryByText('版本：月卡')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /订单详情/ }));
    expect(screen.getByText('版本：月卡')).toBeTruthy();
    expect(screen.getByText('138****1234')).toBeTruthy();
    expect(screen.queryByText('杭州 某路 1 号')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '显示电话和地址' }));
    expect(screen.getByText('13800001234')).toBeTruthy();
    expect(screen.getByText('杭州 某路 1 号')).toBeTruthy();
  });

  test('缺数据显示待同步与未知，多笔订单可切换且不合并金额', /* 验证缺失提示与切换。 */ () => {
    // onSelectOrder 记录用户切换的订单。
    const onSelectOrder = vi.fn();
    render(<ConversationHeader session={session} data={{ orders: [makeOrder({ order_id: 'a', amount: '', quantity: '', order_status: 'unknown' }), makeOrder({ order_id: 'b', amount: '9.90', match: 'buyer' })] }} loading={false} error="" selectedOrderID="a" onSelectOrder={onSelectOrder} peer={<span>对方</span>} />);
    expect(screen.getByText('未知')).toBeTruthy();
    expect(screen.getAllByText('待同步').length).toBeGreaterThan(0);
    expect(screen.getByTitle('共 2 笔订单')).toBeTruthy();
    expect(screen.queryAllByRole('tab')).toHaveLength(0);
    fireEvent.click(screen.getByRole('button', { name: /订单详情/ }));
    // tabs 是订单切换按钮。
    const tabs = screen.getAllByRole('tab');
    expect(tabs).toHaveLength(2);
    expect(tabs[1].textContent).toContain('¥9.90');
    fireEvent.click(tabs[1]);
    expect(onSelectOrder).toHaveBeenCalledWith('b');
  });

  test('只有卖家选中的待发货订单显示发货按钮，其余待发货订单可切换', /* 验证发货入口的显示条件。 */ () => {
    // onShipOrder、onSelectOrder 记录发货与切换动作。
    const onShipOrder = vi.fn(), onSelectOrder = vi.fn();
    // pending 是待发货订单；shipped 是同一买家的已发货订单。
    const pending = makeOrder({ order_id: 'p', order_status: 'pending_ship' }), shipped = makeOrder({ order_id: 's' });
    /** header 按选中订单、身份与是否注入发货入口构造头部。 */
    const header = (selected: string, role: ChatSession['account_role'], ship = true) => <ConversationHeader session={{ ...session, account_role: role }} data={{ orders: [shipped, pending] }} loading={false} error="" selectedOrderID={selected} onSelectOrder={onSelectOrder} onShipOrder={ship ? onShipOrder : undefined} peer={<span>对方</span>} />;
    // view 是选中待发货订单时的渲染结果。
    const view = render(header('p', 'seller'));
    fireEvent.click(screen.getByRole('button', { name: '立即发货' }));
    expect(onShipOrder).toHaveBeenCalledWith(pending);
    expect(screen.queryByText(/另有/)).toBeNull();
    view.rerender(header('s', 'seller'));
    expect(screen.queryByRole('button', { name: '立即发货' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '另有 1 笔待发货' }));
    expect(onSelectOrder).toHaveBeenCalledWith('p');
    view.rerender(header('p', 'buyer'));
    expect(screen.queryByText(/立即发货|另有/)).toBeNull();
    for (const /* selected 是未注入入口时分别选中的订单。 */ selected of ['p', 's']) {
      view.rerender(header(selected, 'seller', false));
      expect(screen.queryByText(/立即发货|另有/)).toBeNull();
    }
  });

  test('卖家没有订单时写暂无订单，读取失败显示错误', /* 验证空状态与错误。 */ () => {
    // view 是空订单渲染结果。
    const view = render(<ConversationHeader session={session} data={{ orders: [] }} loading={false} error="" selectedOrderID="" onSelectOrder={vi.fn()} peer={<span>对方</span>} note={<button type="button">备注</button>} />);
    expect(screen.getByText('暂无订单')).toBeTruthy();
    expect(screen.queryByText(/待同步/)).toBeNull();
    // card 是商品订单卡片，备注必须与它同属一个并排容器。
    const card = screen.getByRole('region', { name: '商品与订单' });
    expect(card.parentElement).toBe(screen.getByRole('button', { name: '备注' }).parentElement);
    view.rerender(<ConversationHeader session={session} data={null} loading error="" selectedOrderID="" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.getByText('正在读取订单')).toBeTruthy();
    view.rerender(<ConversationHeader session={session} data={null} loading={false} error="网络错误" selectedOrderID="" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.getByText('订单读取失败：网络错误')).toBeTruthy();
  });

  test('我方是买家时只显示商品，身份未知且没有订单时不提订单', /* 验证身份区分。 */ () => {
    // view 是买家身份渲染结果；即使残留订单数据也不得展示。
    const view = render(<ConversationHeader session={{ ...session, account_role: 'buyer' }} data={{ orders: [makeOrder({})] }} loading={false} error="网络错误" selectedOrderID="o1" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.getByText('会话商品')).toBeTruthy();
    expect(screen.queryByText(/订单|待同步|实付/)).toBeNull();
    view.rerender(<ConversationHeader session={{ ...session, account_role: 'unknown', item_title: '' }} data={{ orders: [] }} loading={false} error="" selectedOrderID="" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.getByText('商品 99')).toBeTruthy();
    expect(screen.queryByText(/订单|待同步/)).toBeNull();
    view.rerender(<ConversationHeader session={{ ...session, account_role: 'unknown' }} data={{ orders: [makeOrder({})] }} loading={false} error="" selectedOrderID="o1" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.getByRole('button', { name: /订单详情/ })).toBeTruthy();
    view.rerender(<ConversationHeader session={{ ...session, item_id: '' }} data={{ orders: [] }} loading={false} error="" selectedOrderID="" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.queryByRole('region', { name: '商品与订单' })).toBeNull();
    expect(screen.getByText('对方')).toBeTruthy();
  });

  test('切换会话后订单详情自动收起', /* 验证展开状态只属于原会话。 */ () => {
    // data 是两个会话共用的订单夹具。
    const data = { orders: [makeOrder({})] };
    // view 是可切换会话的渲染结果。
    const view = render(<ConversationHeader session={session} data={data} loading={false} error="" selectedOrderID="o1" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    fireEvent.click(screen.getByRole('button', { name: /订单详情/ }));
    expect(screen.getByText('订单号')).toBeTruthy();
    view.rerender(<ConversationHeader session={{ ...session, chat_id: 'other' }} data={data} loading={false} error="" selectedOrderID="o1" onSelectOrder={vi.fn()} peer={<span>对方</span>} />);
    expect(screen.queryByText('订单号')).toBeNull();
  });
});

describe('RefundRequestNotice', /* 验证退款申请的醒目展示与跳转按钮。 */ () => {
  test('只有退款 API 明确可退时显示去鱼小铺退货按钮', /* 验证按钮门槛与地址。 */ () => {
    // refundable 是可退订单。
    const refundable = makeOrder({ order_id: '4410', api_delivered: true, refund_api_configured: true, api_card_groups: 1, refund_configured_groups: 1, refund_checks: [{ card_id: 1, event_key: '', status: 'refundable', message: '卡密未使用', message_status: 'sent', http_status: 200, error_reason: '', attempts: 1, updated_at: 0 }] });
    // view 是可退场景渲染结果。
    const view = render(<RefundRequestNotice content="[我发起了退款申请]" time="12/21 11:34" orders={[refundable]} emptyText="" />);
    expect(screen.getByText(/订单 4410.*退款 API：可以退款/)).toBeTruthy();
    expect(screen.getByText('接口说明：卡密未使用')).toBeTruthy();
    expect(screen.getByText('已回复买家')).toBeTruthy();
    expect(screen.getByRole('link', { name: /去鱼小铺退货/ }).getAttribute('href')).toBe('https://seller.goofish.com/?site=COMMONPRO&spm=a21107h.42826273.0.0#/seller-trade/order-manage/order-detail?orderId=4410');
    // failed 是回调失败订单，结论未知时不显示按钮。
    const failed = makeOrder({ order_id: '4411', api_delivered: true, refund_api_configured: true, api_card_groups: 1, refund_configured_groups: 1, refund_checks: [{ card_id: 1, event_key: '', status: 'failed', message: '', message_status: '', http_status: 502, error_reason: 'http_status', attempts: 1, updated_at: 0 }] });
    view.rerender(<RefundRequestNotice content="[我发起了退款申请]" time="" orders={[failed]} emptyText="" />);
    expect(screen.getByText(/订单 4411.*退款 API：无法判断/)).toBeTruthy();
    expect(screen.getByText('失败原因：接口返回错误状态（HTTP 502）')).toBeTruthy();
    expect(screen.queryByRole('link', { name: /去鱼小铺退货/ })).toBeNull();
    // partial 是只有一组卡密配置了退款 API 的订单，接口可退也不能显示按钮。
    const partial = { ...refundable, order_id: '4412', api_card_groups: 2 };
    view.rerender(<RefundRequestNotice content="[我发起了退款申请]" time="" orders={[partial]} emptyText="" />);
    expect(screen.getByText(/订单 4412.*只能判断部分卡密/)).toBeTruthy();
    expect(screen.queryByRole('link', { name: /去鱼小铺退货/ })).toBeNull();
  });

  test('无法判断的订单也说明原因，找不到订单时单独提示', /* 验证非 API 发货、未配置、无订单与读取中四种情况。 */ () => {
    // view 是同时包含两笔无法判断订单的渲染结果。
    const view = render(<RefundRequestNotice content="[我发起了退款申请]" time="12/21 11:34" emptyText="未找到对应订单，无法判断能否退款" orders={[makeOrder({ order_id: '1' }), makeOrder({ order_id: '2', api_delivered: true, api_card_groups: 1 })]} />);
    expect(screen.getByText('[我发起了退款申请]')).toBeTruthy();
    expect(screen.getByText('订单 1：非 API 发货订单，无法判断能否退款')).toBeTruthy();
    expect(screen.getByText('订单 2：未配置退款 API，无法判断能否退款')).toBeTruthy();
    expect(screen.queryByText(/未找到对应订单/)).toBeNull();
    view.rerender(<RefundRequestNotice content="[我发起了退款申请]" time="" emptyText="未找到对应订单，无法判断能否退款" orders={[]} />);
    expect(screen.getByText('未找到对应订单，无法判断能否退款')).toBeTruthy();
    view.rerender(<RefundRequestNotice content="[我发起了退款申请]" time="" emptyText="" orders={[]} />);
    expect(screen.queryByText(/无法判断/)).toBeNull();
  });
});

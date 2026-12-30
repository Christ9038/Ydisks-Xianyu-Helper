// @vitest-environment jsdom
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { getConversationOrders } from './api';
import { publishChatConnectionState, publishChatSessionOrders } from './liveEvents';
import type { ChatSession, ConversationOrder, ConversationOrders } from './models';
import { REFUND_POLL_INTERVAL_MS, useConversationOrders } from './useConversationOrders';

vi.mock('./api', /* 会话订单用例只替换本地读取接口。 */ () => ({ getConversationOrders: vi.fn() }));

/** makeSession 构造指定账号和会话的聊天会话。 */
const makeSession = (accountID: string, chatID: string): ChatSession => ({
  account_id: accountID, chat_id: chatID, peer_user_id: 'buyer', peer_name: '买家', item_id: 'item', last_message: '', last_message_at: 0, unread_count: 0,
});

/** makeOrder 构造指定订单号的最小订单。 */
const makeOrder = (orderID: string): ConversationOrder => ({
  order_id: orderID, match: 'buyer', order_status: 'shipped', amount: '', quantity: '', spec_name: '', spec_value: '', item_id: '', item_title: '', item_image: '',
  item_price: '', chat_id: '', created_at: '', paid_at: '', shipped_at: '', receiver_name: '', receiver_phone: '', receiver_address: '', receiver_city: '',
  api_delivered: false, refund_api_configured: false, api_card_groups: 0, refund_configured_groups: 0, refund_checks: [],
});

beforeEach(/* 每个用例重置替身。 */ () => { vi.resetAllMocks(); });

afterEach(/* 卸载用例中的 Hook，避免残留订阅响应后续用例的实时事件。 */ () => { cleanup(); });

test('读取当前会话订单，默认选中第一笔并允许切换', /* 验证成功路径和多笔订单切换。 */ async () => {
  vi.mocked(getConversationOrders).mockResolvedValue({ orders: [makeOrder('a'), makeOrder('b')] });
  // hook 是被测实例。
  const hook = renderHook(/* 当前会话固定。 */ () => useConversationOrders(makeSession('acc', 'chat'), 0));
  await waitFor(/* 等待读取完成。 */ () => expect(hook.result.current.data?.orders.length).toBe(2));
  expect(getConversationOrders).toHaveBeenCalledWith('acc', { buyerId: 'buyer', chatId: 'chat', itemId: 'item' }, expect.objectContaining({ signal: expect.any(AbortSignal) }));
  expect(hook.result.current.selectedOrderID).toBe('a');
  act(/* 用户切到第二笔订单。 */ () => hook.result.current.selectOrder('b'));
  expect(hook.result.current.selectedOrderID).toBe('b');
  expect(hook.result.current.loading).toBe(false);
});

test('切换会话时旧响应不能覆盖新会话', /* 验证最新代际。 */ async () => {
  // resolvers 按请求顺序保存完成函数。
  const resolvers: Array<(value: ConversationOrders) => void> = [];
  vi.mocked(getConversationOrders).mockImplementation(/* 每次请求都由测试控制完成时机。 */ () => new Promise(/* resolve 是本次请求的完成函数。 */ resolve => { resolvers.push(resolve); }));
  // hook 是带可变会话的被测实例。
  const hook = renderHook(/* props 是当前会话。 */ ({ session }) => useConversationOrders(session, 0), { initialProps: { session: makeSession('acc', 'old') } });
  hook.rerender({ session: makeSession('acc', 'new') });
  await waitFor(/* 两次请求都已发出。 */ () => expect(resolvers.length).toBe(2));
  await act(/* 新会话先返回。 */ async () => { resolvers[1]({ orders: [makeOrder('new-order')] }); });
  await act(/* 旧会话迟到返回。 */ async () => { resolvers[0]({ orders: [makeOrder('old-order')] }); });
  expect(hook.result.current.data?.orders[0].order_id).toBe('new-order');
});

test('读取失败显示错误，刷新信号变化后重新读取并清除错误', /* 验证失败与刷新。 */ async () => {
  vi.mocked(getConversationOrders).mockRejectedValueOnce(new Error('网络错误')).mockResolvedValueOnce({ orders: [makeOrder('a')] });
  // hook 是带刷新信号的被测实例。
  const hook = renderHook(/* props 是刷新信号。 */ ({ refresh }) => useConversationOrders(makeSession('acc', 'chat'), refresh), { initialProps: { refresh: 0 } });
  await waitFor(/* 等待失败。 */ () => expect(hook.result.current.error).toBe('网络错误'));
  expect(hook.result.current.data).toBeNull();
  hook.rerender({ refresh: 1 });
  await waitFor(/* 等待重读成功。 */ () => expect(hook.result.current.data?.orders[0].order_id).toBe('a'));
  expect(hook.result.current.error).toBe('');
});

test('没有会话时不发请求', /* 验证空会话。 */ () => {
  // hook 是无会话实例。
  const hook = renderHook(/* 无会话。 */ () => useConversationOrders(undefined, 0));
  expect(getConversationOrders).not.toHaveBeenCalled();
  expect(hook.result.current.data).toBeNull();
  expect(hook.result.current.selectedOrderID).toBe('');
});

test('退款回调进行中时定时重读，结论到达后停止', /* 验证 pending 轮询。 */ async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    // pending、done 是回调进行中与已出结论的订单。
    const pending: ConversationOrder = { ...makeOrder('a'), api_delivered: true, refund_checks: [{ card_id: 1, event_key: '', status: 'pending', message: '', message_status: '', http_status: 0, error_reason: '', attempts: 1, updated_at: 1 }] };
    // done 是回调结束后的订单。
    const done: ConversationOrder = { ...pending, refund_checks: [{ ...pending.refund_checks[0], status: 'refundable' }] };
    vi.mocked(getConversationOrders).mockResolvedValueOnce({ orders: [pending] }).mockResolvedValue({ orders: [done] });
    // hook 是被测实例。
    const hook = renderHook(/* 当前会话固定。 */ () => useConversationOrders(makeSession('acc', 'chat'), 0));
    await waitFor(/* 等待首次读取。 */ () => expect(hook.result.current.data?.orders[0].refund_checks[0].status).toBe('pending'));
    await act(/* 推进到下一次重读。 */ async () => { await vi.advanceTimersByTimeAsync(REFUND_POLL_INTERVAL_MS + 10); });
    await waitFor(/* 等待重读出结论。 */ () => expect(hook.result.current.data?.orders[0].refund_checks[0].status).toBe('refundable'));
    await act(/* 结论到达后不再重读。 */ async () => { await vi.advanceTimersByTimeAsync(REFUND_POLL_INTERVAL_MS * 3); });
    expect(getConversationOrders).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
});

test('我方是买家时不读取订单，切回卖家会话后正常读取', /* 验证买家身份的请求门禁与切换。 */ async () => {
  vi.mocked(getConversationOrders).mockResolvedValue({ orders: [makeOrder('a')] });
  // hook 是可切换会话身份的被测实例。
  const hook = renderHook(/* props 是当前会话。 */ ({ session }) => useConversationOrders(session, 0), { initialProps: { session: { ...makeSession('acc', 'chat'), account_role: 'buyer' } as ChatSession } });
  expect(getConversationOrders).not.toHaveBeenCalled();
  expect(hook.result.current).toMatchObject({ data: null, loading: false, error: '', selectedOrderID: '' });
  hook.rerender({ session: { ...makeSession('acc', 'chat'), account_role: 'seller' } });
  await waitFor(/* 等待卖家会话读取完成。 */ () => expect(hook.result.current.selectedOrderID).toBe('a'));
  hook.rerender({ session: { ...makeSession('acc', 'chat'), account_role: 'buyer' } });
  expect(hook.result.current.data).toBeNull();
  expect(getConversationOrders).toHaveBeenCalledTimes(1);
});

test('reload 重新读取当前会话，切换会话后旧的重读结果不生效', /* 验证发货后的主动刷新与取消边界。 */ async () => {
  // resolvers 按请求顺序保存完成函数。
  const resolvers: Array<(value: ConversationOrders) => void> = [];
  vi.mocked(getConversationOrders).mockImplementation(/* 每次请求都由测试控制完成时机。 */ () => new Promise(/* resolve 是本次请求的完成函数。 */ resolve => { resolvers.push(resolve); }));
  // hook 是带可变会话的被测实例。
  const hook = renderHook(/* props 是当前会话。 */ ({ session }) => useConversationOrders(session, 0), { initialProps: { session: makeSession('acc', 'old') } });
  await act(/* 首次读取完成。 */ async () => { resolvers[0]({ orders: [makeOrder('a')] }); });
  act(/* 发货后主动重读。 */ () => hook.result.current.reload());
  expect(getConversationOrders).toHaveBeenCalledTimes(2);
  expect(hook.result.current.data?.orders[0].order_id).toBe('a');
  hook.rerender({ session: makeSession('acc', 'new') });
  await act(/* 新会话先返回，旧重读迟到。 */ async () => { resolvers[2]({ orders: [makeOrder('b')] }); resolvers[1]({ orders: [makeOrder('stale')] }); });
  expect(hook.result.current.data?.orders[0].order_id).toBe('b');
});

test('当前会话的订单变化事件和断线恢复会重读订单，其他会话的事件不会', /* 验证实时事件的会话隔离与断线补读。 */ async () => {
  vi.mocked(getConversationOrders).mockResolvedValue({ orders: [makeOrder('a')] });
  // hook 是当前会话的被测实例。
  const hook = renderHook(/* 当前会话固定。 */ () => useConversationOrders(makeSession('acc', 'chat'), 0));
  await waitFor(/* 等待首次读取完成。 */ () => expect(hook.result.current.data?.orders).toHaveLength(1));
  await act(/* 其他账号或会话的变化与普通在线状态都不应触发读取。 */ async () => {
    publishChatSessionOrders({ account_id: 'acc', chat_id: 'other' });
    publishChatSessionOrders({ account_id: 'other', chat_id: 'chat' });
    publishChatConnectionState('online');
  });
  expect(getConversationOrders).toHaveBeenCalledTimes(1);
  vi.mocked(getConversationOrders).mockResolvedValue({ orders: [{ ...makeOrder('a'), order_status: 'pending_ship' }] });
  await act(/* 买家在已打开的会话中付款。 */ async () => publishChatSessionOrders({ account_id: 'acc', chat_id: 'chat' }));
  await waitFor(/* 订单无需刷新页面即变为待发货。 */ () => expect(hook.result.current.data?.orders[0].order_status).toBe('pending_ship'));
  await act(/* 断线后恢复，补读一次可能漏收的变化。 */ async () => { publishChatConnectionState('offline'); publishChatConnectionState('online'); });
  await waitFor(/* 等待补读请求。 */ () => expect(getConversationOrders).toHaveBeenCalledTimes(3));
  hook.unmount();
  publishChatSessionOrders({ account_id: 'acc', chat_id: 'chat' });
  expect(getConversationOrders).toHaveBeenCalledTimes(3);
});

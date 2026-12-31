// @vitest-environment jsdom
import { act,cleanup,fireEvent,render,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,expect,test,vi } from 'vitest';
import type { OrderShipHostProps } from '../../../../shared/ui/orderShip';
import { getConversationOrders } from '../api';
import type { ChatSession,ConversationOrder } from '../models';
import Chat from './Chat';

// chatMocks 保存页面 Hook 当前返回的会话，供用例切换。
const chatMocks = vi.hoisted(/* 在模块替身之前创建可变会话容器。 */ () => ({ session: null as unknown }));

vi.mock('../api', /* 只替换会话订单读取。 */ () => ({ getConversationOrders: vi.fn() }));
vi.mock('../components/ChatMetadataFeature', /* 备注与发货无关。 */ () => ({ default: /* 空备注区。 */ () => null }));
vi.mock('../components/BrowserNotificationToggle', /* 浏览器通知与发货无关。 */ () => ({ default: /* 空开关。 */ () => null }));
vi.mock('../components/conversationHandoff', /* 人工接管与发货无关。 */ () => ({ ConversationHandoff: /* 空接管区。 */ () => null }));
vi.mock('../hooks', /* 页面 Hook 只提供渲染头部所需的状态，其余动作均为空操作。 */ () => ({
  useChat: /* 返回当前会话的最小页面状态。 */ () => {
    // session 是当前选中的会话。
    const session = chatMocks.session as ChatSession;
    // account 是会话所属的在线账号。
    const account = { id: session.account_id, nickname: '账号', runtime_state: 'online' };
    // state 是页面渲染需要的显式状态。
    const state: Record<string, unknown> = {
      accounts: [account], allAccounts: false, activeAccountID: account.id, activeChatID: session.chat_id, activeAccount: account, selectedSession: session,
      filteredSessions: [], messages: [], search: '', unreadOnly: false, draft: '', loading: false, messagesLoading: false, olderLoading: false, hasOlder: false,
      contactsLoading: false, hasMoreContacts: false, emojiOpen: false, sending: false, error: '', sendNotice: '', liveState: 'online', pendingImage: null,
      scrollRef: { current: null }, imageInputRef: { current: null }, showJumpToBottom: false, retryAvailable: false, deletingChatID: '', deleteError: '', xianyuEmojis: [],
      unreadForAccount: /* 没有未读。 */ () => 0, handoffCommands: { states: {}, pending: {}, errors: {} },
    };
    return new Proxy(state, { get: /* 未列出的字段都是与发货无关的动作。 */ (target, key) => (key in target ? target[key as string] : vi.fn()) });
  },
}));

/** makeSession 构造卖家会话。 */
const makeSession = (chatID: string): ChatSession => ({ account_id: 'acc', chat_id: chatID, peer_user_id: 'buyer', peer_name: '买家', item_id: '99', item_title: '会话商品', account_role: 'seller', last_message: '', last_message_at: 0, unread_count: 0 });

/** makeOrder 构造带默认空字段的订单。 */
const makeOrder = (patch: Partial<ConversationOrder>): ConversationOrder => ({
  order_id: 'shipped', match: 'chat', order_status: 'shipped', amount: '4.40', quantity: '1', spec_name: '', spec_value: '', item_id: '99', item_title: '会话商品', item_image: '', item_price: '',
  chat_id: 'chat', created_at: '', paid_at: '', shipped_at: '', receiver_name: '', receiver_phone: '', receiver_address: '', receiver_city: '', api_delivered: false, refund_api_configured: false,
  api_card_groups: 0, refund_configured_groups: 0, refund_checks: [], ...patch,
});

/** FakeHost 展示收到的目标，并把完成与关闭通知暴露为按钮。 */
const FakeHost = ({ target, onChanged, onClosed }: OrderShipHostProps) => (
  <div data-testid="ship-host">
    {[target.requestId, target.orderID, target.itemTitle, target.quantity, target.amount].join('|')}
    <button type="button" onClick={onChanged}>发货完成</button><button type="button" onClick={onClosed}>关闭弹窗</button>
  </div>
);

beforeEach(/* 每个用例从同一买家的一笔已发货与一笔另一商品的待发货订单开始。 */ () => {
  vi.resetAllMocks();
  chatMocks.session = makeSession('chat');
  vi.mocked(getConversationOrders).mockResolvedValue({ orders: [makeOrder({}), makeOrder({ order_id: 'pending', order_status: 'pending_ship', item_title: '另一件商品', amount: '9.90' })] });
});
afterEach(/* 移除页面。 */ () => cleanup());

test('切到待发货订单后发货，摘要取该订单商品，完成和关闭都重新读取', /* 验证页面接线。 */ async () => {
  render(<Chat orderShipHost={FakeHost} />);
  fireEvent.click(await screen.findByText('另有 1 笔待发货'));
  expect(screen.queryByTestId('ship-host')).toBeNull();
  fireEvent.click(screen.getByText('立即发货'));
  expect(screen.getByTestId('ship-host').textContent).toContain('1|pending|另一件商品|1 份|¥9.90');
  await act(/* 发货结果返回。 */ async () => { fireEvent.click(screen.getByText('发货完成')); });
  await waitFor(/* 完成后重新读取。 */ () => expect(getConversationOrders).toHaveBeenCalledTimes(2));
  await act(/* 用户关闭弹窗。 */ async () => { fireEvent.click(screen.getByText('关闭弹窗')); });
  await waitFor(/* 关闭后重新读取。 */ () => expect(getConversationOrders).toHaveBeenCalledTimes(3));
  fireEvent.click(screen.getByText('立即发货'));
  expect(screen.getByTestId('ship-host').textContent).toContain('2|pending|');
});

test('切换会话不卸载发货宿主', /* 验证在途发货保护不会随会话切换丢失。 */ async () => {
  // view 是聊天页渲染结果。
  const view = render(<Chat orderShipHost={FakeHost} />);
  fireEvent.click(await screen.findByText('另有 1 笔待发货'));
  fireEvent.click(screen.getByText('立即发货'));
  // host 是首次打开时的宿主节点。
  const host = screen.getByTestId('ship-host');
  chatMocks.session = makeSession('other');
  await act(/* 切换到另一会话。 */ async () => { view.rerender(<Chat orderShipHost={FakeHost} />); });
  expect(screen.getByTestId('ship-host')).toBe(host);
});

test('应用壳未注入发货弹窗时不显示入口', /* 验证缺省行为。 */ async () => {
  render(<Chat />);
  await screen.findByText('已发货');
  expect(screen.queryByText(/立即发货|笔待发货/)).toBeNull();
});

// @vitest-environment jsdom
import { expect,test } from 'vitest';
import type { ChatMessage,ChatSession } from './api';
import { collectChatReadReceipts,collectSiblingChatIDs,collectSiblingPeerIDs,collectSiblingPeerNames,filterChatSessions,formatClock,isChatAbortError,isCurrentChatRequest,isSiblingShopBuyerSession,markOutgoingMessagesReadByIncoming,mergeLiveMessage,mergeOlderMessages,messageTime,unreadBadgeClassName,unreadBadgeLabel } from './state';

// sessionFixture 是覆盖搜索、未读筛选和买卖角色展示的最小会话数据。
const sessionFixture: ChatSession[] = [
  { account_id: 'a1', chat_id: 'c1', peer_user_id: 'b1', peer_name: '张三', item_title: '测试商品', last_message: '你好', last_message_at: 1, unread_count: 2, account_role: 'seller' },
  { account_id: 'a1', chat_id: 'c2', peer_user_id: 'b2', peer_name: '李四', item_title: '另一个商品', last_message: '已发货', last_message_at: 2, unread_count: 0, account_role: 'buyer' },
  { account_id: 'a1', chat_id: 'c3', peer_user_id: 'b3', peer_name: '王五', item_title: '未知角色', last_message: '在吗', last_message_at: 3, unread_count: 0, account_role: 'unknown' },
  { account_id: 'a1', chat_id: 'c4', peer_user_id: 'b4', peer_name: '农场自动化', item_title: '互拍商品', last_message: '卡密', last_message_at: 4, unread_count: 1, account_role: 'buyer', role_source: 'sibling_account_item' },
  // 对端 ID 就是另一托管店、角色仍为 unknown 的历史脏行（对端展示名可能被写成外部卖家名）。
  { account_id: 'a1', chat_id: 'c5', peer_user_id: 'a2', peer_name: '专业网络服务员', item_title: '咸鱼双开', last_message: '[语音]', last_message_at: 5, unread_count: 1, account_role: 'unknown' },
  // 本店卖家侧互拍：对端是另一托管店，必须保留。
  { account_id: 'a1', chat_id: 'c6', peer_user_id: 'a2', peer_name: '农场自动化', item_title: '本店商品', last_message: '已拍下', last_message_at: 6, unread_count: 0, account_role: 'seller' },
  // 个人店卖家会话串到企业店的买家副本。
  { account_id: 'a1', chat_id: 'c7', peer_user_id: 'ext-1', peer_name: '原神牛B', item_title: '农场脚本', last_message: '在吗', last_message_at: 7, unread_count: 0, account_role: 'buyer' },
  // 个人店对外购买串到企业店：无角色徽章的 unknown 行。
  { account_id: 'a1', chat_id: 'c8', peer_user_id: '2218285697425', peer_name: '', item_title: 'Apple国行AI强制开启教程', last_message: '[我完成了评价]', last_message_at: 8, unread_count: 0, account_role: 'unknown' },
];

// messageFixture 是覆盖消息去重和实时替换的最小消息数据。
const messageFixture: ChatMessage = { id: 1, account_id: 'a1', chat_id: 'c1', message_key: 'm1', direction: 'incoming', sender_id: 'b1', sender_name: '张三', message_type: 'text', content: '旧消息', status: 'received', sent_at: 1 };

test('Chat 已读回执排除系统消息和平台内部消息',
  // 已读回执测试确保接口仅接收可确认的普通入站消息。
  () => {
    // messages 覆盖普通消息、系统通知、内部标记及出站消息。
    const messages: ChatMessage[] = [
      messageFixture,
      { ...messageFixture, id: 2, message_key: 'in-local', message_type: 'text' },
      { ...messageFixture, id: 3, message_key: 'system-1', message_type: 'system' },
      { ...messageFixture, id: 4, message_key: 'outgoing-1', direction: 'outgoing' },
    ];
    expect(collectChatReadReceipts(messages, 'c1')).toEqual([
      { messageId: 'm1', sessionId: 'c1', cid: 'c1@goofish', conversationType: 1 },
    ]);
  });

test('Chat 会话筛选保留本店卖家与对外购买，隐藏互拍买家侧',
  // 店铺内保留卖家与外部买家；同管理员另一店的互拍买家侧必须隐藏。
  () => {
    // siblingNames 模拟其他托管店昵称。
    const siblingNames = new Set(['农场自动化']);
    // siblingIDs 模拟其他托管店平台用户 ID。
    const siblingIDs = new Set(['a2']);
    // siblingChats 模拟个人店已有会话（卖家串号 c7 + 个人店对外购买 c8）。
    const siblingChats = new Set(['c7', 'c8']);
    expect(filterChatSessions(sessionFixture, '张三', false, siblingNames, siblingIDs, siblingChats)).toHaveLength(1);
    expect(filterChatSessions(sessionFixture, '', true, siblingNames, siblingIDs, siblingChats)).toEqual([sessionFixture[0]]);
    expect(filterChatSessions(sessionFixture, '', false, siblingNames, siblingIDs, siblingChats).map(/* session 取会话标识。 */ session => session.chat_id)).toEqual(['c1', 'c2', 'c3', 'c6']);
    expect(filterChatSessions(sessionFixture, '李四', false, siblingNames, siblingIDs, siblingChats)).toEqual([sessionFixture[1]]);
    expect(isSiblingShopBuyerSession(sessionFixture[3], siblingNames, siblingIDs, siblingChats)).toBe(true);
    expect(isSiblingShopBuyerSession(sessionFixture[4], siblingNames, siblingIDs, siblingChats)).toBe(true);
    expect(isSiblingShopBuyerSession(sessionFixture[5], siblingNames, siblingIDs, siblingChats)).toBe(false);
    expect(isSiblingShopBuyerSession(sessionFixture[6], siblingNames, siblingIDs, siblingChats)).toBe(true);
    expect(isSiblingShopBuyerSession(sessionFixture[7], siblingNames, siblingIDs, siblingChats)).toBe(true);
    expect(collectSiblingPeerNames([{ id: 'a1', nickname: '企业店' }, { id: 'a2', nickname: '农场自动化', remark: '个人店铺' }], 'a1')).toEqual(new Set(['农场自动化', '个人店铺']));
    expect(collectSiblingPeerIDs([{ id: 'a1' }, { id: 'a2' }], 'a1')).toEqual(new Set(['a2']));
    expect(collectSiblingChatIDs({ a2: [
      { account_id: 'a2', chat_id: 'c7', peer_user_id: 'ext-1', peer_name: '原神牛B', last_message: '', last_message_at: 1, unread_count: 0, account_role: 'seller' },
      { account_id: 'a2', chat_id: 'c8', peer_user_id: '2218285697425', peer_name: '', last_message: '', last_message_at: 1, unread_count: 0, account_role: 'buyer' },
    ] }, [{ id: 'a1' }, { id: 'a2' }], 'a1')).toEqual(new Set(['c7', 'c8']));
    expect(mergeOlderMessages([messageFixture], [{ ...messageFixture, id: 0, message_key: 'm0', content: '更早' }])).toHaveLength(2);
  });

test('Chat 实时消息替换同键记录并拒绝过期请求',
  // 请求边界测试验证实时回执不会产生重复消息，切换会话后的旧请求不能写入。
  () => {
    // controller 请求取消控制器。
    const controller = new AbortController();
    expect(mergeLiveMessage([messageFixture], { ...messageFixture, content: '新消息' })[0].content).toBe('新消息');
    expect(isCurrentChatRequest(3, 3, controller.signal)).toBe(true);
    expect(isCurrentChatRequest(2, 3, controller.signal)).toBe(false);
    controller.abort();
    expect(isCurrentChatRequest(3, 3, controller.signal)).toBe(false);
  });

test('Chat 后续入站消息确认此前已发送出站消息为已读',
  // 已读推导测试验证实时状态与数据库事务中的会话级确认语义一致。
  () => {
    // outgoing 是尚未收到已读回执的本地出站消息。
    const outgoing: ChatMessage = { ...messageFixture, direction: 'outgoing', status: 'sent', read_status: 0, read_at: 0, sent_at: 10, message_key: 'outgoing-1' };
    // incoming 是买家随后发来的普通消息。
    const incoming: ChatMessage = { ...messageFixture, direction: 'incoming', sent_at: 20, message_key: 'incoming-1' };
    // updated 保存后续入站消息确认后的出站消息状态。
    const updated = markOutgoingMessagesReadByIncoming([outgoing], incoming);
    expect(updated[0]).toMatchObject({ read_status: 2, read_at: 20 });
    // invalidTimestampIncoming 模拟平台未提供有效发送时间的入站消息。
    const invalidTimestampIncoming: ChatMessage = { ...incoming, sent_at: 0, message_key: 'incoming-without-time' };
    // unchanged 保存无法证明先后关系时保持原始已读状态的结果。
    const unchanged = markOutgoingMessagesReadByIncoming([outgoing], invalidTimestampIncoming);
    expect(unchanged).toEqual([outgoing]);
  });

test('Chat 状态工具覆盖追加消息、搜索字段和时间格式化',
  // 边界场景测试验证新消息追加、不同搜索字段和取消错误识别。
  () => {
    expect(filterChatSessions(sessionFixture, 'B2', false)).toEqual([sessionFixture[1]]);
    expect(filterChatSessions(sessionFixture, '已发货', false)).toEqual([sessionFixture[1]]);
    expect(filterChatSessions(sessionFixture, '不存在', false)).toEqual([]);
    // incoming 是没有出现在当前列表中的实时消息。
    const incoming = { ...messageFixture, message_key: 'm2', content: '新消息' };
    expect(mergeLiveMessage([messageFixture], incoming)).toEqual([messageFixture, incoming]);
    expect(isChatAbortError(new Error('请求已取消'))).toBe(true);
    expect(isChatAbortError(new Error('网络失败'))).toBe(false);
    expect(isChatAbortError('请求已取消')).toBe(false);
    expect(formatClock(0)).toBe('');
    expect(formatClock(Date.now())).toMatch(/^\d{2}:\d{2}$/);
    expect(formatClock(Date.now() - 86_400_000)).toMatch(/\d{2}\/\d{2}/);
    expect(messageTime(Date.now())).toMatch(/\d{2}\/\d{2}/);
  });

test('Chat 未读徽标为单数字保留正圆尺寸，多数字才横向扩展',
  // 未读徽标测试验证账号页签和会话列表共享的形状边界。
  () => {
    expect(unreadBadgeLabel(1)).toBe('1');
    expect(unreadBadgeLabel(99)).toBe('99');
    expect(unreadBadgeLabel(100)).toBe('99+');
    expect(unreadBadgeClassName(1)).toContain('rounded-full');
    expect(unreadBadgeClassName(1)).toContain(' w-5 ');
    expect(unreadBadgeClassName(12)).toContain('rounded-full');
    expect(unreadBadgeClassName(12)).toContain('min-w-5');
    expect(unreadBadgeClassName(12)).not.toContain(' w-5 ');
  });

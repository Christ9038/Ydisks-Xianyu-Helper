import type { ChatMessage,ChatSession } from './api';
import type { ChatReadReceipt } from './types';

/** 将未读数规范为徽标可展示的文本，超过两位数时统一显示 99+。 */
export const unreadBadgeLabel = (count: number): string => {
  // normalized 保存排除 NaN、负数与小数后的未读数量。
  const normalized = Number.isFinite(count) ? Math.max(0, Math.floor(count)) : 0;
  return normalized > 99 ? '99+' : String(normalized);
};

/** 根据未读文本长度返回稳定徽标尺寸，单数字必须为正圆，双数字及 99+ 才可横向扩展。 */
export const unreadBadgeClassName = (count: number): string => {
  // normalized 保存用于区分单数字与多数字徽标的规范未读数量。
  const normalized = Number.isFinite(count) ? Math.max(0, Math.floor(count)) : 0;
  return normalized < 10
    ? 'inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-red-500 text-[10px] font-bold leading-none text-white'
    : 'inline-flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-red-500 px-1.5 text-[10px] font-bold leading-none text-white';
};

/** 将可确认的普通入站消息转换为平台已读回执。 */
export const collectChatReadReceipts = (messages: ChatMessage[], chatID: string): ChatReadReceipt[] => messages
  .filter(/* currentMessage 只保留平台可接受的普通入站消息。 */ currentMessage => (
    currentMessage.direction === 'incoming'
    && currentMessage.message_type !== 'system'
    && !currentMessage.message_key.startsWith('in-')
  ))
  .map(/* currentMessage 为每条消息构造其所属会话的已读确认。 */ currentMessage => ({
    messageId: currentMessage.message_key,
    sessionId: chatID,
    cid: `${chatID}@goofish`,
    conversationType: 1,
  }));

/** 按搜索条件筛选会话列表。 */
export const filterChatSessions = (sessions: ChatSession[], search: string, unreadOnly: boolean): ChatSession[] => {
  // keyword 搜索关键词。
  const keyword = search.trim().toLowerCase();
  return sessions.filter(/* 当前回调处理集合中的单个元素。 */ session => {
    if (unreadOnly && session.unread_count <= 0) return false;
    if (!keyword) return true;
    return [session.peer_name, session.peer_user_id, session.item_title, session.last_message]
      .some(/* 当前回调处理集合中的单个元素。 */ value => (value || '').toLowerCase().includes(keyword));
  });
};

/** aggregateChatSessions 合并各授权账号的本地会话；相同聊天 ID 不跨账号去重，同时间以账号和会话标识稳定排序。 */
export const aggregateChatSessions = (sessionsByAccount: Record<string, ChatSession[]>): ChatSession[] =>
  Object.values(sessionsByAccount).flat().sort(/* left、right 是两个账号各自拥有的会话，不可只比较 chat_id。 */ (left, right) =>
    right.last_message_at - left.last_message_at || left.account_id.localeCompare(right.account_id) || right.chat_id.localeCompare(left.chat_id));

/** 合并历史消息并按消息键去重。 */
export const mergeOlderMessages = (current: ChatMessage[], older: ChatMessage[]): ChatMessage[] => {
  // keys keys，负责当前功能中的对应处理。
  const keys = new Set(current.map(/* 当前回调处理集合中的单个元素。 */ message => message.message_key));
  return [...older.filter(/* 当前回调处理集合中的单个元素。 */ message => !keys.has(message.message_key)), ...current];
};

/** 合并实时消息并替换同消息键的临时记录；hasOlder 表示还有更早历史未加载。 */
export const mergeLiveMessage = (current: ChatMessage[], incoming: ChatMessage, hasOlder = false): ChatMessage[] => {
  // index 当前索引。
  const index = current.findIndex(/* 当前回调处理用户交互或异步状态变化。 */ message => message.message_key === incoming.message_key);
  // later 是首条晚于迟到系统卡片的消息下标；断线后补推的旧卡片按平台时间插入，普通消息保持追加。
  const later = index < 0 && incoming.message_type === 'system' ? current.findIndex(/* message 是当前比较时间的消息。 */ message => message.sent_at > incoming.sent_at) : -1;
  // 早于首条消息的卡片留给历史分页带出；放到首位会改变翻页起点，使中间的消息被跳过。
  if (later === 0 && hasOlder) return current;
  if (later >= 0) return [...current.slice(0, later), incoming, ...current.slice(later)];
  if (index < 0) return [...current, incoming];
  return current.map(/* 当前回调处理集合中的单个元素。 */ (message, currentIndex) => currentIndex === index ? incoming : message);
};

/** 合并联系人分页结果，重复会话优先保留更晚时间；同时间时采用新响应以补全展示身份。 */
export const mergeChatSessions = (current: ChatSession[], incoming: ChatSession[]): ChatSession[] => {
  // sessions 保存按会话标识去重后的最新展示摘要。
  const sessions = new Map<string, ChatSession>();
  for (const /* session 表示来自既有列表或新分页响应的会话摘要。 */ session of [...current, ...incoming]) {
    // previous 保存同一会话在此前合并阶段保留的摘要。
    const previous = sessions.get(session.chat_id);
    if (!previous || session.last_message_at >= previous.last_message_at) sessions.set(session.chat_id, session);
  }
  return [...sessions.values()].sort(/* left 和 right 按稳定的会话排序键比较。 */ (left, right) => (
    right.last_message_at - left.last_message_at || right.chat_id.localeCompare(left.chat_id)
  ));
};

/** 用新的首页会话替换列表时保留正在打开的会话；该会话可能来自后续分页，丢失后页面会自动跳到另一位买家。 */
export const retainOpenSession = (previous: ChatSession[], next: ChatSession[], openChatID: string): ChatSession[] => {
  if (!openChatID || next.some(/* session 是新首页中的会话。 */ session => session.chat_id === openChatID)) return next;
  // open 是旧列表中正在打开的会话。
  const open = previous.find(/* session 是替换前的会话。 */ session => session.chat_id === openChatID);
  return open ? mergeChatSessions(next, [open]) : next;
};

/** 重连后把最新一页消息并入当前消息；两者没有重叠说明中间有缺口，返回 null 由调用方整页替换并重置分页。 */
export const mergeResyncedMessages = (current: ChatMessage[], latest: ChatMessage[]): ChatMessage[] | null => {
  if (latest.length === 0) return current;
  // known 是当前已展示消息的去重键。
  const known = new Set(current.map(/* message 是当前已展示消息。 */ message => message.message_key));
  if (!latest.some(/* message 是最新一页中的消息。 */ message => known.has(message.message_key))) return null;
  return latest.reduce(/* merged、message 是累积结果与待并入消息；不透传下标，避免被当成分页状态。 */ (merged, message) => mergeLiveMessage(merged, message), current).slice().sort(/* left、right 按发送时间升序排列；同时间保持原顺序。 */ (left, right) => left.sent_at - right.sent_at);
};

/** 对端普通入站消息到达时，把此前同会话的已发送出站消息同步为已读。 */
export const markOutgoingMessagesReadByIncoming = (current: ChatMessage[], incoming: ChatMessage): ChatMessage[] => {
  if (incoming.direction !== 'incoming' || incoming.message_type === 'system' || incoming.sent_at <= 0) return current;
  // readAt 保存平台提供的有效入站消息时间，避免用本机时钟对乱序消息做错误已读推断。
  const readAt = incoming.sent_at;
  return current.map(/* 当前回调把已被对端后续消息确认的出站消息更新为已读。 */ message => (
    message.chat_id === incoming.chat_id
    && message.direction === 'outgoing'
    && message.status === 'sent'
    && message.sent_at <= readAt
      ? { ...message, read_status: 2, read_at: readAt }
      : message
  ));
};

/** 判断 Chat 请求响应是否仍属于当前账号和会话。 */
export const isCurrentChatRequest = (currentSequence: number, requestSequence: number, signal: AbortSignal): boolean => (
  currentSequence === requestSequence && !signal.aborted
);

/** 判断错误是否来自请求主动取消。 */
export const isChatAbortError = (error: unknown): boolean => error instanceof Error && error.message === '请求已取消';

/** 将聊天时间戳格式化为列表时间。 */
export const formatClock = (value: number): string => {
  if (!value) return '';
  // date 日期。
  const date = new Date(value < 10_000_000_000 ? value * 1000 : value);
  // today 今天日期。
  const today = new Date();
  if (date.toDateString() === today.toDateString()) {
    return date.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
  }
  return date.toLocaleDateString('zh-CN', { month: '2-digit', day: '2-digit' });
};

/** 将聊天时间戳格式化为消息详情时间。 */
export const messageTime = (value: number): string => {
  // date 日期。
  const date = new Date(value < 10_000_000_000 ? value * 1000 : value);
  return date.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false });
};

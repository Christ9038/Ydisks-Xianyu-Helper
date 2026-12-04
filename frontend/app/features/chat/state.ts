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

/** 按搜索、未读和卖家侧视图筛选会话列表；sellerOnly 时只保留已确认的卖家侧会话。
 * 互拍买家侧在库里常为 unknown（生产路径几乎不写 buyer），因此不能只藏 buyer，否则开关无效。 */
export const filterChatSessions = (sessions: ChatSession[], search: string, unreadOnly: boolean, sellerOnly = false): ChatSession[] => {
  // keyword 搜索关键词。
  const keyword = search.trim().toLowerCase();
  return sessions.filter(/* 当前回调处理集合中的单个元素。 */ session => {
    if (sellerOnly && session.account_role !== 'seller') return false;
    if (unreadOnly && session.unread_count <= 0) return false;
    if (!keyword) return true;
    return [session.peer_name, session.peer_user_id, session.item_title, session.last_message]
      .some(/* 当前回调处理集合中的单个元素。 */ value => (value || '').toLowerCase().includes(keyword));
  });
};

/** 读取本机「仅卖家会话」偏好；未写过或读失败时默认开启，避免互拍买家侧会话混进卖家列表。 */
export const readSellerOnlyPreference = (): boolean => {
  try {
    // stored 是本机已保存的偏好；null 表示从未设置，按默认仅卖家处理。
    const stored = window.localStorage.getItem('ydisks.chat.sellerOnly.v1');
    if (stored === null) return true;
    return stored === '1';
  } catch {
    return true;
  }
};

/** 写入本机「仅卖家会话」偏好；写失败时静默忽略，界面仍可按内存开关工作。 */
export const writeSellerOnlyPreference = (sellerOnly: boolean): void => {
  try {
    window.localStorage.setItem('ydisks.chat.sellerOnly.v1', sellerOnly ? '1' : '0');
  } catch {
    // 隐私模式等场景下 localStorage 不可用，不影响当前会话内的筛选。
  }
};

/** 合并历史消息并按消息键去重。 */
export const mergeOlderMessages = (current: ChatMessage[], older: ChatMessage[]): ChatMessage[] => {
  // keys keys，负责当前功能中的对应处理。
  const keys = new Set(current.map(/* 当前回调处理集合中的单个元素。 */ message => message.message_key));
  return [...older.filter(/* 当前回调处理集合中的单个元素。 */ message => !keys.has(message.message_key)), ...current];
};

/** 合并实时消息并替换同消息键的临时记录。 */
export const mergeLiveMessage = (current: ChatMessage[], incoming: ChatMessage): ChatMessage[] => {
  // index 当前索引。
  const index = current.findIndex(/* 当前回调处理用户交互或异步状态变化。 */ message => message.message_key === incoming.message_key);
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

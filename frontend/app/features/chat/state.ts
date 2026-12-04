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

/** 收集同管理员下其他店铺的昵称与备注，用于识别互拍对端展示名。 */
export const collectSiblingPeerNames = (
  // accounts 是当前管理员已加载的店铺账号摘要列表。
  accounts: Array<{
    // id 是店铺账号稳定标识。
    id: string;
    // nickname 是平台昵称，可与会话 peer_name 比对。
    nickname?: string;
    // remark 是用户备注，亦可作为对端展示名候选。
    remark?: string;
  }>,
  // excludeAccountID 是当前页签店铺，收集时排除自身。
  excludeAccountID: string,
): Set<string> => {
  // names 保存其他店铺可用于比对 peer_name 的展示名。
  const names = new Set<string>();
  accounts.forEach(/* account 是参与比对的托管账号摘要。 */ account => {
    if (account.id === excludeAccountID) return;
    // nickname 是去空白后的平台昵称。
    const nickname = (account.nickname || '').trim();
    // remarkName 是去空白后的用户备注，避免与上方循环变量语义混淆。
    const remarkName = (account.remark || '').trim();
    if (nickname) names.add(nickname);
    if (remarkName) names.add(remarkName);
  });
  return names;
};

/** 收集同管理员下其他店铺的平台用户 ID，用于按对端 ID 识别互拍会话。 */
export const collectSiblingPeerIDs = (
  // accounts 是当前管理员已加载的店铺账号摘要列表。
  accounts: Array<{
    // id 是店铺账号稳定标识，与会话 peer_user_id 同源。
    id: string;
  }>,
  // excludeAccountID 是当前页签店铺，收集时排除自身。
  excludeAccountID: string,
): Set<string> => {
  // ids 保存其他托管店的平台用户标识。
  const ids = new Set<string>();
  accounts.forEach(/* account 是参与比对的托管账号摘要。 */ account => {
    if (account.id === excludeAccountID) return;
    // peerID 是去空白后的对端候选 ID。
    const peerID = (account.id || '').trim();
    if (peerID) ids.add(peerID);
  });
  return ids;
};

/** 收集其他托管店已确认为卖家的 chat_id，用于识别串到本店的买家/unknown 副本。 */
export const collectSiblingSellerChatIDs = (
  // sessionsByAccount 是各店铺已加载的会话列表。
  sessionsByAccount: Record<string, ChatSession[]>,
  // accounts 是当前管理员已加载的店铺账号摘要列表。
  accounts: Array<{
    // id 是店铺账号稳定标识。
    id: string;
  }>,
  // excludeAccountID 是当前页签店铺，收集时排除自身。
  excludeAccountID: string,
): Set<string> => {
  // chatIDs 保存其他托管店卖家侧会话标识。
  const chatIDs = new Set<string>();
  accounts.forEach(/* account 是参与比对的托管账号摘要。 */ account => {
    if (account.id === excludeAccountID) return;
    (sessionsByAccount[account.id] || []).forEach(/* session 是兄弟店候选会话。 */ session => {
      if (session.account_role !== 'seller') return;
      // chatID 是去空白后的会话标识。
      const chatID = (session.chat_id || '').trim();
      if (chatID) chatIDs.add(chatID);
    });
  });
  return chatIDs;
};

/** 判断是否为「买自家另一托管店」的互拍买家侧（或串号副本）；对店卖家侧保留。 */
export const isSiblingShopBuyerSession = (
  session: ChatSession,
  siblingPeerNames: ReadonlySet<string> = new Set(),
  siblingPeerIDs: ReadonlySet<string> = new Set(),
  siblingSellerChatIDs: ReadonlySet<string> = new Set(),
): boolean => {
  // peerUserID 是会话对端平台用户标识。
  const peerUserID = (session.peer_user_id || '').trim();
  // 对端就是另一托管店时：卖家侧保留（本店卖给另一托管店）；买家侧与 unknown 旧脏数据一律隐藏。
  if (peerUserID !== '' && siblingPeerIDs.has(peerUserID)) {
    return session.account_role !== 'seller';
  }
  // chatID 是当前会话标识；若另一托管店已是该会话卖家，本店买家/unknown 行是串号副本。
  const chatID = (session.chat_id || '').trim();
  if (chatID !== '' && siblingSellerChatIDs.has(chatID) && session.account_role !== 'seller') {
    return true;
  }
  if (session.account_role !== 'buyer') return false;
  if (session.role_source === 'sibling_account_item') return true;
  // peerName 是对端展示名；与同管理员其他店铺昵称/备注撞名时，视为互拍买家侧（兼容尚未写入 role_source 的旧行）。
  const peerName = (session.peer_name || '').trim();
  return peerName !== '' && siblingPeerNames.has(peerName);
};

/** 按搜索与未读筛选当前店铺账号下的会话。
 * 保留本店卖家会话，以及本店去外部店铺购买的买家会话；隐藏买自家另一托管店的互拍买家侧与串号副本。 */
export const filterChatSessions = (
  sessions: ChatSession[],
  search: string,
  unreadOnly: boolean,
  siblingPeerNames: ReadonlySet<string> = new Set(),
  siblingPeerIDs: ReadonlySet<string> = new Set(),
  siblingSellerChatIDs: ReadonlySet<string> = new Set(),
): ChatSession[] => {
  // keyword 搜索关键词。
  const keyword = search.trim().toLowerCase();
  return sessions.filter(/* 当前回调处理集合中的单个元素。 */ session => {
    if (isSiblingShopBuyerSession(session, siblingPeerNames, siblingPeerIDs, siblingSellerChatIDs)) return false;
    if (unreadOnly && session.unread_count <= 0) return false;
    if (!keyword) return true;
    return [session.peer_name, session.peer_user_id, session.item_title, session.last_message]
      .some(/* 当前回调处理集合中的单个元素。 */ value => (value || '').toLowerCase().includes(keyword));
  });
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

import {
AlertCircle,Check,CheckCheck,ChevronLeft,ImagePlus,Images,Loader2,MessageCircleMore,PackageSearch,PanelRightClose,PanelRightOpen,
ArrowDown,RefreshCw,Search,Send,Smile,UserRound,Wifi,WifiOff,X,
} from 'lucide-react';
import React from 'react';
import Lightbox from 'yet-another-react-lightbox';
import 'yet-another-react-lightbox/styles.css';
import { AudioMessage } from '../components/AudioMessage';
import { ConversationHandoff } from '../components/conversationHandoff';
import BrowserNotificationToggle from '../components/BrowserNotificationToggle';
import { ChatItemPickerDialog } from '../components/ChatItemPickerDialog';
import ChatMetadataFeature from '../components/ChatMetadataFeature';
import { ConversationListItem } from '../components/ConversationListItem';
import ConversationHeader from '../components/ConversationHeader';
import RefundRequestNotice from '../components/RefundRequestNotice';
import { DeleteConversationDialog } from '../components/DeleteConversationDialog';
import { ItemMessageCard } from '../components/ItemMessageCard';
import { useChat } from '../hooks';
import { useChatMobilePane } from '../mobilePane';
import type { ChatSession } from '../models';
import type { ChatProps } from '../types';
import { unreadBadgeClassName,unreadBadgeLabel } from '../state';
import { isRefundRequestMessage,peerRoleLabel,refundNoticeOrders } from '../orderSummary';
import { useConversationOrders } from '../useConversationOrders';
import { useOrderShipTarget } from '../useOrderShipTarget';

// composerIconButtonClass 统一输入栏图标按钮的移动端紧凑尺寸；桌面端仍保持 44px 可点区域。
const composerIconButtonClass = 'flex h-9 w-9 items-center justify-center rounded-lg text-slate-500 transition hover:bg-sky-50 hover:text-sky-600 disabled:opacity-40 sm:h-11 sm:w-11';
// composerIconClass 统一输入栏图标大小，避免移动端图标相对按钮显得过大。
const composerIconClass = 'h-4 w-4 sm:h-5 sm:w-5';

// Chat 展示实时会话、消息分页和消息发送界面。
const Chat: React.FC<ChatProps> = ({ libraryImageChooser: LibraryChooser, orderShipHost: OrderShipHost, initialChatLink }) => {
  // chatState 是 Chat feature Hook 提供的状态、引用和交互动作。
  const {
    accounts, allAccounts, setAllAccounts, selectSession, activeAccountID, activeChatID, activeAccount, selectedSession, filteredSessions, handoffCommands,
    messages, search, unreadOnly, draft, loading, messagesLoading, olderLoading, hasOlder, contactsLoading,
    hasMoreContacts, emojiOpen, sending, error, sendNotice, liveState, pendingImage, scrollRef, imageInputRef, setActiveAccountID,
    setSearch, setUnreadOnly, setDraft, setEmojiOpen, reloadSessions, loadMoreContacts,
    loadOlderMessages, handleMessageScroll, showJumpToBottom, scrollToBottom, handleSend, handleQuickReply, handleQuickReplyImage, handleLibraryImage, handleImage, handlePastedImages, confirmSendImage, closeImagePreview, retrySend, retryAvailable,
    deletingChatID, deleteError, deleteConversation, clearDeleteError, acceptOutgoingMessage, unreadForAccount, emojiURL, xianyuEmojis, renderXianyuText, formatClock, messageTime,
  } = useChat(initialChatLink);

  // mobilePane 保存窄屏面板；聚合范围内切换真实账号不重置消息面板，只有切换列表范围才回到列表。
  const { mobilePane, openChat, showList } = useChatMobilePane(allAccounts ? 'all-accounts' : activeAccountID, activeChatID);
  // deepLinkOpenedRef 记录深链会话是否已经自动切入移动端消息面板，避免后续渲染覆盖用户手动返回列表。
  const deepLinkOpenedRef = React.useRef(false);

  /** 当前副作用在深链目标真正成为当前会话时切入移动端消息面板一次；桌面端两栏始终可见，不受该面板状态影响。 */
  React.useEffect(/* deepLinkOpenEffect 只执行一次移动端自动导航，不重复改变用户后续返回操作。 */ () => {
    if (deepLinkOpenedRef.current || !initialChatLink) return;
    if (activeAccountID !== initialChatLink.accountID || activeChatID !== initialChatLink.chatID) return;
    deepLinkOpenedRef.current = true;
    openChat();
  }, [activeAccountID, activeChatID, initialChatLink, openChat]);


  // systemMessageCount 是当前会话的系统消息数量；新到发货、退款等系统消息时作为刷新信号重新读取本地订单。
  const systemMessageCount = messages.filter(/* message 是当前判断类型的消息。 */ message => message.message_type === 'system').length;
  // conversationOrders 是当前会话关联的本地订单、退款 API 结论及订单切换状态。
  const conversationOrders = useConversationOrders(selectedSession, systemMessageCount);
  // shipTarget 是最近一次发货弹窗请求；openShip 由会话头部的发货按钮触发。
  const { shipTarget, openShip } = useOrderShipTarget();
  // latestRefundMessageKey 是当前会话最新一条退款申请系统消息；只有它会回退展示没有时间关联的回调结论。
  const latestRefundMessageKey = [...messages].reverse().find(/* message 是当前判断的消息。 */ message => message.message_type === 'system' && isRefundRequestMessage(message.content))?.message_key || '';

  // imageMessages 保存当前会话中的图片消息，供灯箱按消息顺序浏览。
  const imageMessages = React.useMemo(/* 当前回调筛选当前会话中的图片消息。 */ () => messages.filter(/* 当前回调判断消息是否为图片类型。 */ message => message.message_type === 'image'), [messages]);
  // imageSlides 将聊天图片转换为灯箱组件所需的展示模型。
  const imageSlides = React.useMemo(/* 当前回调构造灯箱图片展示数据。 */ () => imageMessages.map(/* 当前回调转换单条图片消息。 */ message => ({ src: message.content, alt: '聊天图片' })), [imageMessages]);
  // lightboxIndex 保存当前灯箱图片下标；负值表示灯箱关闭。
  const [lightboxIndex, setLightboxIndex] = React.useState(-1);
  // openLightbox 根据消息键打开对应的图片灯箱。
  const openLightbox = React.useCallback(/* 当前回调定位并打开指定聊天图片。 */ (messageKey: string): void => {
    setLightboxIndex(imageMessages.findIndex(/* 当前回调匹配图片消息键。 */ item => item.message_key === messageKey));
  }, [imageMessages]);
  // quickReplyPanelOpen 保存右侧快捷回复抽屉的展开状态；页面卸载后恢复默认收起。
  const [quickReplyPanelOpen, setQuickReplyPanelOpen] = React.useState(false);
  // libraryPickerOpen 保存输入框“图片库”选择器的开关，属于瞬时界面状态。
  const [libraryPickerOpen, setLibraryPickerOpen] = React.useState(false);
  // itemPickerOpen 控制当前会话的居中商品选择弹窗。
  const [itemPickerOpen, setItemPickerOpen] = React.useState(false);
	// deleteTarget 保存等待用户确认清空的会话，空值表示确认框关闭。
	const [deleteTarget, setDeleteTarget] = React.useState<ChatSession | null>(null);

  React.useEffect(/* 当前副作用在账号或会话变化时关闭旧上下文中的商品弹窗。 */ () => {
    setItemPickerOpen(false);
  }, [activeAccountID, activeChatID]);

	React.useEffect(/* 当前副作用在账号切换时关闭旧账号的删除确认框。 */ () => {
		setDeleteTarget(null);
	}, [activeAccountID]);

	/** 打开指定会话的删除确认框，不改变当前选中会话。 */
	const openDeleteDialog = React.useCallback(/* 当前回调记录用户通过独立垃圾桶按钮选中的会话。 */ (session: ChatSession): void => {
		clearDeleteError();
		setDeleteTarget(session);
	}, [clearDeleteError]);

	/** 确认清空当前弹窗会话，失败时保留上下文供用户重试。 */
	const confirmDeleteConversation = React.useCallback(/* 当前回调只在后端完成事务后关闭确认框，并在删除当前会话后回到移动端列表。 */ async (): Promise<void> => {
		if (!deleteTarget) return;
		// deleted 表示后端已经完成会话隐藏和消息物理清空。
		const deleted = await deleteConversation(deleteTarget.account_id, deleteTarget.chat_id);
		if (deleted) {
			setDeleteTarget(null);
			// 删除的会话正是当前打开会话时，移动端必须回到列表，避免停留在已被清空的消息面板。
			if (deleteTarget.account_id === activeAccountID && deleteTarget.chat_id === activeChatID) showList();
		}
	}, [activeAccountID, activeChatID, deleteConversation, deleteTarget, showList]);

  if (loading) return <div className="chat-viewport flex items-center justify-center"><Loader2 className="h-8 w-8 animate-spin text-sky-500" /></div>;

  return (
    <section className="chat-viewport flex w-full min-w-0 flex-col overflow-hidden bg-white lg:rounded-2xl lg:border lg:border-slate-200 lg:shadow-chat">
      <header className="border-b border-slate-200 bg-slate-50/70 px-2 pt-2 sm:px-5 sm:pt-4">
        <div className="mb-1.5 flex flex-wrap items-center justify-between gap-1.5 sm:mb-3 sm:gap-4">
          <div className="min-w-0">
            <h2 className="text-base font-black tracking-tight text-slate-950 sm:text-xl">在线聊天</h2>
            <p className="mt-0.5 hidden text-xs font-medium text-slate-500 sm:block">复用账号实时连接，消息按账号完全隔离</p>
          </div>
          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
            <BrowserNotificationToggle />
            <div className={`flex items-center gap-1.5 rounded-full px-2 py-1 text-xs font-bold sm:gap-2 sm:px-3 sm:py-1.5 ${liveState === 'online' ? 'bg-emerald-50 text-emerald-700' : liveState === 'connecting' ? 'bg-amber-50 text-amber-700' : 'bg-red-50 text-red-700'}`}>
              {liveState === 'online' ? <Wifi className="h-3.5 w-3.5" /> : <WifiOff className="h-3.5 w-3.5" />}
              <span className="hidden sm:inline">{liveState === 'online' ? '实时同步中' : liveState === 'connecting' ? '正在连接' : '连接已断开'}</span>
            </div>
          </div>
        </div>
        <div className="flex gap-1 overflow-x-auto pb-0" role="tablist" aria-label="聊天账号">
          <button type="button" role="tab" aria-selected={allAccounts} onClick={/* 聚合切换只改变列表范围，不同步平台。 */ () => { setAllAccounts(true); showList(); }} className={`shrink-0 border-b-2 px-3 text-sm font-extrabold ${allAccounts ? 'border-sky-500 text-sky-700' : 'border-transparent text-slate-500'}`}>全部账号</button>
          {accounts.map(/* 当前回调处理集合中的单个元素。 */ account => {
            // active 当前状态。
            const active = !allAccounts && account.id === activeAccountID;
            // unread unread，负责当前功能中的对应处理。
            const unread = unreadForAccount(account.id);
            // unreadLabel 保存账号未读徽标的展示文本。
            const unreadLabel = unreadBadgeLabel(unread);
            // online 响应当前用户操作（line）。
            const online = account.runtime_state === 'online';
            return (
              <button key={account.id} type="button" role="tab" aria-selected={active} onClick={/* 当前回调切换账号并回到移动端会话列表，避免把旧账号的消息面板带到新账号。 */ () => { setAllAccounts(false); setActiveAccountID(account.id); showList(); }}
                className={`relative flex h-9 shrink-0 items-center gap-1.5 border-b-2 px-2.5 text-xs font-extrabold transition-colors sm:h-11 sm:gap-2 sm:px-3 sm:text-sm ${active ? 'border-sky-500 text-sky-700' : 'border-transparent text-slate-500 hover:text-slate-900'}`}>
                <span className={`h-2 w-2 rounded-full ${online ? 'bg-emerald-500' : 'bg-slate-300'}`} />
                <span className="max-w-36 truncate">{account.nickname || account.remark || account.id}</span>
                {unread > 0 && <span aria-label={`未读消息 ${unreadLabel} 条`} className={unreadBadgeClassName(unread)}>{unreadLabel}</span>}
              </button>
            );
          })}
        </div>
      </header>

      {accounts.length === 0 ? (
        <div className="flex flex-1 flex-col items-center justify-center text-center">
          <MessageCircleMore className="h-12 w-12 text-slate-300" />
          <h3 className="mt-4 font-black text-slate-800">暂无账号</h3>
          <p className="mt-1 text-sm text-slate-500">添加账号后即可查看聊天会话。</p>
        </div>
      ) : (
        <div className="grid min-h-0 flex-1 overflow-hidden grid-cols-1 lg:grid-cols-[320px_minmax(0,1fr)]">
          <aside className={`${mobilePane === 'list' ? 'flex' : 'hidden lg:flex'} min-h-0 flex-col border-r border-slate-200 bg-slate-50/40`}>
            <div className="space-y-3 border-b border-slate-200 p-3">
              <div className="relative">
                <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" />
                <input value={search} onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setSearch(event.target.value)} placeholder="搜索用户、商品或消息"
                  className="h-10 w-full rounded-xl border border-slate-200 bg-white pl-9 pr-3 text-sm outline-none transition focus:border-sky-400 focus:ring-2 focus:ring-sky-100" />
              </div>
              <div className="flex items-center justify-between">
                <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setUnreadOnly(/* 当前回调处理用户交互或异步状态变化。 */ value => !value)}
                  className={`rounded-lg px-2.5 py-1.5 text-xs font-bold ${unreadOnly ? 'bg-sky-100 text-sky-700' : 'text-slate-500 hover:bg-slate-100'}`}>
                  {unreadOnly ? '只看未读' : '全部会话'}
                </button>
                <button type="button" title="刷新当前会话所属账号" disabled={allAccounts} onClick={/* 仅单账号模式允许手动触发平台刷新，避免聚合扇出。 */ () => void reloadSessions(activeAccountID)} className="rounded-lg p-2 text-slate-400 hover:bg-slate-100 hover:text-slate-700 disabled:opacity-40">
                  <RefreshCw className="h-4 w-4" />
                </button>
              </div>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto">
              {filteredSessions.map(/* 当前回调处理集合中的单个元素。 */ session => (
				<ConversationListItem key={JSON.stringify([session.account_id, session.chat_id])} session={session} accountLabel={allAccounts ? accounts.find(/* account 是该会话实际归属的授权账号。 */ account => account.id === session.account_id)?.nickname || session.account_id : undefined} active={session.account_id === activeAccountID && session.chat_id === activeChatID} formatClock={formatClock} onSelect={/* 同时选择真实账号和会话，不改变聚合范围。 */ () => { selectSession(session); openChat(); }} onDelete={/* 当前回调打开会话删除确认框且不触发选择按钮。 */ () => openDeleteDialog(session)} deleteDisabled={sending && session.account_id === activeAccountID && session.chat_id === activeChatID} />
              ))}
              {filteredSessions.length === 0 && <div className="px-6 py-16 text-center text-sm text-slate-400">暂无匹配会话</div>}
              {hasMoreContacts && !search && !unreadOnly && <div className="flex justify-center p-4">
                <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void loadMoreContacts()} disabled={contactsLoading}
                  className="flex items-center gap-2 rounded-full border border-slate-200 bg-white px-4 py-2 text-xs font-bold text-slate-500 shadow-sm hover:border-sky-200 hover:text-sky-600 disabled:opacity-50">
                  {contactsLoading && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{contactsLoading ? '正在加载' : '加载更多历史联系人'}
                </button>
              </div>}
            </div>
          </aside>

          <main className={`relative ${mobilePane === 'list' ? 'hidden lg:flex' : 'flex'} min-h-0 min-w-0 flex-col overflow-hidden bg-surface-subtle`}>
            {selectedSession ? (
              <>
                <ConversationHeader session={selectedSession} data={conversationOrders.data} loading={conversationOrders.loading} error={conversationOrders.error} selectedOrderID={conversationOrders.selectedOrderID} onSelectOrder={conversationOrders.selectOrder} onShipOrder={OrderShipHost ? openShip : undefined}
                  peer={<div className="flex min-w-0 items-center gap-1.5">
                  <button type="button" aria-label="返回会话列表" onClick={/* 当前回调在移动端从消息详情返回会话列表。 */ showList} className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl text-slate-500 transition hover:bg-slate-100 hover:text-slate-900 sm:h-11 sm:w-11 lg:hidden">
                    <ChevronLeft className="h-5 w-5" />
                  </button>
                  <div className="min-w-0">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="max-w-[12rem] truncate text-sm font-black text-slate-950">{selectedSession.peer_name || selectedSession.peer_user_id}</span>
                      {peerRoleLabel(selectedSession.account_role) && <span className="shrink-0 rounded-full bg-amber-50 px-2 py-0.5 text-[10px] font-bold text-amber-700">{peerRoleLabel(selectedSession.account_role)}</span>}
                      <span className={`shrink-0 rounded-full px-2 py-0.5 text-[10px] font-bold ${activeAccount?.runtime_state === 'online' ? 'bg-emerald-50 text-emerald-700' : 'bg-slate-100 text-slate-500'}`}>
                        {activeAccount?.runtime_state === 'online' ? '账号在线' : '账号离线'}
                      </span>
                    </div>
                    <div className="mt-0.5 hidden truncate text-xs text-slate-500 sm:block">用户 ID：{selectedSession.peer_user_id}</div>
                  </div>
                  </div>}
                  note={<ChatMetadataFeature activeAccountID={activeAccountID} selectedSession={selectedSession} quickReplyPanelOpen={quickReplyPanelOpen} closeQuickReplyPanel={/* 当前回调收起右侧快捷回复抽屉。 */ () => setQuickReplyPanelOpen(false)} sendQuickReply={handleQuickReply} sendQuickReplyImage={handleQuickReplyImage} libraryImageChooser={LibraryChooser} sending={sending} accountOnline={activeAccount?.runtime_state === 'online'} />} />
                <ConversationHandoff session={selectedSession} account={activeAccount} commands={handoffCommands} />
                <div className="relative flex min-h-0 flex-1 flex-col">
                <div ref={scrollRef} onScroll={handleMessageScroll} className="min-h-0 flex-1 space-y-3 overflow-y-auto overflow-x-hidden px-3 py-3 sm:space-y-5 sm:px-6 sm:py-5">
                  {messagesLoading ? <div className="flex justify-center py-12"><Loader2 className="h-6 w-6 animate-spin text-sky-500" /></div> : <>
                    {hasOlder && <div className="flex justify-center pb-1">
                      <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void loadOlderMessages()} disabled={olderLoading}
                        className="flex items-center gap-2 rounded-full border border-slate-200 bg-white px-4 py-1.5 text-xs font-bold text-slate-500 shadow-sm transition hover:border-sky-200 hover:text-sky-600 disabled:opacity-50">
                        {olderLoading && <Loader2 className="h-3.5 w-3.5 animate-spin" />}{olderLoading ? '正在加载' : '加载更早消息'}
                      </button>
                    </div>}
                    {messages.map(/* 当前回调处理集合中的单个元素。 */ message => {
                    // outgoing 是否为发送方消息。
                    const outgoing = message.direction === 'outgoing';
                    // system 系统。
                    const system = message.message_type === 'system';
                    if (system && selectedSession.account_role !== 'buyer' && isRefundRequestMessage(message.content)) {
                      return <RefundRequestNotice key={message.message_key} content={renderXianyuText(message.content)} time={messageTime(message.sent_at)} orders={refundNoticeOrders(conversationOrders.data?.orders || [], conversationOrders.selectedOrderID, message.message_key, message.sent_at, message.message_key === latestRefundMessageKey)}
                        emptyText={conversationOrders.data ? '未找到对应订单，无法判断能否退款' : conversationOrders.error ? '订单读取失败，无法判断能否退款' : ''} />;
                    }
                    if (system) {
                      return (
                        <div key={message.message_key} className="flex justify-center py-1">
                          <div className="max-w-[calc(100%-1rem)] whitespace-pre-wrap break-words rounded-xl border border-slate-200 bg-slate-100 px-3 py-2 text-center text-xs leading-5 text-slate-500 [overflow-wrap:anywhere] sm:max-w-[82%] sm:px-4">
                            {renderXianyuText(message.content)}
                            <div className="mt-1 text-[10px] text-slate-400">{messageTime(message.sent_at)}</div>
                          </div>
                        </div>
                      );
                    }
                    return (
                      <div key={message.message_key} className={`flex min-w-0 items-end gap-2 sm:gap-2.5 ${outgoing ? 'justify-end' : 'justify-start'}`}>
                        {!outgoing && <div className="h-8 w-8 shrink-0 overflow-hidden rounded-full bg-slate-200 ring-2 ring-white sm:h-9 sm:w-9">
                          {selectedSession.peer_avatar_url ? <img src={selectedSession.peer_avatar_url} alt={selectedSession.peer_name || '用户'} className="h-full w-full object-cover" /> : <UserRound className="m-1.5 h-5 w-5 text-slate-500 sm:m-2" />}
                        </div>}
                        <div className={`flex min-w-0 max-w-[78%] flex-col ${outgoing ? 'items-end' : 'items-start'} sm:max-w-[72%]`}>
                          <div className="mb-1 px-1 text-[10px] font-semibold text-slate-400">{outgoing ? (activeAccount?.nickname || activeAccount?.remark || '我') : (selectedSession.peer_name || message.sender_name || selectedSession.peer_user_id)}</div>
                          {message.message_type === 'item' ? (
                            <ItemMessageCard content={message.content} outgoing={outgoing} />
                          ) : message.message_type === 'image' ? (
                            <button type="button" title="点击预览大图" onClick={openLightbox.bind(null, message.message_key)} className={`block cursor-zoom-in overflow-hidden rounded-2xl border bg-white p-1 text-left shadow-sm ${outgoing ? 'rounded-br-md border-sky-200' : 'rounded-bl-md border-slate-200'}`}>
                              <img src={message.content} alt="聊天图片" className="max-h-80 max-w-full rounded-xl object-contain" />
                            </button>
                          ) : message.message_type === 'video' ? (
                            <video src={message.content} controls preload="metadata" className="max-h-80 max-w-full rounded-2xl bg-contrast" />
                          ) : message.message_type === 'audio' ? (
                            <AudioMessage messageKey={message.message_key} src={message.content} outgoing={outgoing} initialDuration={message.media_duration} />
                          ) : (
                            <div className={`max-w-full whitespace-pre-wrap break-words rounded-2xl px-3 py-2 text-sm leading-5 shadow-sm [overflow-wrap:anywhere] sm:px-4 sm:py-2.5 sm:leading-6 ${outgoing ? 'rounded-br-md bg-sky-500 text-white' : 'rounded-bl-md border border-slate-200 bg-white text-slate-800'}`}>{renderXianyuText(message.content)}</div>
                          )}
                          <div className="mt-1 flex items-center gap-1 text-[10px] text-slate-400">
                            {messageTime(message.sent_at)}
                            {outgoing && (message.status === 'failed' ? <AlertCircle className="h-3 w-3 text-red-500" aria-label="发送失败" /> : message.read_status === 2 ? <CheckCheck className="h-3 w-3 text-sky-500" aria-label="对方已读" /> : message.status === 'sent' ? <Check className="h-3 w-3 text-sky-500" aria-label="已发送未读" /> : <Check className="h-3 w-3" aria-label="发送中" />)}
                          </div>
                        </div>
                        {outgoing && <div className="h-8 w-8 shrink-0 overflow-hidden rounded-full bg-sky-100 ring-2 ring-white sm:h-9 sm:w-9">
                          {activeAccount?.avatar_url ? <img src={activeAccount.avatar_url} alt="我" className="h-full w-full object-cover" /> : <UserRound className="m-1.5 h-5 w-5 text-sky-600 sm:m-2" />}
                        </div>}
                      </div>
                    );
                    })}
                  </>}
                </div>
                {showJumpToBottom && !messagesLoading && <button type="button" onClick={scrollToBottom} title="回到最新消息" aria-label="回到最新消息" className="absolute bottom-3 right-4 z-10 flex h-9 w-9 items-center justify-center rounded-full border border-slate-200 bg-white text-sky-600 shadow-lg transition hover:bg-sky-50 sm:right-6"><ArrowDown className="h-4 w-4" /></button>}
                </div>
                {error && <div className="flex items-center justify-between gap-3 border-t border-red-100 bg-red-50 px-5 py-2 text-xs font-medium text-red-700"><span>{error}</span>{retryAvailable && <button type="button" className="font-bold underline" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void retrySend()}>重试发送</button>}</div>}
                {sendNotice && <div className="border-t border-amber-100 bg-amber-50 px-5 py-2 text-xs font-medium text-amber-800">{sendNotice}</div>}
                <div className="relative z-10 shrink-0 border-t border-slate-200 bg-white p-2 shadow-chat-input sm:p-4">
                  <div className="mb-1 flex items-center gap-0.5 sm:mb-2 sm:gap-1">
                    <div className="relative">
                      <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setEmojiOpen(/* 当前回调处理用户交互或异步状态变化。 */ value => !value)} disabled={sending || activeAccount?.runtime_state !== 'online'} className={composerIconButtonClass} title="闲鱼表情"><Smile className={composerIconClass} /></button>
                      {emojiOpen && <div className="absolute bottom-9 left-0 z-30 w-[min(360px,calc(100vw-1.5rem))] rounded-2xl border border-slate-200 bg-white p-3 shadow-2xl sm:bottom-11">
                        <div className="mb-2 text-xs font-bold text-slate-500">全部表情</div>
                        <div className="grid max-h-72 grid-cols-6 gap-1 overflow-y-auto sm:grid-cols-8">
                          {xianyuEmojis.map(/* 当前回调处理集合中的单个元素。 */ ([name, file]) => <button key={name} type="button" title={`[${name}]`} onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => { setDraft(/* 当前回调处理用户交互或异步状态变化。 */ value => value + `[${name}]`); setEmojiOpen(false); }} className="flex h-10 w-10 items-center justify-center rounded-lg hover:bg-slate-100"><img src={emojiURL(file)} alt={`[${name}]`} className="h-8 w-8 object-contain" /></button>)}
                        </div>
                      </div>}
                    </div>
                    <input ref={imageInputRef} type="file" accept="image/*" className="hidden" onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => void handleImage(event.target.files?.[0])} />
                    <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => imageInputRef.current?.click()} disabled={sending || activeAccount?.runtime_state !== 'online'} className={composerIconButtonClass} title="发送图片（最大 10MB）"><ImagePlus className={composerIconClass} /></button>
                    {LibraryChooser && <button type="button" onClick={/* 当前回调打开图片库选择器，选中后进入与本地图片相同的发送预览。 */ () => setLibraryPickerOpen(true)} disabled={sending || !selectedSession || activeAccount?.runtime_state !== 'online'} className={composerIconButtonClass} title="从图片库发送图片" aria-label="从图片库发送图片"><Images className={composerIconClass} /></button>}
                    <button type="button" onClick={/* 当前回调打开居中商品选择弹窗并收起表情面板。 */ () => { setEmojiOpen(false); setItemPickerOpen(true); }} disabled={sending || !selectedSession || activeAccount?.runtime_state !== 'online'} className={`${composerIconButtonClass} focus:bg-sky-50 focus:text-sky-600 focus:outline-none focus:ring-2 focus:ring-sky-100 active:bg-sky-100 disabled:cursor-not-allowed`} title="发送宝贝" aria-label="发送宝贝"><PackageSearch className={composerIconClass} /></button>
                    <button type="button" onClick={/* 当前回调依当前渲染状态切换右侧账号快捷回复抽屉，避免页面级外部点击监听与按钮切换相互抵消。 */ () => setQuickReplyPanelOpen(!quickReplyPanelOpen)} className={`${composerIconButtonClass} ml-auto`} title={quickReplyPanelOpen ? '收起快捷回复' : '展开快捷回复'} aria-label={quickReplyPanelOpen ? '收起快捷回复' : '展开快捷回复'}>
                      {quickReplyPanelOpen ? <PanelRightClose className={composerIconClass} /> : <PanelRightOpen className={composerIconClass} />}
                    </button>
                  </div>
                  <div className="flex items-end gap-2 rounded-xl border border-slate-200 bg-slate-50 p-1.5 transition focus-within:border-sky-400 focus-within:ring-2 focus-within:ring-sky-100 sm:gap-3 sm:rounded-2xl sm:p-2">
                    <textarea value={draft} onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setDraft(event.target.value)} rows={1} maxLength={2000} enterKeyHint="send"
                      onKeyDown={/* 当前回调处理 Enter 发送，并跳过中文输入法组词确认阶段。 */ event => { if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void handleSend(); } }}
                      onPaste={/* 当前回调识别剪贴板中的图片并进入预览流程。 */ event => {
                        // files 保存剪贴板提供的文件候选列表。
                        const files = Array.from(event.clipboardData?.files || []);
                        // image 保存候选列表中的首张图片。
                        const image = files.find(/* 当前回调判断剪贴板文件是否为图片。 */ file => file.type.startsWith('image/'));
                        if (image) {
                          event.preventDefault();
                          void handlePastedImages(files);
                        }
                      }}
                      disabled={activeAccount?.runtime_state !== 'online'} placeholder={activeAccount?.runtime_state === 'online' ? '输入消息…' : '账号离线，暂时无法发送'} title="Enter 发送，Shift + Enter 换行，Ctrl + V 粘贴图片"
                      className="max-h-24 min-h-9 min-w-0 flex-1 resize-none bg-transparent px-2 py-1.5 text-base leading-5 outline-none disabled:cursor-not-allowed sm:max-h-32 sm:min-h-12 sm:py-2 sm:text-sm sm:leading-6" />
                    <button type="button" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void handleSend()} disabled={!draft.trim() || sending || activeAccount?.runtime_state !== 'online'} className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-sky-500 text-white shadow-md shadow-sky-100 transition hover:bg-sky-600 disabled:cursor-not-allowed disabled:bg-slate-300 disabled:shadow-none sm:h-11 sm:w-11" aria-label="发送消息">
                      {sending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}
                    </button>
                  </div>
                </div>
              </>
            ) : (
              <div className="flex flex-1 flex-col items-center justify-center text-center">
                <MessageCircleMore className="h-12 w-12 text-slate-300" />
                <h3 className="mt-4 font-black text-slate-700">选择一个用户开始聊天</h3>
                <p className="mt-1 text-sm text-slate-400">该账号的新消息会实时出现在左侧列表。</p>
              </div>
            )}
          </main>
        </div>
      )}

      {pendingImage && <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60 p-4" onClick={/* 当前回调点击遮罩取消图片预览。 */ closeImagePreview}>
        <div className="flex max-h-full w-full max-w-2xl flex-col overflow-hidden rounded-2xl bg-white shadow-2xl" onClick={/* 当前回调阻止预览内容点击冒泡到遮罩。 */ event => event.stopPropagation()}>
          <div className="flex shrink-0 items-center justify-between border-b border-slate-200 px-5 py-3">
            <div className="text-sm font-black text-slate-900">发送图片预览</div>
            <button type="button" title="取消" onClick={/* 当前回调关闭图片预览。 */ closeImagePreview} className="rounded-lg p-1.5 text-slate-400 transition hover:bg-slate-100 hover:text-slate-700"><X className="h-5 w-5" /></button>
          </div>
          <div className="flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-slate-100 p-4"><img src={pendingImage.url} alt="待发送图片预览" className="max-h-[55vh] max-w-full rounded-xl object-contain" /></div>
          <div className="flex shrink-0 items-center justify-between gap-3 border-t border-slate-200 px-5 py-3">
            <div className="min-w-0 truncate text-xs text-slate-500">{pendingImage.libraryImage ? `图片库 · ${pendingImage.libraryImage.filename}` : `${pendingImage.file?.name || '粘贴的图片'} · ${((pendingImage.file?.size ?? 0) / 1024).toFixed(0)} KB`}</div>
            <div className="flex shrink-0 items-center gap-2">
              <button type="button" onClick={/* 当前回调取消图片发送。 */ closeImagePreview} className="rounded-xl px-4 py-2 text-sm font-bold text-slate-600 transition hover:bg-slate-100">取消</button>
              <button type="button" onClick={/* 当前回调确认发送预览图片。 */ () => void confirmSendImage()} disabled={sending || activeAccount?.runtime_state !== 'online'} className="flex items-center gap-2 rounded-xl bg-sky-500 px-4 py-2 text-sm font-bold text-white shadow-md shadow-sky-100 transition hover:bg-sky-600 disabled:cursor-not-allowed disabled:opacity-50">{sending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}发送</button>
            </div>
          </div>
        </div>
      </div>}

      {LibraryChooser && <LibraryChooser open={libraryPickerOpen} onClose={/* 当前回调关闭图片库选择器。 */ () => setLibraryPickerOpen(false)} onSelect={/* image 是用户选中的图片库图片，进入发送预览后关闭选择器。 */ image => { handleLibraryImage(image); setLibraryPickerOpen(false); }} />}

      {/* 发货宿主首次使用后一直挂在页面层级：切换会话或关闭弹窗都不能卸载，否则在途发货会失去重复提交保护和失败提示。 */}
      {OrderShipHost && shipTarget && <React.Suspense fallback={null}><OrderShipHost target={shipTarget} onChanged={conversationOrders.reload} onClosed={conversationOrders.reload} /></React.Suspense>}

      {itemPickerOpen && <ChatItemPickerDialog open accountID={activeAccountID} chatID={activeChatID} onSent={acceptOutgoingMessage} onClose={/* 当前回调关闭当前会话的商品选择弹窗。 */ () => setItemPickerOpen(false)} />}

		{deleteTarget && <DeleteConversationDialog buyerName={deleteTarget.peer_name || `用户 ${deleteTarget.peer_user_id}`} deleting={deletingChatID === deleteTarget.chat_id} error={deleteError} onCancel={/* 当前回调在未提交时关闭会话删除确认框。 */ () => setDeleteTarget(null)} onConfirm={/* 当前回调提交当前确认框中的会话删除。 */ () => void confirmDeleteConversation()} />}

      <Lightbox open={lightboxIndex >= 0} index={Math.max(lightboxIndex, 0)} close={/* 当前回调关闭图片灯箱。 */ () => setLightboxIndex(-1)} slides={imageSlides} />
    </section>
  );
};

export default Chat;

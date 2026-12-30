import { useCallback, useEffect, useRef, useState } from 'react';
import { getConversationOrders } from './api';
import { subscribeToChatLiveEvents } from './liveEvents';
import type { ChatSession, ConversationOrders } from './models';
import { resolveSelectedOrderID } from './orderSummary';

/** 会话订单 Hook 的返回值。 */
export interface ConversationOrdersState {
  /** 最近一次成功读取的会话订单；切换会话后先清空，避免显示上一个会话的数据。 */ data: ConversationOrders | null;
  /** 是否正在读取。 */ loading: boolean;
  /** 读取失败的提示，成功后清空。 */ error: string;
  /** 当前选中的订单号；同一买家多笔订单时由用户切换。 */ selectedOrderID: string;
  /** 切换当前订单。 */ selectOrder: (orderID: string) => void;
  /** 重新读取当前会话的本地订单，不请求平台；没有可读会话时不产生请求。 */ reload: () => void;
}

/** 退款回调仍在进行时重新读取订单的间隔（毫秒）。 */
export const REFUND_POLL_INTERVAL_MS = 5000;
/** 同一会话最多自动重读的次数；回调最长 60 秒，超出后等待新系统消息或手动切换再刷新。 */
export const REFUND_POLL_MAX = 24;

/**
 * 读取当前会话关联的本地订单。session 变化或 refreshKey 变化（例如新到系统消息）时重新读取；
 * 每次读取都有独立的取消边界，旧会话的迟到响应不会覆盖当前会话。只读本地数据库，不触发平台请求。
 * 我方是买家的会话没有卖出订单，始终返回空结果且不发请求。
 */
export const useConversationOrders = (session: ChatSession | undefined, refreshKey: number): ConversationOrdersState => {
  // result/setResult 保存某个会话键对应的读取结果，键不匹配时视为尚未读取。
  const [result, setResult] = useState<{ /** 结果所属会话键。 */ key: string; /** 结果数据。 */ data: ConversationOrders | null; /** 错误提示。 */ error: string }>({ key: '', data: null, error: '' });
  // loadingKey/setLoadingKey 保存正在读取的会话键；空字符串表示没有在途请求。
  const [loadingKey, setLoadingKey] = useState('');
  // selection/setSelection 保存用户在某个会话里选中的订单号。
  const [selection, setSelection] = useState<{ /** 选择所属会话键。 */ key: string; /** 选中的订单号。 */ orderID: string }>({ key: '', orderID: '' });
  // accountID、chatID、buyerID、itemID 是读取所需的会话字段。
  const accountID = session?.account_id || '';
  // chatID 是当前会话标识。
  const chatID = session?.chat_id || '';
  // buyerID 是会话对端用户。
  const buyerID = session?.peer_user_id || '';
  // itemID 是会话关联商品。
  const itemID = session?.item_id || '';
  // buying 表示我方是买家；本地只有卖出订单，此时不读取也不轮询。
  const buying = session?.account_role === 'buyer';
  // key 是当前会话的复合身份，用于丢弃不属于当前会话的结果；为空时不发请求。
  const key = accountID && chatID && !buying ? JSON.stringify([accountID, chatID, buyerID, itemID]) : '';
  // pollTick/setPollTick 是退款回调进行中时的自动重读信号。
  const [pollTick, setPollTick] = useState(0);
  // reloadTick/setReloadTick 是发货等用户操作后的重读信号，不计入退款自动重读次数。
  const [reloadTick, setReloadTick] = useState(0);
  // reload 触发一次重读，引用稳定以便传给在途发货结束后的回调。
  const reload = useCallback(/* 递增信号以重新读取当前会话订单。 */ () => setReloadTick(/* tick 是上一次重读信号。 */ tick => tick + 1), []);
  // pollCountRef 记录当前会话已自动重读的次数及所属会话键。
  const pollCountRef = useRef<{ /** 计数所属会话键。 */ key: string; /** 已重读次数。 */ count: number }>({ key: '', count: 0 });

  useEffect(/* 会话或刷新信号变化时读取一次本地订单，并在切换时取消旧请求。 */ () => {
    if (!key) return undefined;
    // request 是本次读取的取消边界。
    const request = new AbortController();
    setLoadingKey(key);
    getConversationOrders(accountID, { buyerId: buyerID, chatId: chatID, itemId: itemID }, { signal: request.signal })
      .then(/* data 是本次读取的会话订单。 */ data => {
        if (!request.signal.aborted) setResult({ key, data, error: '' });
      })
      .catch(/* failure 是本次读取失败原因。 */ (failure: unknown) => {
        if (!request.signal.aborted) setResult(/* current 是读取失败前的结果，同一会话保留旧数据。 */ current => ({ key, data: current.key === key ? current.data : null, error: failure instanceof Error ? failure.message : '读取订单失败' }));
      })
      .finally(/* 只清除仍属于本次读取的加载状态。 */ () => {
        if (!request.signal.aborted) setLoadingKey(/* current 是当前在途读取键。 */ current => (current === key ? '' : current));
      });
    return /* 会话切换或卸载时取消本次读取。 */ () => request.abort();
  }, [key, accountID, chatID, buyerID, itemID, refreshKey, pollTick, reloadTick]);

  useEffect(/* 订阅当前会话的订单变化；断线期间可能漏收事件，恢复连接后补读一次。 */ () => {
    if (!key) return undefined;
    // disconnected 表示订阅期间连接曾经断开。
    let disconnected = false;
    // unsubscribe 在会话切换或卸载时取消订阅。
    const unsubscribe = subscribeToChatLiveEvents(/* event 是应用壳发布的实时事件。 */ event => {
      if (event.type === 'orders' && event.session.account_id === accountID && event.session.chat_id === chatID) reload();
      if (event.type !== 'connection') return;
      if (event.state === 'offline') disconnected = true;
      else if (event.state === 'online' && disconnected) {
        disconnected = false;
        reload();
      }
    });
    return /* 取消订阅，不关闭应用壳的连接。 */ () => { unsubscribe(); };
  }, [key, accountID, chatID, reload]);

  // current 是当前会话的结果；会话键不匹配时视为空。
  const current = result.key === key ? result : { key, data: null, error: '' };
  // orders 是当前会话的订单列表。
  const orders = current.data?.orders || [];
  // refundPending 表示当前会话有退款回调仍在进行，结论写入后需要重新读取才能显示。
  const refundPending = orders.some(/* order 是当前判断的订单。 */ order => order.refund_checks.some(/* check 是当前判断状态的回调结论。 */ check => check.status === 'pending'));
  // loading 表示当前会话有在途读取。
  const loading = loadingKey === key && key !== '';

  useEffect(/* 切换或重新打开会话时重置自动重读次数。 */ () => {
    pollCountRef.current = { key, count: 0 };
  }, [key]);

  useEffect(/* 退款回调进行中时定时重读，结论落库后自动显示，有次数上限。 */ () => {
    if (!key || !refundPending || loading) return undefined;
    if (pollCountRef.current.count >= REFUND_POLL_MAX) return undefined;
    // timer 是下一次重读的定时器。
    const timer = window.setTimeout(/* 到时后计数并触发重读。 */ () => {
      pollCountRef.current = { key, count: pollCountRef.current.count + 1 };
      setPollTick(/* tick 是上一次重读信号。 */ tick => tick + 1);
    }, REFUND_POLL_INTERVAL_MS);
    return /* 会话切换、结论到达或卸载时取消定时器。 */ () => window.clearTimeout(timer);
  }, [key, refundPending, loading, current.data]);

  return {
    data: current.data,
    loading,
    error: current.error,
    selectedOrderID: resolveSelectedOrderID(orders, selection.key === key ? selection.orderID : ''),
    selectOrder: /* orderID 是用户选中的订单号。 */ (orderID: string) => setSelection({ key, orderID }),
    reload,
  };
};

import { useEffect, useState } from 'react';
import { getConversationOrders } from './api';
import type { ChatSession, ConversationOrders } from './models';
import { resolveSelectedOrderID } from './orderSummary';

/** 会话订单 Hook 的返回值。 */
export interface ConversationOrdersState {
  /** 最近一次成功读取的会话订单；切换会话后先清空，避免显示上一个会话的数据。 */ data: ConversationOrders | null;
  /** 是否正在读取。 */ loading: boolean;
  /** 读取失败的提示，成功后清空。 */ error: string;
  /** 当前选中的订单号；同一买家多笔订单时由用户切换。 */ selectedOrderID: string;
  /** 切换当前订单。 */ selectOrder: (orderID: string) => void;
}

/**
 * 读取当前会话关联的本地订单。session 变化或 refreshKey 变化（例如新到系统消息）时重新读取；
 * 每次读取都有独立的取消边界，旧会话的迟到响应不会覆盖当前会话。只读本地数据库，不触发平台请求。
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
  // key 是当前会话的复合身份，用于丢弃不属于当前会话的结果。
  const key = accountID && chatID ? JSON.stringify([accountID, chatID, buyerID, itemID]) : '';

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
  }, [key, accountID, chatID, buyerID, itemID, refreshKey]);

  // current 是当前会话的结果；会话键不匹配时视为空。
  const current = result.key === key ? result : { key, data: null, error: '' };
  // orders 是当前会话的订单列表。
  const orders = current.data?.orders || [];
  return {
    data: current.data,
    loading: loadingKey === key && key !== '',
    error: current.error,
    selectedOrderID: resolveSelectedOrderID(orders, selection.key === key ? selection.orderID : ''),
    selectOrder: /* orderID 是用户选中的订单号。 */ (orderID: string) => setSelection({ key, orderID }),
  };
};

import { useEffect, useRef, useState } from 'react';
import { getChatSessionPage, transferChatConversation } from './api';
import type { ChatSession } from './models';

/** 由聊天列表持有命令生命周期，按 session 双键管理等待与错误；成功快照交还 onUpdated，不因切换标题丢失结果。 */
export const useConversationHandoff = (session: ChatSession | undefined, onUpdated: (session: ChatSession) => void) => {
  // pendingByKey/setPendingByKey 保存各账号会话的命令等待状态，不跨选择混用。
  const [pendingByKey, setPendingByKey] = useState<Record<string, boolean>>({});
  // errors/setErrors 保存各双键交互错误，不把失败猜成已恢复。
  const [errors, setErrors] = useState<Record<string, string>>({});
  // controllers 保存列表生命周期内各双键的命令边界，切换标题不取消。
  const controllers = useRef(new Map<string, AbortController>());
  // key 是当前选择的复合身份；命令所有者随聊天列表存在，不随标题卸载。
  const key = session ? JSON.stringify([session.account_id, session.chat_id]) : '';
  // setError 仅更新指定会话的错误，不能污染当前其他选择。
  const setError = (message: string, targetKey = key): void => setErrors(/* current 保留其他账号会话的独立错误。 */ current => ({ ...current, [targetKey]: message }));
  // generation 在切换动作开始时递增，防止截止时的旧本地查询覆盖新接管。
  const generation = useRef(0);
  useEffect(/* 在已知截止时间仅对账一次原本地分页，不轮询、不请求消息历史、不扩大范围。 */ () => {
    if (!session?.handoff?.paused || !session.handoff.resume_at) return;
    // request、version 是本次截止对账的取消边界及命令代际。
    const request = new AbortController();
    const version = generation.current;
    // timer 只安排一次本地查询；会话或服务端截止变化时撤销。
    const timer = window.setTimeout(/* 到期只查询实际账号的一页本地会话。 */ async () => {
      if (controllers.current.has(key)) return;
      try {
        // page 是原默认分页，绝不遍历后续页或平台刷新。
        const page = await getChatSessionPage(session.account_id, undefined, { signal: request.signal }, false);
        // current 只按双键匹配，未在本页中时不猜测恢复。
        const current = page.sessions.find(/* candidate 是当前本地页的一条摘要。 */ candidate => candidate.account_id === session.account_id && candidate.chat_id === session.chat_id);
        if (!request.signal.aborted && generation.current === version) {
          if (current) onUpdated(current);
          else setError('暂停时间已到，请重新打开会话核对状态');
        }
      // failure 是单次本地核对失败；不把未知状态冒充恢复成功。
      } catch (/* failure 是本次本地核对失败，不代表门禁已恢复。 */ failure) {
        if (!request.signal.aborted && generation.current === version) setError(failure instanceof Error ? failure.message : '核对状态失败');
      }
    }, Math.max(0, session.handoff.resume_at * 1000 - Date.now()));
    return /* 撤销旧选择的截止任务，不撤销已提交的服务端切换。 */ () => { window.clearTimeout(timer); request.abort(); };
  }, [session?.account_id, session?.chat_id, session?.handoff?.paused, session?.handoff?.resume_at, session?.handoff?.version, onUpdated]);
  useEffect(/* 只有整个聊天列表卸载才停止等待；切换标题保留原命令，结果仍交回原会话。 */ () => /* 整页离开后列表也会重新本地加载，不保留失效命令等待。 */ () => {
    // request 是列表生命周期拥有的每个在途命令。
    for (const /* request 是整页卸载时需要取消等待的命令，不代表撤销服务器操作。 */ request of controllers.current.values()) request.abort();
  }, []);
  /** mode 是用户明确选择；不发送聊天消息，成功只上报最新摘要。 */
  const transfer = async (mode: 'human' | 'ai'): Promise<void> => {
    if (controllers.current.has(key) || !session?.handoff) return;
    generation.current += 1;
    // request 是此次命令独占的取消边界，ref 在等待前设置以阻止同一帧双击。
    const request = new AbortController();
    controllers.current.set(key, request);
    setPendingByKey(/* current 保留其他会话的在途状态，不阻塞无关账号。 */ current => ({ ...current, [key]: true }));
    setError('');
    try {
      // updated 是服务器确认后的真实账号会话状态，未完成时不乐观切换。
      const updated = await transferChatConversation(session.account_id, session.chat_id, mode, session.handoff.version, { signal: request.signal });
      if (!request.signal.aborted) onUpdated(updated);
    // failure 是本次命令失败；取消后的旧选择不得显示错误或改写状态。
    } catch (/* failure 是本次切换失败，不允许乐观覆盖服务器状态。 */ failure) {
      if (!request.signal.aborted) setError(failure instanceof Error ? failure.message : '切换结果未确认，请核对状态', key);
    } finally {
      if (!request.signal.aborted) {
        controllers.current.delete(key);
        setPendingByKey(/* current 只解除原命令双键的等待，不解除其他会话。 */ current => ({ ...current, [key]: false }));
      }
    }
  };
  return { pending: pendingByKey[key] === true, error: errors[key] || '', transfer };
};

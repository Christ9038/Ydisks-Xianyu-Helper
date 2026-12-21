import type { AccountDetail, ChatSession } from '../models';
import type { useConversationHandoff } from '../useConversationHandoff';

/** 标题只展示当前双键状态；命令等待由列表拥有，切换标题不会取消原操作结果。 */
export const ConversationHandoff = ({ session, account, commands }: {
  /** 实际选中的会话，包含服务器门禁。 */ session: ChatSession;
  /** 现有账号状态不受交回 AI 操作修改。 */ account?: AccountDetail;
  /** 命令生命周期属于列表，不随当前标题卸载。 */ commands: ReturnType<typeof useConversationHandoff>;
}) => {
  // pending、error、transfer 来自独立命令 Hook，不复制服务端人工门禁。
  const { pending, error, transfer } = commands;
  // state 是本地会话读接口或切换响应的唯一服务器状态。
  const state = session.handoff;
  // reason 优先展示仍存在的账号条件，不暗示交回操作启用了 Agent。
  const reason = pending ? '正在确认接管状态' : state?.paused ? `人工暂停${state.scope === 'ai' ? ' Agent / AI' : '全部自动回复'}` : account?.runtime_state !== 'online' ? '账号离线 · 自动回复不可用' : state ? '未人工暂停 · 按现有规则处理' : '接管状态不可用';
  return <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-slate-100 bg-slate-50/60 px-3 py-2 text-xs sm:px-5">
    <span className={state?.paused ? 'font-medium text-amber-700' : 'text-slate-500'}>{reason}</span>
    {!pending && state?.paused && <span className="text-slate-500">{state.resume_at ? `预计 ${new Date(state.resume_at * 1000).toLocaleString('zh-CN', { hour12: false })} 恢复` : '手动恢复'}</span>}
    <div className="ml-auto flex gap-2">
      <button type="button" disabled={pending || !state || state.explicit} onClick={/* 显式转人工不发送消息。 */ () => void transfer('human')} className="rounded-lg border border-slate-200 bg-white px-2.5 py-1.5 font-medium text-slate-700 disabled:opacity-40">转人工</button>
      <button type="button" disabled={pending || !state || !state.paused} onClick={/* 仅清除该会话人工暂停，不解除账号条件。 */ () => void transfer('ai')} className="rounded-lg bg-sky-600 px-2.5 py-1.5 font-medium text-white disabled:opacity-40">交回 AI</button>
    </div>
    {error && <span role="alert" className="w-full text-red-600">{error}</span>}
  </div>;
};

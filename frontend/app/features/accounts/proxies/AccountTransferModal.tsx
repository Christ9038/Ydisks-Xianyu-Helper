import { Loader2,X } from 'lucide-react';
import React,{ useState } from 'react';
import { createPortal } from 'react-dom';
import { DIRECT_TAB } from './ProxyTabs';
import type { AccountProxy } from './models';

// AccountTransferModalProps 描述账号转移弹窗的输入。
export interface AccountTransferModalProps {
  // accountLabel 是待转移账号的展示名。
  accountLabel: string;
  // currentTab 是账号当前所在标签页（DIRECT_TAB 或代理 ID）。
  currentTab: number;
  // proxies 是可选的目标代理。
  proxies: AccountProxy[];
  // busy 表示转移请求是否进行中。
  busy: boolean;
  // error 是上次转移失败的提示。
  error: string;
  // onSubmit 提交目标；proxyId 为 null 表示转回直连。
  onSubmit: (proxyId: number | null) => void | Promise<void>;
  // onClose 关闭弹窗（提交中不可关闭）。
  onClose: () => void;
}

// AccountTransferModal 渲染把账号转移到其他代理（或直连）的目标选择弹窗。
export const AccountTransferModal: React.FC<AccountTransferModalProps> = ({ accountLabel, currentTab, proxies, busy, error, onSubmit, onClose }) => {
  // target 是选中的目标标签页；初始选中第一个不同于当前的目标。
  const [target, setTarget] = useState<number>(currentTab === DIRECT_TAB ? (proxies[0]?.id ?? DIRECT_TAB) : DIRECT_TAB);
  // unchanged 表示目标与当前相同，此时禁用提交。
  const unchanged = target === currentTab;
  return createPortal(
    <div className="modal-overlay-centered" role="presentation">
      <div className="h-fit w-full max-w-[400px] self-center rounded-2xl bg-white shadow-modal" role="dialog" aria-modal="true" aria-label="转移账号">
        <div className="flex items-center justify-between border-b border-gray-100 px-5 py-4">
          <h3 className="text-lg font-extrabold text-gray-900">转移账号</h3>
          <button type="button" onClick={onClose} disabled={busy} aria-label="关闭" className="rounded-full p-2 text-gray-400 hover:bg-gray-100 disabled:opacity-40"><X className="h-5 w-5" /></button>
        </div>
        <div className="space-y-3 px-5 py-4 text-sm">
          <p>把 <b>{accountLabel}</b> 转移到：</p>
          <select value={target} onChange={/* 选择目标标签页。 */ event => setTarget(Number(event.target.value))} className="ios-input w-full rounded-xl px-3 py-2" aria-label="目标代理">
            <option value={DIRECT_TAB}>直连（本机 IP）</option>
            {proxies.map(/* proxy 是可选目标代理。 */ proxy => <option key={proxy.id} value={proxy.id}>{proxy.name}</option>)}
          </select>
          <p className="text-xs leading-5 text-gray-500">转移后账号会立即重启并使用新的出口 IP；若目标代理不可用，账号会停止并告警，不会回落直连。</p>
          {error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-3 py-2 text-xs text-red-700">{error}</div>}
        </div>
        <div className="flex gap-3 border-t border-gray-100 bg-gray-50/70 px-5 py-4">
          <button type="button" onClick={onClose} disabled={busy} className="flex-1 rounded-xl bg-white px-5 py-3 text-sm font-extrabold text-gray-700 ring-1 ring-gray-200 disabled:opacity-50">取消</button>
          <button type="button" disabled={busy || unchanged} onClick={/* 提交转移目标，直连标签页对应 null。 */ () => void onSubmit(target === DIRECT_TAB ? null : target)} className="ios-btn-primary flex flex-1 items-center justify-center gap-2 rounded-xl px-5 py-3 text-sm font-extrabold disabled:opacity-60">{busy ? <><Loader2 className="h-4 w-4 animate-spin" />转移中</> : '确认转移'}</button>
        </div>
      </div>
    </div>,
    document.body,
  );
};

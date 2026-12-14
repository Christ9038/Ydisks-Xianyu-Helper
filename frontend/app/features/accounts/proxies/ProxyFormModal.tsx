import { Loader2,X } from 'lucide-react';
import React,{ useState } from 'react';
import { createPortal } from 'react-dom';
import type { AccountProxy,AccountProxyInput,ProxyScheme } from './models';

// ProxyFormCandidate 是新建代理时可一并转入的账号（仅展示名称和 ID）。
export interface ProxyFormCandidate {
  // id 是账号 ID。
  id: string;
  // label 是账号展示名。
  label: string;
}

// ProxyFormModalProps 描述代理表单弹窗的输入。
export interface ProxyFormModalProps {
  // proxy 为空表示新建，否则是编辑目标。
  proxy: AccountProxy | null;
  // candidates 是新建时可勾选转入的账号。
  candidates: ProxyFormCandidate[];
  // busy 表示提交请求是否进行中。
  busy: boolean;
  // error 是上次提交失败的提示。
  error: string;
  // onSubmit 提交表单。
  onSubmit: (input: AccountProxyInput) => void | Promise<void>;
  // onClose 关闭弹窗（提交中不可关闭）。
  onClose: () => void;
}

// defaultPort 返回各协议的常见默认端口。
const defaultPort = (scheme: ProxyScheme): number => (scheme === 'socks5' ? 1080 : 8080);

// ProxyFormModal 渲染新建/编辑代理表单。密码输入框默认掩码，编辑时不回显旧密码；弹窗关闭即销毁草稿。
export const ProxyFormModal: React.FC<ProxyFormModalProps> = ({ proxy, candidates, busy, error, onSubmit, onClose }) => {
  // name 是代理名称草稿。
  const [name, setName] = useState(proxy?.name ?? '');
  // scheme 是代理协议草稿。
  const [scheme, setScheme] = useState<ProxyScheme>(proxy?.scheme ?? 'http');
  // host 是代理主机草稿。
  const [host, setHost] = useState(proxy?.host ?? '');
  // port 是端口草稿（文本，提交时校验）。
  const [port, setPort] = useState(String(proxy?.port ?? defaultPort('http')));
  // username 是认证用户名草稿。
  const [username, setUsername] = useState(proxy?.username ?? '');
  // password 是本次输入的新密码，空字符串表示保持原密码。
  const [password, setPassword] = useState('');
  // clearPassword 表示清空已保存的密码。
  const [clearPassword, setClearPassword] = useState(false);
  // selected 是新建时勾选转入的账号 ID 集合。
  const [selected, setSelected] = useState<string[]>([]);
  // localError 是前端校验提示。
  const [localError, setLocalError] = useState('');

  // submit 做基本校验后提交；端口必须是 1–65535 的整数。
  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    // portNumber 是解析后的端口。
    const portNumber = Number(port);
    if (!name.trim() || !host.trim()) return setLocalError('名称和主机不能为空');
    if (!Number.isInteger(portNumber) || portNumber < 1 || portNumber > 65535) return setLocalError('端口必须是 1–65535 的整数');
    setLocalError('');
    void onSubmit({ name, scheme, host, port: portNumber, username, password: password || undefined, clearPassword, accountIds: proxy ? undefined : selected });
  };

  // changeScheme 切换协议，并在端口仍是旧协议默认值时同步为新协议的默认端口。
  const changeScheme = (event: React.ChangeEvent<HTMLSelectElement>) => {
    // nextScheme 是新选择的协议。
    const nextScheme = event.target.value as ProxyScheme;
    if (Number(port) === defaultPort(scheme)) setPort(String(defaultPort(nextScheme)));
    setScheme(nextScheme);
  };

  // toggle 勾选或取消勾选一个待转入账号。
  const toggle = (id: string) => setSelected(/* previous 是更新前的勾选集合。 */ previous => (previous.includes(id) ? previous.filter(/* item 是已勾选账号。 */ item => item !== id) : [...previous, id]));

  return createPortal(
    <div className="modal-overlay-centered" role="presentation">
      <form onSubmit={submit} className="h-fit max-h-[90vh] w-full max-w-[460px] self-center overflow-y-auto rounded-2xl bg-white shadow-modal" role="dialog" aria-modal="true" aria-label={proxy ? '编辑代理' : '新建代理'}>
        <div className="flex items-center justify-between border-b border-gray-100 px-5 py-4">
          <h3 className="text-lg font-extrabold text-gray-900">{proxy ? '编辑代理' : '新建代理'}</h3>
          <button type="button" onClick={onClose} disabled={busy} aria-label="关闭" className="rounded-full p-2 text-gray-400 hover:bg-gray-100 disabled:opacity-40"><X className="h-5 w-5" /></button>
        </div>
        <div className="space-y-3 px-5 py-4 text-sm">
          <label className="block">名称<input value={name} onChange={/* 更新名称。 */ event => setName(event.target.value)} className="ios-input mt-1 w-full rounded-xl px-3 py-2" /></label>
          <div className="flex gap-3">
            <label className="block flex-1">协议
              <select value={scheme} onChange={changeScheme} className="ios-input mt-1 w-full rounded-xl px-3 py-2">
                <option value="http">HTTP</option><option value="https">HTTPS</option><option value="socks5">SOCKS5</option>
              </select>
            </label>
            <label className="block flex-[2]">主机<input value={host} onChange={/* 更新主机。 */ event => setHost(event.target.value)} className="ios-input mt-1 w-full rounded-xl px-3 py-2" /></label>
            <label className="block w-24">端口<input value={port} inputMode="numeric" onChange={/* 更新端口。 */ event => setPort(event.target.value)} className="ios-input mt-1 w-full rounded-xl px-3 py-2" /></label>
          </div>
          <label className="block">用户名（可选）<input value={username} autoComplete="off" onChange={/* 更新用户名。 */ event => setUsername(event.target.value)} className="ios-input mt-1 w-full rounded-xl px-3 py-2" /></label>
          <label className="block">密码（可选）
            <input type="password" value={password} autoComplete="new-password" disabled={clearPassword} placeholder={proxy?.hasPassword ? '已保存，留空表示不修改' : ''} onChange={/* 更新密码。 */ event => setPassword(event.target.value)} className="ios-input mt-1 w-full rounded-xl px-3 py-2" />
          </label>
          {proxy?.hasPassword && <label className="flex items-center gap-2 text-xs text-gray-600"><input type="checkbox" checked={clearPassword} onChange={/* 切换清空密码。 */ event => setClearPassword(event.target.checked)} />清空已保存的密码</label>}
          {!proxy && candidates.length > 0 && (
            <fieldset className="rounded-xl border border-gray-100 p-3">
              <legend className="px-1 text-xs font-bold text-gray-500">创建后转入这些账号（可选）</legend>
              <div className="max-h-40 space-y-1 overflow-y-auto">
                {candidates.map(/* candidate 是可转入的账号。 */ candidate => (
                  <label key={candidate.id} className="flex items-center gap-2 text-sm"><input type="checkbox" checked={selected.includes(candidate.id)} onChange={/* 勾选或取消勾选账号。 */ () => toggle(candidate.id)} />{candidate.label}</label>
                ))}
              </div>
            </fieldset>
          )}
          <p className="text-xs leading-5 text-gray-500">代理不可用时账号会停止运行并告警，不会回落到本机 IP 直连。修改代理参数会重启已启用的绑定账号。</p>
          {(localError || error) && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-3 py-2 text-xs text-red-700">{localError || error}</div>}
        </div>
        <div className="flex gap-3 border-t border-gray-100 bg-gray-50/70 px-5 py-4">
          <button type="button" onClick={onClose} disabled={busy} className="flex-1 rounded-xl bg-white px-5 py-3 text-sm font-extrabold text-gray-700 ring-1 ring-gray-200 disabled:opacity-50">取消</button>
          <button type="submit" disabled={busy} className="ios-btn-primary flex flex-1 items-center justify-center gap-2 rounded-xl px-5 py-3 text-sm font-extrabold disabled:opacity-60">{busy ? <><Loader2 className="h-4 w-4 animate-spin" />保存中</> : '保存'}</button>
        </div>
      </form>
    </div>,
    document.body,
  );
};

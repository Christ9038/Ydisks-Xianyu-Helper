import { Plus } from 'lucide-react';
import React from 'react';
import type { AccountProxy } from './models';

// DIRECT_TAB 是固定的“直连（本机 IP）”标签页标识；代理标签页用代理 ID（正整数）。
export const DIRECT_TAB = 0;

// ProxyTabsProps 描述标签栏需要的数据和回调。
export interface ProxyTabsProps {
  // proxies 是全部代理，每个代理一个标签页。
  proxies: AccountProxy[];
  // directCount 是直连账号数量。
  directCount: number;
  // active 是当前选中的标签页（DIRECT_TAB 或代理 ID）。
  active: number;
  // onSelect 切换标签页。
  onSelect: (tab: number) => void;
  // onCreate 打开新建代理弹窗。
  onCreate: () => void;
}

// tabClass 返回标签按钮样式，选中态与资源库页面保持一致。
const tabClass = (selected: boolean): string => `inline-flex items-center gap-2 rounded-xl px-4 py-2.5 text-sm font-bold ${selected ? 'bg-contrast text-on-contrast' : 'ios-btn-secondary '}`;

// ProxyTabs 渲染“直连 + 各代理 + 新建代理”标签栏；检测失败的代理显示红点，通过的显示绿点。
export const ProxyTabs: React.FC<ProxyTabsProps> = ({ proxies, directCount, active, onSelect, onCreate }) => (
  <div className="flex flex-wrap gap-2" role="tablist" aria-label="IP 代理分组">
    <button type="button" role="tab" aria-selected={active === DIRECT_TAB} onClick={/* 切换到直连标签页。 */ () => onSelect(DIRECT_TAB)} className={tabClass(active === DIRECT_TAB)}>
      直连（本机 IP）<span className="text-xs opacity-70">{directCount}</span>
    </button>
    {proxies.map(/* proxy 是当前代理。 */ proxy => (
      <button key={proxy.id} type="button" role="tab" aria-selected={active === proxy.id} onClick={/* 切换到该代理标签页。 */ () => onSelect(proxy.id)} className={tabClass(active === proxy.id)}>
        {proxy.lastCheck.checkedAt > 0 && <span aria-hidden className={`h-2 w-2 rounded-full ${proxy.lastCheck.ok ? 'bg-emerald-500' : 'bg-red-500'}`} />}
        {proxy.name}<span className="text-xs opacity-70">{proxy.accountIds.length}</span>
      </button>
    ))}
    <button type="button" onClick={onCreate} className="inline-flex items-center gap-1.5 rounded-xl border border-dashed border-gray-300 px-4 py-2.5 text-sm font-bold text-gray-600 hover:bg-gray-50"><Plus className="h-4 w-4" />新建代理</button>
  </div>
);

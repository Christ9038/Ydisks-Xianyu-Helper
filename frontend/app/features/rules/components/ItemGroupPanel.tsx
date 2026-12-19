import { AlertCircle, Edit, Trash2 } from 'lucide-react';
import React, { useEffect } from 'react';
import { ITEM_GROUP_NAME_MAX_LENGTH, itemGroupProtocolLabel, useItemGroups } from '../itemGroups';
import type { ItemGroup } from '../api';
import AgentConfigFields from './AgentConfigFields';
import Toast from './Toast';

// ITEM_GROUP_TOAST_MS 是操作提示的自动消失时长（毫秒）。
const ITEM_GROUP_TOAST_MS = 2500;

/** ItemGroupPanelProps 描述商品分组 Agent 配置面板需要的账号上下文。 */
interface ItemGroupPanelProps {
  /** accountID 是规则页当前选择的账号；空串表示全部账号，此时不展示分组（全局面板已提示选择账号）。 */
  accountID: string;
}

/**
 * ItemGroupPanel 只配置每个商品分组调用的 Agent；分组与成员在商品页以标签方式管理。
 * 未分组商品走上方账号全局 Agent；分组未配置 Agent 时组内商品同样走全局配置，配好后才走分组。
 */
const ItemGroupPanel: React.FC<ItemGroupPanelProps> = ({ accountID }) => {
  // panel 汇总分组列表、Agent 配置草稿和异步动作；请求取消与过期丢弃由 Hook 负责。
  const panel = useItemGroups(accountID);
  // groups、draft、toast 是服务端分组、编辑草稿与操作提示。
  const { groups, draft, toast, dismissToast } = panel;

  useEffect(/* 当前副作用在出现提示后定时清除，卸载或提示变化时清理计时器。 */ () => {
    if (!toast) return;
    // timer 是提示自动消失的计时器。
    const timer = window.setTimeout(dismissToast, ITEM_GROUP_TOAST_MS);
    return /* 当前回调清理未触发的提示计时器。 */ () => window.clearTimeout(timer);
  }, [toast, dismissToast]);

  if (!accountID) return null;

  // handleDelete 删除分组前先确认，说明组内商品将回到未分组、Agent 配置一并删除；group 是要删除的分组。
  const handleDelete = (group: ItemGroup) => {
    if (window.confirm(`确定删除分组“${group.name || '未命名分组'}”吗？组内商品将回到未分组状态，走全局 Agent，该分组的 Agent 配置也会一并删除。`)) {
      void panel.remove(group);
    }
  };

  return (
    <section className="bg-white rounded-xl border border-gray-100 p-6 shadow-sm space-y-5">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-lg font-extrabold text-gray-900">商品分组 Agent</h2>
      </div>

      <div className="flex items-start gap-2 text-sm text-blue-700 bg-blue-50 px-4 py-2 rounded-xl">
        <AlertCircle className="w-4 h-4 mt-0.5 shrink-0" />
        <span>
          分组与成员在商品页管理，这里只配置每个分组调用的 Agent。未分组商品走上方的全局 Agent；
          分组禁用时，该组商品不走 Agent（也不会回退到全局 Agent）。
        </span>
      </div>

      {panel.loadError && (
        <div className="text-sm text-red-600 bg-red-50 px-4 py-2 rounded-xl flex items-center justify-between gap-3">
          <span>加载分组失败：{panel.loadError}</span>
          <button type="button" onClick={/* 当前回调重新读取分组列表。 */ () => void panel.reload()} className="font-bold underline">重试</button>
        </div>
      )}

      {panel.loading && groups.length === 0 && !panel.loadError && (
        <div className="text-center py-10 text-gray-400">加载中…</div>
      )}
      {!panel.loading && groups.length === 0 && !panel.loadError && (
        <div className="text-center py-10 text-gray-400">暂无商品分组。请先到商品页新建分组并勾选商品加入，再回来配置该分组的 Agent；未分组商品走全局 Agent。</div>
      )}

      {groups.length > 0 && (
        <div className="space-y-3">
          {groups.map(/* group 是列表中的一个商品分组。 */ group => (
            <div key={group.id} className="flex flex-col md:flex-row md:items-center justify-between gap-3 p-4 rounded-2xl border border-gray-100 bg-surface-subtle">
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-bold text-gray-900 truncate">{group.name || '未命名分组'}</span>
                  <span className={`px-2 py-0.5 rounded-lg text-xs font-bold ${group.enabled ? 'bg-green-50 text-green-700' : 'bg-gray-100 text-gray-500'}`}>{group.enabled ? '已启用' : '已禁用'}</span>
                  <span className="px-2 py-0.5 rounded-lg text-xs font-bold bg-blue-50 text-blue-700">{itemGroupProtocolLabel(group.protocol)}</span>
                  <span className="text-xs font-bold text-gray-400">{group.item_ids.length} 件商品</span>
                </div>
                <div className="mt-1 text-xs text-gray-400 truncate">{group.endpoint_url || '未填写 Agent 地址'}</div>
              </div>
              <div className="flex items-center gap-2 shrink-0">
                <button type="button" onClick={/* 当前回调打开该分组的 Agent 配置编辑器。 */ () => panel.openEdit(group)} disabled={panel.submitting || draft !== null} className="px-4 py-2 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-700 text-sm font-bold flex items-center gap-1.5 disabled:opacity-50">
                  <Edit className="w-4 h-4" />配置 Agent
                </button>
                <button type="button" onClick={/* 当前回调确认后删除该分组。 */ () => handleDelete(group)} disabled={panel.submitting} className="p-2 text-gray-400 hover:text-red-500 hover:bg-red-50 rounded-xl transition-colors disabled:opacity-50" title="删除分组" aria-label={`删除分组 ${group.name || '未命名分组'}`}>
                  <Trash2 className="w-4 h-4" />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {draft && (
        <div className="rounded-2xl border border-gray-200 p-4 space-y-5">
          <h3 className="font-extrabold text-gray-900">配置分组 Agent</h3>

          <div>
            <label htmlFor="item-group-name" className="block text-sm font-bold text-gray-700 mb-2">分组名称</label>
            <input id="item-group-name" value={draft.name} maxLength={ITEM_GROUP_NAME_MAX_LENGTH} disabled={panel.submitting} onChange={/* 当前回调更新分组名称。 */ event => panel.updateDraft({ name: event.target.value })} className="w-full ios-input px-4 py-3 rounded-xl" placeholder="例如：领克签到" autoComplete="off" />
          </div>

          <AgentConfigFields
            form={draft.form}
            tokenConfigured={draft.tokenConfigured}
            disabled={panel.submitting}
            idPrefix="item-group"
            enabledLabel="启用该分组 Agent"
            tokenAriaLabel="分组访问令牌"
            onUpdate={panel.updateForm}
            onTokenValueChange={panel.setTokenValue}
            onBeginReplaceToken={panel.beginReplaceToken}
            onMarkClearToken={panel.markClearToken}
            onKeepToken={panel.keepToken}
          />

          <div className="flex justify-end gap-3">
            <button type="button" onClick={panel.closeEditor} disabled={panel.submitting} className="px-5 py-3 rounded-2xl font-bold bg-gray-100 hover:bg-gray-200 text-gray-700 disabled:opacity-50">取消</button>
            <button type="button" onClick={/* 当前回调保存分组 Agent 配置，不触碰组内成员。 */ () => void panel.save()} disabled={panel.submitting} className="ios-btn-primary px-6 py-3 rounded-2xl font-extrabold disabled:opacity-50">{panel.submitting ? '保存中…' : '保存 Agent 配置'}</button>
          </div>
        </div>
      )}

      <Toast toast={toast} />
    </section>
  );
};

export default ItemGroupPanel;

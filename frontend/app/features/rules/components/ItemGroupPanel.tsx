import { AlertCircle, Edit, Plus, Trash2 } from 'lucide-react';
import React, { useEffect, useState } from 'react';
import { ITEM_GROUP_NAME_MAX_LENGTH, itemGroupMoveWarnings, itemGroupProtocolLabel, useItemGroups } from '../itemGroups';
import type { ItemGroup } from '../api';
import AgentConfigFields from './AgentConfigFields';
import Toast from './Toast';

// ITEM_GROUP_TOAST_MS 是操作提示的自动消失时长（毫秒）。
const ITEM_GROUP_TOAST_MS = 2500;

/** ItemGroupPanelProps 描述商品分组面板需要的账号上下文。 */
interface ItemGroupPanelProps {
  /** accountID 是规则页当前选择的账号；空串表示全部账号，此时不展示分组（全局面板已提示选择账号）。 */
  accountID: string;
}

/**
 * ItemGroupPanel 管理账号的商品分组：每组可配置自己的 Agent，组内商品走该组配置。
 * 未分组商品走上方账号全局 Agent；分组禁用时组内商品不走 Agent，也不回退全局配置。
 */
const ItemGroupPanel: React.FC<ItemGroupPanelProps> = ({ accountID }) => {
  // panel 汇总分组列表、商品候选、编辑草稿和异步动作；请求取消与过期丢弃由 Hook 负责。
  const panel = useItemGroups(accountID);
  // groups、items、draft、toast 是服务端分组、商品候选、编辑草稿与操作提示。
  const { groups, items, draft, toast, dismissToast } = panel;
  // searchText 是编辑器内按商品标题或 ID 过滤候选的本地搜索文本，不触发网络请求。
  const [searchText, setSearchText] = useState('');

  useEffect(/* 当前副作用在出现提示后定时清除，卸载或提示变化时清理计时器。 */ () => {
    if (!toast) return;
    // timer 是提示自动消失的计时器。
    const timer = window.setTimeout(dismissToast, ITEM_GROUP_TOAST_MS);
    return /* 当前回调清理未触发的提示计时器。 */ () => window.clearTimeout(timer);
  }, [toast, dismissToast]);

  if (!accountID) return null;

  // ownerByItemID 记录每件商品当前所属的其他分组，用于勾选时提示保存后将移动；正在编辑的分组不算占用。
  const ownerByItemID = new Map<string, ItemGroup>();
  for (const /* group 是服务端当前的一个分组。 */ group of groups) {
    if (draft && group.id === draft.id) continue;
    for (const /* itemID 是该分组内的一件商品标识。 */ itemID of group.item_ids) {
      if (!ownerByItemID.has(itemID)) ownerByItemID.set(itemID, group);
    }
  }

  // itemTitleByID 把商品标识还原为可读标题，用于移动提示文案。
  const itemTitleByID = new Map<string, string>();
  for (const /* item 是当前账号的一件本地商品候选。 */ item of items) {
    itemTitleByID.set(item.item_id, item.item_title || item.item_id);
  }

  // searchKeyword 是归一化后的本地搜索关键词。
  const searchKeyword = searchText.trim().toLowerCase();
  // filteredItems 是按搜索关键词在本地过滤后的商品候选。
  const filteredItems = searchKeyword
    ? items.filter(/* item 是当前待匹配搜索关键词的商品候选。 */ item => (item.item_title || '').toLowerCase().includes(searchKeyword) || item.item_id.toLowerCase().includes(searchKeyword))
    : items;
  // missingSelectedIDs 是草稿已选但不在本地商品候选中的标识（商品未同步或已下架），仍需展示以便取消勾选。
  const missingSelectedIDs = draft
    ? draft.itemIDs.filter(/* itemID 是草稿已选的一件商品标识。 */ itemID => !itemTitleByID.has(itemID))
    : [];
  // moveWarnings 是保存草稿时会从其他分组移走的商品清单。
  const moveWarnings = draft ? itemGroupMoveWarnings(groups, draft) : [];

  // handleOpenCreate 打开新建编辑器并清空商品搜索文本。
  const handleOpenCreate = () => {
    setSearchText('');
    panel.openCreate();
  };

  // handleOpenEdit 打开已有分组编辑器并清空商品搜索文本；group 是要编辑的分组。
  const handleOpenEdit = (group: ItemGroup) => {
    setSearchText('');
    panel.openEdit(group);
  };

  // handleDelete 删除分组前先确认，说明组内商品将回到未分组状态；group 是要删除的分组。
  const handleDelete = (group: ItemGroup) => {
    if (window.confirm(`确定删除分组“${group.name || '未命名分组'}”吗？组内商品将回到未分组状态，走全局 Agent。`)) {
      void panel.remove(group);
    }
  };

  return (
    <section className="bg-white rounded-xl border border-gray-100 p-6 shadow-sm space-y-5">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-lg font-extrabold text-gray-900">商品分组</h2>
        <button type="button" onClick={handleOpenCreate} disabled={panel.loading || panel.submitting || draft !== null} className="ios-btn-primary px-4 py-2.5 rounded-xl text-sm font-extrabold flex items-center gap-1.5 disabled:opacity-50">
          <Plus className="w-4 h-4" />新建分组
        </button>
      </div>

      <div className="flex items-start gap-2 text-sm text-blue-700 bg-blue-50 px-4 py-2 rounded-xl">
        <AlertCircle className="w-4 h-4 mt-0.5 shrink-0" />
        <span>
          每组可以配置自己的 Agent，组内商品的买家消息走该组配置。未分组商品走上方的全局 Agent；
          分组禁用时，该组商品不走 Agent（也不会回退到全局 Agent）。一件商品只能属于一个分组，保存到新组时会从原组移出。
        </span>
      </div>

      {panel.loadError && (
        <div className="text-sm text-red-600 bg-red-50 px-4 py-2 rounded-xl flex items-center justify-between gap-3">
          <span>加载分组失败：{panel.loadError}</span>
          <button type="button" onClick={/* 当前回调重新读取分组与商品。 */ () => void panel.reload()} className="font-bold underline">重试</button>
        </div>
      )}
      {panel.itemsError && (
        <div className="text-sm text-amber-700 bg-amber-50 px-4 py-2 rounded-xl">{panel.itemsError}</div>
      )}

      {panel.loading && groups.length === 0 && !panel.loadError && (
        <div className="text-center py-10 text-gray-400">加载中…</div>
      )}
      {!panel.loading && groups.length === 0 && !panel.loadError && (
        <div className="text-center py-10 text-gray-400">暂无商品分组，全部商品走全局 Agent</div>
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
                <button type="button" onClick={/* 当前回调打开该分组的编辑器。 */ () => handleOpenEdit(group)} disabled={panel.submitting || draft !== null} className="px-4 py-2 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-700 text-sm font-bold flex items-center gap-1.5 disabled:opacity-50">
                  <Edit className="w-4 h-4" />编辑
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
          <h3 className="font-extrabold text-gray-900">{draft.id ? '编辑分组' : '新建分组'}</h3>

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

          <div>
            <span className="block text-sm font-bold text-gray-700 mb-2">组内商品（已选 {draft.itemIDs.length} 件）</span>
            <input
              type="text"
              value={searchText}
              onChange={/* 当前回调记录商品搜索文本，过滤只在本地候选上进行。 */ event => setSearchText(event.target.value)}
              placeholder="搜索本地商品标题或商品 ID"
              aria-label="搜索组内商品"
              className="w-full ios-input px-4 py-3 rounded-xl mb-3"
            />
            <div className="max-h-64 overflow-y-auto rounded-xl border border-gray-100 divide-y divide-gray-50">
              {filteredItems.length === 0 && missingSelectedIDs.length === 0 && (
                <div className="px-4 py-8 text-center text-sm text-gray-400">
                  {items.length === 0 ? '暂无本地商品，请先在商品页同步商品后再分组' : '没有匹配的本地商品'}
                </div>
              )}
              {filteredItems.map(/* item 是编辑器中的一件商品候选。 */ item => {
                // owner 是该商品当前所属的其他分组，未被占用时为空。
                const owner = ownerByItemID.get(item.item_id);
                // checked 表示该商品是否已选入草稿。
                const checked = draft.itemIDs.includes(item.item_id);
                return (
                  <label key={item.item_id} className="flex items-start gap-3 px-4 py-3 text-sm cursor-pointer hover:bg-gray-50">
                    <input
                      type="checkbox"
                      checked={checked}
                      disabled={panel.submitting}
                      onChange={/* 当前回调勾选或取消勾选该商品。 */ event => panel.toggleItem(item.item_id, event.target.checked)}
                      className="mt-0.5 w-4 h-4 shrink-0"
                    />
                    <span className="min-w-0">
                      <span className="block font-bold text-gray-800 truncate">{item.item_title || item.item_id}</span>
                      <span className="block text-xs text-gray-400">ID：{item.item_id}</span>
                      {owner && <span className="block text-xs font-bold text-amber-600">当前在「{owner.name || '未命名分组'}」组，保存后将移动到本组</span>}
                    </span>
                  </label>
                );
              })}
              {missingSelectedIDs.map(/* itemID 是已选但不在本地候选中的商品标识。 */ itemID => (
                <label key={itemID} className="flex items-start gap-3 px-4 py-3 text-sm cursor-pointer hover:bg-gray-50">
                  <input
                    type="checkbox"
                    checked
                    disabled={panel.submitting}
                    onChange={/* 当前回调取消勾选该未同步商品。 */ event => panel.toggleItem(itemID, event.target.checked)}
                    className="mt-0.5 w-4 h-4 shrink-0"
                  />
                  <span className="min-w-0">
                    <span className="block font-bold text-gray-800 truncate">未同步到本地的商品</span>
                    <span className="block text-xs text-gray-400">ID：{itemID}</span>
                  </span>
                </label>
              ))}
            </div>
          </div>

          {moveWarnings.length > 0 && (
            <div className="text-sm text-amber-700 bg-amber-50 px-4 py-3 rounded-xl">
              以下商品当前属于其他分组，保存后将移动到本组：
              {moveWarnings.map(/* warning 是一条将被移动商品的提示。 */ warning => (
                <span key={warning.itemID} className="block mt-1">
                  {itemTitleByID.get(warning.itemID) || warning.itemID}（ID：{warning.itemID}，原分组「{warning.fromGroupName}」）
                </span>
              ))}
            </div>
          )}

          <div className="flex justify-end gap-3">
            <button type="button" onClick={panel.closeEditor} disabled={panel.submitting} className="px-5 py-3 rounded-2xl font-bold bg-gray-100 hover:bg-gray-200 text-gray-700 disabled:opacity-50">取消</button>
            <button type="button" onClick={/* 当前回调保存分组配置与商品集合。 */ () => void panel.save()} disabled={panel.submitting} className="ios-btn-primary px-6 py-3 rounded-2xl font-extrabold disabled:opacity-50">{panel.submitting ? '保存中…' : '保存分组'}</button>
          </div>
        </div>
      )}

      <Toast toast={toast} />
    </section>
  );
};

export default ItemGroupPanel;

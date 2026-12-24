import { Edit,MoreHorizontal,Plus,Trash2 } from 'lucide-react';
import React,{ useState } from 'react';
import type { Item,ItemGroupSummary } from '../api';
import { assignItemsGroupBatch,createItemGroup,deleteItemGroup,itemErrorMessage,renameItemGroup } from '../api';
import { applyItemGroupBatchAssignment,confirmItemGroupMove,itemSelectionKey,matchesItemGroupFilter,type ItemGroupTabFilter } from '../itemGroups';

// ItemGroupToolbarProps 描述分组标签栏与批量操作条依赖的页面状态和回调。
export interface ItemGroupToolbarProps {
  /** 全部商品，用于从勾选键还原已选商品。 */
  items: Item[];
  /** 只按账号筛选后的商品，分组标签件数以它为口径。 */
  scopedItems: Item[];
  /** 当前全部筛选条件下的可见商品，供全选框使用。 */
  visibleItems: Item[];
  /** 当前用户的商品分组。 */
  groups: ItemGroupSummary[];
  /** 写入服务端确认后的分组列表。 */
  onGroupsChange: React.Dispatch<React.SetStateAction<ItemGroupSummary[]>>;
  /** 重新读取服务端分组；失败时抛出。 */
  onRefresh: () => Promise<void>;
  /** 当前分组标签筛选。 */
  tab: ItemGroupTabFilter;
  /** 切换分组标签筛选。 */
  onTabChange: (tab: ItemGroupTabFilter) => void;
  /** 批量勾选的商品键（账号-商品）。 */
  selectedKeys: ReadonlySet<string>;
  /** 替换勾选集合。 */
  onSelectedKeysChange: (keys: ReadonlySet<string>) => void;
  /** 全选或取消全选给定商品。 */
  onToggleItems: (items: Item[], checked: boolean) => void;
  /** 打开当前分组的添加商品弹窗。 */
  onAddItems: () => void;
}

// ItemGroupToolbar 渲染分组标签、分组增删改名与批量改组操作；请求结果经回调写回页面状态。
const ItemGroupToolbar: React.FC<ItemGroupToolbarProps> = ({ items, scopedItems, visibleItems, groups, onGroupsChange, onRefresh: refreshItemGroups, tab, onTabChange, selectedKeys, onSelectedKeysChange, onToggleItems, onAddItems }) => {
  // batchTargetGroupId 是批量操作条选中的目标分组，空串表示尚未选择。
  const [batchTargetGroupId, setBatchTargetGroupId] = useState('');
  // batchAssigning 表示批量改组请求在途，期间禁用批量操作按钮防重复提交。
  const [batchAssigning, setBatchAssigning] = useState(false);
  // groupFormMode 是分组管理表单状态：空串关闭，create 新建标签，rename 重命名当前分组标签。
  const [groupFormMode, setGroupFormMode] = useState<'' | 'create' | 'rename'>('');
  // groupFormName 是新建或重命名表单中的分组名称草稿。
  const [groupFormName, setGroupFormName] = useState('');
  // groupActionBusy 表示新建、重命名或删除分组请求在途，期间禁用分组管理按钮。
  const [groupActionBusy, setGroupActionBusy] = useState(false);
  // groupMenuKey 是当前展开改名/删除菜单的分组标识，空串表示菜单关闭。
  const [groupMenuKey, setGroupMenuKey] = useState('');
  // countForGroupTab 计算某个分组标签筛选下的商品件数，口径与点击标签后的列表一致（不含规则筛选）。
  const countForGroupTab = (filter: ItemGroupTabFilter) => scopedItems.filter(/* item 是待计入标签件数的商品。 */ item => matchesItemGroupFilter(item, groups, filter)).length;
  // selectedGroup 是当前选中分组标签对应的分组，未选具体分组或分组已被删时为空。
  const selectedGroup = tab.kind === 'group'
    ? groups.find(/* group 是分组列表中的一个分组。 */ group => group.id === tab.groupId) ?? null
    : null;
  // selectedItems 是勾选集合中仍存在于商品列表的商品，列表刷新后失效的键不计入。
  const selectedItems = items.filter(/* item 是待判断是否被勾选的商品。 */ item => selectedKeys.has(itemSelectionKey(item)));
  // effectiveBatchTargetGroupId 是校验仍在分组中的批量目标，失效时回到未选择；已选商品可跨账号。
  const effectiveBatchTargetGroupId = groups.some(/* group 是批量目标候选分组。 */ group => group.id === batchTargetGroupId) ? batchTargetGroupId : '';
  // allVisibleSelected 表示当前筛选出的商品已全部勾选，用于全选框状态。
  const allVisibleSelected = visibleItems.length > 0 && visibleItems.every(/* item 是当前筛选出的一件商品。 */ item => selectedKeys.has(itemSelectionKey(item)));

  // refreshAfterWrite 在分组写操作已成功后刷新分组；done 是已完成动作的说明，刷新失败单独提示，避免用户重复提交。
  const refreshAfterWrite = async (done: string): Promise<void> => {
    try {
      await refreshItemGroups();
    } catch (failure /* failure 是刷新分组失败原因。 */) {
      console.error('刷新商品分组失败:', failure);
      alert(`${done}，但分组列表刷新失败，请手动刷新页面，不要重复提交`);
    }
  };

  // openCreateGroup 打开新建分组表单，只填组名，不选账号。
  const openCreateGroup = () => {
    setGroupFormName('');
    setGroupFormMode('create');
  };

  // handleCreateGroup 新建分组标签后刷新分组；成功后切到新分组标签，失败提示且不改展示。
  const handleCreateGroup = async () => {
    // name 是裁剪后的新分组名称，空名称不发请求。
    const name = groupFormName.trim();
    if (!name) { alert('请填写分组名称'); return; }
    setGroupActionBusy(true);
    try {
      // created 是服务端确认的新建分组摘要，用于刷新后切到该标签。
      const created = await createItemGroup(name);
      setGroupFormMode('');
      await refreshAfterWrite('分组已创建');
      if (created.id) {
        onTabChange({ kind: 'group', groupId: created.id });
      }
    } catch (failure /* failure 是新建分组或刷新分组失败原因。 */) {
      alert(itemErrorMessage(failure, '新建分组失败，请重试'));
    } finally {
      setGroupActionBusy(false);
    }
  };

  // openRenameGroup 切到指定分组标签并打开重命名表单预填组名；groupId、groupName 标识该分组。
  const openRenameGroup = (groupId: string, groupName: string) => {
    onTabChange({ kind: 'group', groupId });
    setGroupMenuKey('');
    setGroupFormName(groupName);
    setGroupFormMode('rename');
  };

  // handleRenameGroup 重命名当前选中的分组标签后刷新分组，失败提示且不改展示。
  const handleRenameGroup = async () => {
    if (tab.kind !== 'group') return;
    // name 是裁剪后的新名称，空名称不发请求。
    const name = groupFormName.trim();
    if (!name) { alert('请填写分组名称'); return; }
    setGroupActionBusy(true);
    try {
      await renameItemGroup(tab.groupId, name);
      setGroupFormMode('');
      await refreshAfterWrite('分组已重命名');
    } catch (failure /* failure 是重命名或刷新分组失败原因。 */) {
      alert(itemErrorMessage(failure, '重命名分组失败，请重试'));
    } finally {
      setGroupActionBusy(false);
    }
  };

  // handleDeleteGroup 删除指定分组标签：组内商品回未分组；成功后刷新并回到全部商品。
  const handleDeleteGroup = async (groupId: string, groupName: string) => {
    if (!window.confirm(`确定删除分组“${groupName || '未命名分组'}”吗？组内商品将回到未分组状态。`)) return;
    setGroupActionBusy(true);
    setGroupMenuKey('');
    try {
      await deleteItemGroup(groupId);
      onTabChange({ kind: 'all' });
      setGroupFormMode('');
      setBatchTargetGroupId('');
      await refreshAfterWrite('分组已删除');
    } catch (failure /* failure 是删除分组或刷新分组失败原因。 */) {
      alert(itemErrorMessage(failure, '删除分组失败，请重试'));
    } finally {
      setGroupActionBusy(false);
    }
  };

  // handleBatchAssign 把已选商品批量加入目标分组（空串为移出），已选可跨账号；
  // 成功后本地同步成员并清空选择，失败提示且不改展示。
  const handleBatchAssign = async (targetGroupId: string) => {
    if (selectedItems.length === 0 || batchAssigning) return;
    // moving 是本批要改组的商品组合，账号与商品标识成对提交。
    const moving = selectedItems.map(/* item 是本批要改组的一件商品。 */ item => ({ cookieId: item.cookie_id, itemId: item.item_id }));
    if (targetGroupId && !confirmItemGroupMove(groups, moving, targetGroupId)) return;
    setBatchAssigning(true);
    try {
      await assignItemsGroupBatch(moving, targetGroupId);
      onGroupsChange(/* current 是批量改组前的分组列表。 */ current => applyItemGroupBatchAssignment(current, moving, targetGroupId));
      onSelectedKeysChange(new Set());
      setBatchTargetGroupId('');
    } catch (failure /* failure 是批量改组失败原因。 */) {
      alert(itemErrorMessage(failure, '批量改组失败，请重试'));
      // 分批提交可能已部分生效，重读分组；重读失败时保留现有展示。
      await refreshItemGroups().catch(/* 改组失败已提示，忽略重读错误。 */ () => undefined);
    } finally {
      setBatchAssigning(false);
    }
  };

  return (
      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-2" role="group" aria-label="商品分组标签">
          <span className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">商品分组</span>
          <button type="button" aria-pressed={tab.kind === 'all'} onClick={/* 点击回到全部商品并回到列表第一页。 */ () => { onTabChange({ kind: 'all' }); setGroupFormMode(''); }}
            className={`rounded-full px-3.5 py-1.5 text-xs font-extrabold transition-colors ${tab.kind === 'all' ? 'bg-brand text-white' : 'bg-gray-100 text-gray-600 hover:bg-gray-200'}`}>
            全部商品（{countForGroupTab({ kind: 'all' })}）
          </button>
          <button type="button" aria-pressed={tab.kind === 'ungrouped'} onClick={/* 点击只看未分组商品并回到列表第一页。 */ () => { onTabChange({ kind: 'ungrouped' }); setGroupFormMode(''); }}
            className={`rounded-full px-3.5 py-1.5 text-xs font-extrabold transition-colors ${tab.kind === 'ungrouped' ? 'bg-brand text-white' : 'bg-gray-100 text-gray-600 hover:bg-gray-200'}`}>
            未分组（{countForGroupTab({ kind: 'ungrouped' })}）
          </button>
          {groups.map(/* group 是标签栏中的一个分组标签。 */ group => {
            // tabFilter 是点击该标签后应用的分组筛选。
            const tabFilter: ItemGroupTabFilter = { kind: 'group', groupId: group.id };
            // tabSelected 表示该标签是否为当前筛选。
            const tabSelected = tab.kind === 'group' && tab.groupId === group.id;
            return (
              <span key={group.id} className="relative inline-flex items-center">
                <button type="button" aria-pressed={tabSelected}
                  onClick={/* 点击按该分组筛选商品并回到列表第一页。 */ () => { onTabChange(tabFilter); setGroupFormMode(''); setGroupMenuKey(''); }}
                  onContextMenu={/* 右键该标签打开改名/删除菜单，不触发浏览器菜单。 */ event => { event.preventDefault(); setGroupMenuKey(group.id); }}
                  className={`rounded-full py-1.5 pl-3.5 pr-7 text-xs font-extrabold transition-colors ${tabSelected ? 'bg-brand text-white' : 'bg-gray-100 text-gray-600 hover:bg-gray-200'}`}>
                  {group.name || '未命名分组'}（{countForGroupTab(tabFilter)}）
                </button>
                <button type="button" aria-label={`分组菜单：${group.name || '未命名分组'}`} aria-haspopup="menu" aria-expanded={groupMenuKey === group.id}
                  onClick={/* 点击展开或收起该分组的改名/删除菜单。 */ () => setGroupMenuKey(groupMenuKey === group.id ? '' : group.id)}
                  className={`absolute right-1 rounded-full p-0.5 ${tabSelected ? 'text-white/80 hover:text-white' : 'text-gray-400 hover:text-gray-600'}`}>
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>
                {groupMenuKey === group.id && (
                  <span role="menu" className="absolute left-0 top-full z-20 mt-1 w-32 rounded-xl bg-white py-1 shadow-lg ring-1 ring-gray-200">
                    <button type="button" role="menuitem" disabled={groupActionBusy}
                      onClick={/* 点击打开该分组的重命名表单。 */ () => openRenameGroup(group.id, group.name)}
                      className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-xs font-bold text-gray-700 hover:bg-gray-50 disabled:opacity-50">
                      <Edit className="h-3.5 w-3.5" />重命名
                    </button>
                    <button type="button" role="menuitem" disabled={groupActionBusy}
                      onClick={/* 点击确认后删除该分组，组内商品回未分组。 */ () => void handleDeleteGroup(group.id, group.name)}
                      className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-xs font-bold text-red-600 hover:bg-red-50 disabled:opacity-50">
                      <Trash2 className="h-3.5 w-3.5" />删除分组
                    </button>
                  </span>
                )}
              </span>
            );
          })}
          <button type="button" disabled={groupActionBusy} onClick={openCreateGroup}
            className="inline-flex items-center gap-1 rounded-full bg-gray-100 px-3.5 py-1.5 text-xs font-extrabold text-gray-700 transition-colors hover:bg-gray-200 disabled:opacity-50">
            <Plus className="h-3.5 w-3.5" />新建分组
          </button>
          {selectedGroup && (
            <button type="button" onClick={onAddItems}
              className="inline-flex items-center gap-1 rounded-full bg-brand px-3.5 py-1.5 text-xs font-extrabold text-white transition-colors hover:bg-brand-highlight">
              <Plus className="h-3.5 w-3.5" />添加商品
            </button>
          )}
        </div>

        {groupFormMode === 'create' && (
          <div className="flex flex-wrap items-end gap-3 rounded-2xl bg-gray-50 px-4 py-3">
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-group-create-name" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">分组名称</label>
              <input id="item-group-create-name" aria-label="新建分组名称" autoFocus className="ios-input w-full rounded-xl px-4 py-2.5 text-sm" placeholder="输入分组名称" maxLength={64} value={groupFormName}
                onChange={/* event 是新建分组名称输入事件。 */ event => setGroupFormName(event.target.value)}
                onKeyDown={/* event 是名称输入框按键事件，回车直接创建分组。 */ event => { if (event.key === 'Enter') { event.preventDefault(); void handleCreateGroup(); } }} />
            </div>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击提交新建分组标签。 */ () => void handleCreateGroup()}
              className="ios-btn-primary rounded-xl px-5 py-2.5 text-sm font-extrabold disabled:opacity-50">{groupActionBusy ? '创建中…' : '创建分组'}</button>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击关闭新建分组表单。 */ () => setGroupFormMode('')}
              className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">取消</button>
          </div>
        )}

        {groupFormMode === 'rename' && selectedGroup && (
          <div className="flex flex-wrap items-end gap-3 rounded-2xl bg-gray-50 px-4 py-3">
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-group-rename-name" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">分组名称</label>
              <input id="item-group-rename-name" aria-label="重命名分组名称" autoFocus className="ios-input w-full rounded-xl px-4 py-2.5 text-sm" maxLength={64} value={groupFormName}
                onChange={/* event 是重命名分组名称输入事件。 */ event => setGroupFormName(event.target.value)}
                onKeyDown={/* event 是名称输入框按键事件，回车直接保存新名称。 */ event => { if (event.key === 'Enter') { event.preventDefault(); void handleRenameGroup(); } }} />
            </div>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击提交分组新名称。 */ () => void handleRenameGroup()}
              className="ios-btn-primary rounded-xl px-5 py-2.5 text-sm font-extrabold disabled:opacity-50">{groupActionBusy ? '保存中…' : '保存名称'}</button>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击关闭重命名表单。 */ () => setGroupFormMode('')}
              className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">取消</button>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-3">
          <label className="inline-flex cursor-pointer items-center gap-2 text-xs font-extrabold text-gray-600">
            <input type="checkbox" aria-label="全选当前筛选商品" checked={allVisibleSelected} disabled={visibleItems.length === 0}
              onChange={/* event 是全选框变化事件，checked 决定全选或取消当前筛选商品。 */ event => onToggleItems(visibleItems, event.target.checked)} className="h-4 w-4" />
            全选当前筛选商品
          </label>
          {selectedItems.length > 0 && (
            <>
              <span className="text-xs font-extrabold text-gray-700">已选 {selectedItems.length} 件</span>
              <select aria-label="批量目标分组" className="ios-input rounded-xl px-3 py-2 text-sm" value={effectiveBatchTargetGroupId} disabled={batchAssigning}
                onChange={/* event 是批量目标分组下拉的选择事件。 */ event => setBatchTargetGroupId(event.target.value)}>
                <option value="">选择目标分组</option>
                {groups.map(/* group 是可选的分组。 */ group => (
                  <option key={group.id} value={group.id}>{group.name || '未命名分组'}</option>
                ))}
              </select>
              <button type="button" disabled={!effectiveBatchTargetGroupId || batchAssigning}
                onClick={/* 点击把已选商品批量加入目标分组。 */ () => void handleBatchAssign(effectiveBatchTargetGroupId)}
                className="ios-btn-primary rounded-xl px-4 py-2 text-xs font-extrabold disabled:opacity-50">{batchAssigning ? '处理中…' : '加入分组'}</button>
              <button type="button" disabled={batchAssigning}
                onClick={/* 点击把已选商品批量移出全部分组。 */ () => void handleBatchAssign('')}
                className="rounded-xl bg-gray-100 px-4 py-2 text-xs font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">移出分组</button>
              <button type="button" disabled={batchAssigning} onClick={/* 点击清空全部勾选与批量目标。 */ () => { onSelectedKeysChange(new Set()); setBatchTargetGroupId(''); }}
                className="rounded-xl bg-gray-100 px-4 py-2 text-xs font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">清空选择</button>
            </>
          )}
        </div>
      </div>
  );
};

export default ItemGroupToolbar;

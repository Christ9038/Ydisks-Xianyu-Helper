import { Box,Search,X } from 'lucide-react';
import React,{ useState } from 'react';
import { createPortal } from 'react-dom';
import type { Item,ItemGroupSummary } from '../api';
import { assignItemsGroupBatch,itemErrorMessage } from '../api';
import { applyItemGroupBatchAssignment,confirmItemGroupMove,itemGroupIdForItem,itemSelectionKey } from '../itemGroups';

// AddToGroupDialogProps 描述「添加商品到分组」弹窗依赖的页面数据和回调。
export interface AddToGroupDialogProps {
  /** 全部账号的商品，弹窗候选从中筛选。 */
  items: Item[];
  /** 当前用户的商品分组，用于排除已在本组的商品。 */
  groups: ItemGroupSummary[];
  /** 目标分组。 */
  group: ItemGroupSummary;
  /** 写入服务端确认后的分组列表。 */
  onGroupsChange: React.Dispatch<React.SetStateAction<ItemGroupSummary[]>>;
  /** 重新读取服务端分组；失败时抛出。 */
  onRefresh: () => Promise<void>;
  /** 返回账号展示名称。 */
  accountNickname: (cookieId: string) => string;
  /** 将价格转换为展示文本。 */
  formatPrice: (price?: string) => string;
  /** 关闭弹窗。 */
  onClose: () => void;
}

// AddToGroupDialog 搜索并勾选商品后批量加入目标分组；每次打开都从空搜索和空勾选开始。
const AddToGroupDialog: React.FC<AddToGroupDialogProps> = ({ items, groups, group, onGroupsChange, onRefresh, accountNickname, formatPrice, onClose }) => {
  // addToGroupKeyword 是添加商品弹窗的标题搜索词，只过滤弹窗候选列表。
  const [addToGroupKeyword, setAddToGroupKeyword] = useState('');
  // addToGroupKeys 是添加商品弹窗中勾选的商品键集合（账号-商品），确定后批量加入当前分组。
  const [addToGroupKeys, setAddToGroupKeys] = useState<ReadonlySet<string>>(new Set());
  // addToGroupBusy 表示添加商品批量归组请求在途，期间禁用弹窗按钮防重复提交。
  const [addToGroupBusy, setAddToGroupBusy] = useState(false);
  // addToGroupCandidates 是添加商品弹窗的候选：全部账号下尚未在本组的商品，再按搜索词过滤标题。
  const addToGroupCandidates = items.filter(/* item 是待判断是否可加入当前分组的商品。 */ item => itemGroupIdForItem(groups, item.cookie_id, item.item_id) !== group.id
    && (!addToGroupKeyword.trim() || (item.item_title || '').includes(addToGroupKeyword.trim())));

  // toggleAddToGroupItem 勾选或取消勾选添加商品弹窗中的一件商品，按账号-商品键记录。
  const toggleAddToGroupItem = (item: Item, checked: boolean) => {
    setAddToGroupKeys(/* current 是勾选前的商品键集合。 */ current => {
      // next 是增删后的新集合，避免直接修改状态引用。
      const next = new Set(current);
      if (checked) next.add(itemSelectionKey(item)); else next.delete(itemSelectionKey(item));
      return next;
    });
  };

  // handleAddToGroup 把弹窗勾选的商品批量加入当前分组，候选可跨账号；
  // 成功后本地同步成员并关弹窗，失败提示且保留勾选。
  const handleAddToGroup = async () => {
    if (addToGroupKeys.size === 0 || addToGroupBusy) return;
    // moving 是本批要加入当前分组的商品组合，由勾选键从全部商品还原。
    const moving = items
      .filter(/* item 是待判断是否被弹窗勾选的商品。 */ item => addToGroupKeys.has(itemSelectionKey(item)))
      .map(/* item 是本批要加入当前分组的一件商品。 */ item => ({ cookieId: item.cookie_id, itemId: item.item_id }));
    if (moving.length === 0) return;
    if (!confirmItemGroupMove(groups, moving, group.id)) return;
    setAddToGroupBusy(true);
    try {
      await assignItemsGroupBatch(moving, group.id);
      onGroupsChange(/* current 是归组前的分组列表。 */ current => applyItemGroupBatchAssignment(current, moving, group.id));
      onClose();
    } catch (failure /* failure 是批量加入分组失败原因。 */) {
      alert(itemErrorMessage(failure, '加入分组失败，请重试'));
      // 分批提交可能已部分生效，重读分组；重读失败时保留现有展示。
      await onRefresh().catch(/* 归组失败已提示，忽略重读错误。 */ () => undefined);
    } finally {
      setAddToGroupBusy(false);
    }
  };

  return createPortal(
    <div className="modal-overlay-centered">
          <div className="modal-container" style={{maxWidth: '560px'}}>
            <div className="modal-header flex items-center justify-between">
              <div>
                <h3 className="text-xl font-extrabold text-gray-900">添加商品到「{group.name || '未命名分组'}」</h3>
                <p className="text-xs text-gray-500 mt-1">勾选商品，确定后加入这个分组</p>
              </div>
              <button onClick={/* 点击关闭添加商品弹窗，不改动分组。 */ () => onClose()} className="p-2 rounded-xl hover:bg-gray-100 transition-colors" title="关闭">
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>
            <div className="modal-body space-y-3">
              <div className="relative">
                <Search className="w-4 h-4 absolute left-4 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
                <input aria-label="搜索商品" autoFocus className="ios-input w-full rounded-xl py-3 pl-10 pr-4 text-sm" placeholder="搜索商品标题" value={addToGroupKeyword}
                  onChange={/* event 是添加商品弹窗搜索输入事件。 */ event => setAddToGroupKeyword(event.target.value)} />
              </div>
              <div className="max-h-80 space-y-1 overflow-y-auto">
                {addToGroupCandidates.map(/* item 是可加入当前分组的一件候选商品。 */ item => (
                  <label key={itemSelectionKey(item)} className="flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2 hover:bg-gray-50">
                    <input type="checkbox" aria-label={`加入分组：${item.item_title || item.item_id}`} checked={addToGroupKeys.has(itemSelectionKey(item))}
                      onChange={/* event 是候选商品勾选框变化事件。 */ event => toggleAddToGroupItem(item, event.target.checked)} className="h-4 w-4 shrink-0" />
                    {item.item_image ? (
                      <img src={item.item_image} alt="" className="h-10 w-10 shrink-0 rounded-lg object-cover" />
                    ) : (
                      <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-gray-100 text-gray-300"><Box className="h-5 w-5" /></span>
                    )}
                    <span className="min-w-0 flex-1 truncate text-sm font-bold text-gray-800">{item.item_title || item.item_id}</span>
                    {groups.filter(/* owner 是该商品当前所在的其他分组。 */ owner => owner.id === itemGroupIdForItem(groups, item.cookie_id, item.item_id)).map(/* owner 渲染原分组提示。 */ owner => (
                      <span key={owner.id} className="shrink-0 rounded-full bg-amber-50 px-2 py-0.5 text-xs font-bold text-amber-700">已在「{owner.name || '未命名分组'}」</span>
                    ))}
                    <span className="shrink-0 text-xs font-bold text-gray-400">{accountNickname(item.cookie_id)}</span>
                    <span className="shrink-0 text-xs font-bold text-gray-400">{formatPrice(item.item_price)}</span>
                  </label>
                ))}
                {addToGroupCandidates.length === 0 && (
                  <div className="py-10 text-center text-sm text-gray-400">{addToGroupKeyword.trim() ? '没有匹配的商品' : '没有可添加的商品'}</div>
                )}
              </div>
            </div>
            <div className="modal-footer flex gap-3">
              <button type="button" disabled={addToGroupBusy} onClick={/* 点击取消添加商品，不改动分组。 */ () => onClose()}
                className="rounded-xl bg-gray-100 px-5 py-3 font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">取消</button>
              <button type="button" disabled={addToGroupBusy || addToGroupKeys.size === 0} onClick={/* 点击把勾选商品批量加入当前分组。 */ () => void handleAddToGroup()}
                className="ios-btn-primary flex-1 rounded-xl px-6 py-3 font-extrabold disabled:opacity-50">
                {addToGroupBusy ? '加入中…' : `确定加入${addToGroupKeys.size > 0 ? `（${addToGroupKeys.size} 件）` : ''}`}
              </button>
            </div>
          </div>
        </div>
  , document.body);
};

export default AddToGroupDialog;

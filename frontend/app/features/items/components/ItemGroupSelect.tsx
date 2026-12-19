import React from 'react';
import type { Item, ItemGroupSummary } from '../api';
import { itemGroupIdForItem } from '../itemGroups';

/** ItemGroupSelectProps 描述单个商品的分组选择器。 */
export interface ItemGroupSelectProps {
  /** item 是要改组的商品，账号取自 item.cookie_id。 */
  item: Item;
  /** groups 是该商品所属账号的全部商品分组；为空时只显示未分组。 */
  groups: ItemGroupSummary[];
  /** disabled 表示该商品改组请求进行中，禁止重复提交。 */
  disabled?: boolean;
  /** onAssign 把商品移入目标分组，groupId 为空表示移出全部分组。 */
  onAssign: (item: Item, groupId: string) => void;
}

/**
 * ItemGroupSelect 以下拉框展示商品当前分组（组名或未分组）并允许改组；
 * 选项只包含商品所属账号的分组，停用的分组标注状态但仍可选择。
 */
const ItemGroupSelect: React.FC<ItemGroupSelectProps> = ({ item, groups, disabled, onAssign }) => (
  <select
    aria-label={`商品分组：${item.item_title || item.item_id}`}
    className="w-full min-w-[7rem] rounded-lg bg-gray-100 px-2 py-1.5 text-xs font-bold text-gray-700 disabled:opacity-50"
    value={itemGroupIdForItem(groups, item.item_id)}
    disabled={disabled}
    onChange={/* event 是分组下拉的选择事件，空串表示移出全部分组。 */ event => onAssign(item, event.target.value)}
  >
    <option value="">未分组</option>
    {groups.map(/* group 是该账号的一个可选分组。 */ group => (
      <option key={group.id} value={group.id}>{group.enabled ? group.name : `${group.name}（已停用）`}</option>
    ))}
  </select>
);

export default ItemGroupSelect;

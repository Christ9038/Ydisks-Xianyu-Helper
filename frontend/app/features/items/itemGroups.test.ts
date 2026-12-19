import { describe, expect, test } from 'vitest';
import { applyItemGroupAssignment, itemGroupIdForItem } from './itemGroups';
import type { ItemGroupSummary } from './models';

// groups 是账号下两个分组的样本，item-1 在领克组。
const groups: ItemGroupSummary[] = [
  { id: 'g1', name: '领克组', enabled: true, itemIds: ['item-1', 'item-2'] },
  { id: 'g2', name: '代部署组', enabled: false, itemIds: [] },
];

describe('itemGroups', /* 覆盖商品所属分组查询与本地改组同步。 */ () => {
  test('查询所属分组，未分组返回空串', /* 成员命中返回组标识，未命中为空。 */ () => {
    expect(itemGroupIdForItem(groups, 'item-1')).toBe('g1');
    expect(itemGroupIdForItem(groups, 'item-9')).toBe('');
  });

  test('跨组移动只保留一份成员且不改动入参', /* 先移除再加入目标组。 */ () => {
    // next 是把 item-1 移到代部署组后的分组列表。
    const next = applyItemGroupAssignment(groups, 'item-1', 'g2');
    expect(next[0].itemIds).toEqual(['item-2']);
    expect(next[1].itemIds).toEqual(['item-1']);
    expect(groups[0].itemIds).toEqual(['item-1', 'item-2']);
  });

  test('移出全部分组后各组都不含该商品', /* 空目标分组表示未分组。 */ () => {
    // next 是把 item-1 移出全部分组后的分组列表。
    const next = applyItemGroupAssignment(groups, 'item-1', '');
    expect(itemGroupIdForItem(next, 'item-1')).toBe('');
    expect(next[0].itemIds).toEqual(['item-2']);
  });
});

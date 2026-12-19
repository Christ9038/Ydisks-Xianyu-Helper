import { describe, expect, test } from 'vitest';
import { applyItemGroupAssignment, applyItemGroupBatchAssignment, itemGroupIdForItem, itemSelectionKey, matchesItemGroupFilter, selectionAccountId } from './itemGroups';
import type { ItemGroupSummary } from './models';

// groups 是账号下两个分组的样本，item-1 在领克组。
const groups: ItemGroupSummary[] = [
  { id: 'g1', name: '领克组', enabled: true, itemIds: ['item-1', 'item-2'] },
  { id: 'g2', name: '代部署组', enabled: false, itemIds: [] },
];

// groupsByAccount 是两个账号各自的分组，acc2 的 g1 与 acc1 的 g1 同标识但互不相干。
const groupsByAccount = {
  acc1: groups,
  acc2: [{ id: 'g1', name: '其他账号组', enabled: true, itemIds: ['item-9'] }],
};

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
  test('批量改组一次移动多件且去重，批量移出清空成员', /* 批量同步与单件改组口径一致。 */ () => {
    // moved 是把 item-1、item-2 批量加入代部署组后的分组列表，重复标识只保留一份。
    const moved = applyItemGroupBatchAssignment(groups, ['item-1', 'item-2', 'item-2'], 'g2');
    expect(moved[0].itemIds).toEqual([]);
    expect(moved[1].itemIds).toEqual(['item-1', 'item-2']);
    expect(groups[0].itemIds).toEqual(['item-1', 'item-2']);
    // cleared 是批量移出后的分组列表。
    const cleared = applyItemGroupBatchAssignment(moved, ['item-1', 'item-2'], '');
    expect(cleared.every(/* group 是批量移出后的一个分组。 */ group => group.itemIds.length === 0)).toBe(true);
  });

  test('标签筛选区分全部、未分组与具体分组，且只看所属账号分组', /* 跨账号同标识分组不串扰。 */ () => {
    // groupedItem 是 acc1 领克组内的商品。
    const groupedItem = { cookie_id: 'acc1', item_id: 'item-1' };
    // ungroupedItem 是 acc1 未加入任何分组的商品。
    const ungroupedItem = { cookie_id: 'acc1', item_id: 'item-7' };
    expect(matchesItemGroupFilter(groupedItem, groupsByAccount, { kind: 'all' })).toBe(true);
    expect(matchesItemGroupFilter(ungroupedItem, groupsByAccount, { kind: 'ungrouped' })).toBe(true);
    expect(matchesItemGroupFilter(groupedItem, groupsByAccount, { kind: 'ungrouped' })).toBe(false);
    expect(matchesItemGroupFilter(groupedItem, groupsByAccount, { kind: 'group', cookieId: 'acc1', groupId: 'g1' })).toBe(true);
    // acc2 也有 g1，但 acc1 商品不属于 acc2 的分组标签。
    expect(matchesItemGroupFilter(groupedItem, groupsByAccount, { kind: 'group', cookieId: 'acc2', groupId: 'g1' })).toBe(false);
    expect(matchesItemGroupFilter({ cookie_id: 'acc2', item_id: 'item-9' }, groupsByAccount, { kind: 'group', cookieId: 'acc2', groupId: 'g1' })).toBe(true);
  });

  test('勾选键区分账号，已选同账号才返回批量账号', /* 跨账号选择返回空串禁用批量改组。 */ () => {
    expect(itemSelectionKey({ cookie_id: 'acc1', item_id: 'item-1' })).toBe('acc1-item-1');
    expect(selectionAccountId([{ cookie_id: 'acc1' }, { cookie_id: 'acc1' }])).toBe('acc1');
    expect(selectionAccountId([{ cookie_id: 'acc1' }, { cookie_id: 'acc2' }])).toBe('');
    expect(selectionAccountId([])).toBe('');
  });
});

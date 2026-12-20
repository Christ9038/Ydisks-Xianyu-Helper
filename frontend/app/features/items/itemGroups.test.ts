import { describe, expect, test , vi } from 'vitest';
import { applyItemGroupAssignment, applyItemGroupBatchAssignment, itemGroupIdForItem, itemSelectionKey, matchesItemGroupFilter , confirmItemGroupMove, countItemsInOtherGroups } from './itemGroups';
import type { ItemGroupSummary } from './models';

// groups 是全局两个分组的样本，acc1 的 item-1 与 acc2 的 item-2 都在数码组，成员可跨账号。
const groups: ItemGroupSummary[] = [
  { id: 'g1', name: '数码组', enabled: true, members: [{ cookieId: 'acc1', itemId: 'item-1' }, { cookieId: 'acc2', itemId: 'item-2' }] },
  { id: 'g2', name: '服饰组', enabled: false, members: [] },
];

describe('itemGroups', /* 覆盖商品所属分组查询与本地改组同步。 */ () => {
  test('查询所属分组，未分组返回空串，同标识商品按账号区分', /* 成员命中返回组标识，未命中为空。 */ () => {
    expect(itemGroupIdForItem(groups, 'acc1', 'item-1')).toBe('g1');
    expect(itemGroupIdForItem(groups, 'acc2', 'item-2')).toBe('g1');
    // acc2 的 item-1 与 acc1 的 item-1 同标识但不同账号，不算在组内。
    expect(itemGroupIdForItem(groups, 'acc2', 'item-1')).toBe('');
    expect(itemGroupIdForItem(groups, 'acc1', 'item-9')).toBe('');
  });

  test('跨组移动只保留一份成员且不改动入参', /* 先移除再加入目标组。 */ () => {
    // next 是把 acc1 的 item-1 移到服饰组后的分组列表。
    const next = applyItemGroupAssignment(groups, 'acc1', 'item-1', 'g2');
    expect(next[0].members).toEqual([{ cookieId: 'acc2', itemId: 'item-2' }]);
    expect(next[1].members).toEqual([{ cookieId: 'acc1', itemId: 'item-1' }]);
    expect(groups[0].members).toHaveLength(2);
  });

  test('移出全部分组后各组都不含该商品', /* 空目标分组表示未分组。 */ () => {
    // next 是把 acc1 的 item-1 移出全部分组后的分组列表。
    const next = applyItemGroupAssignment(groups, 'acc1', 'item-1', '');
    expect(itemGroupIdForItem(next, 'acc1', 'item-1')).toBe('');
    expect(next[0].members).toEqual([{ cookieId: 'acc2', itemId: 'item-2' }]);
  });

  test('批量改组跨账号一次移动多件且去重，批量移出清空成员', /* 批量同步与单件改组口径一致。 */ () => {
    // moved 是把两个账号的商品批量加入服饰组后的分组列表，重复组合只保留一份。
    const moved = applyItemGroupBatchAssignment(groups, [
      { cookieId: 'acc1', itemId: 'item-1' },
      { cookieId: 'acc2', itemId: 'item-2' },
      { cookieId: 'acc1', itemId: 'item-1' },
    ], 'g2');
    expect(moved[0].members).toEqual([]);
    expect(moved[1].members).toEqual([{ cookieId: 'acc1', itemId: 'item-1' }, { cookieId: 'acc2', itemId: 'item-2' }]);
    expect(groups[0].members).toHaveLength(2);
    // cleared 是批量移出后的分组列表。
    const cleared = applyItemGroupBatchAssignment(moved, [
      { cookieId: 'acc1', itemId: 'item-1' },
      { cookieId: 'acc2', itemId: 'item-2' },
    ], '');
    expect(cleared.every(/* group 是批量移出后的一个分组。 */ group => group.members.length === 0)).toBe(true);
  });

  test('标签筛选区分全部、未分组与具体分组，不按账号过滤', /* 跨账号成员都命中同一分组标签。 */ () => {
    // groupedItem 是 acc1 在数码组内的商品。
    const groupedItem = { cookie_id: 'acc1', item_id: 'item-1' };
    // otherAccountItem 是 acc2 在同一数码组内的商品。
    const otherAccountItem = { cookie_id: 'acc2', item_id: 'item-2' };
    // ungroupedItem 是 acc1 未加入任何分组的商品。
    const ungroupedItem = { cookie_id: 'acc1', item_id: 'item-7' };
    expect(matchesItemGroupFilter(groupedItem, groups, { kind: 'all' })).toBe(true);
    expect(matchesItemGroupFilter(ungroupedItem, groups, { kind: 'ungrouped' })).toBe(true);
    expect(matchesItemGroupFilter(groupedItem, groups, { kind: 'ungrouped' })).toBe(false);
    expect(matchesItemGroupFilter(groupedItem, groups, { kind: 'group', groupId: 'g1' })).toBe(true);
    expect(matchesItemGroupFilter(otherAccountItem, groups, { kind: 'group', groupId: 'g1' })).toBe(true);
    expect(matchesItemGroupFilter(ungroupedItem, groups, { kind: 'group', groupId: 'g1' })).toBe(false);
  });

  test('勾选键区分账号', /* 跨账号同标识商品勾选键不同。 */ () => {
    expect(itemSelectionKey({ cookie_id: 'acc1', item_id: 'item-1' })).toBe('acc1-item-1');
    expect(itemSelectionKey({ cookie_id: 'acc2', item_id: 'item-1' })).toBe('acc2-item-1');
  });
});

describe('改组移动确认', /* 只有移走其他分组商品时才询问。 */ () => {
  // groups 是含一件已分组商品的列表。
  const groups = [{ id: 'g1', name: '甲', members: [{ cookieId: 'a', itemId: '1' }] }] as unknown as Parameters<typeof countItemsInOtherGroups>[0];
  // moving 是本批商品：一件已在 g1，一件未分组。
  const moving = [{ cookieId: 'a', itemId: '1' }, { cookieId: 'a', itemId: '2' }];

  test('统计并确认', /* 覆盖无需确认、取消与同组。 */ () => {
    // confirm 模拟用户取消。
    const confirm = vi.fn().mockReturnValue(false);
    vi.stubGlobal('window', { confirm });
    expect(countItemsInOtherGroups(groups, moving, 'g2')).toBe(1);
    expect(confirmItemGroupMove(groups, moving, 'g2')).toBe(false);
    expect(confirmItemGroupMove(groups, moving, 'g1')).toBe(true);
    expect(confirm).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });
});

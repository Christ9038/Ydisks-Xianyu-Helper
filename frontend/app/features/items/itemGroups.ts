import type { ItemGroupSummary } from './models';

/** itemGroupIdForItem 返回商品当前所属分组标识，未分组时为空串；同一账号下商品至多属于一个分组。 */
export const itemGroupIdForItem = (groups: ItemGroupSummary[], itemId: string): string =>
  groups.find(/* group 是候选分组，成员包含该商品时即为所属分组。 */ group => group.itemIds.includes(itemId))?.id ?? '';

/**
 * applyItemGroupAssignment 在本地分组列表上应用一次改组结果：先把商品从全部分组移除，
 * 再按目标分组加入；groupId 为空表示移出全部分组。返回新数组，不改动入参，
 * 供改组请求成功后同步列表展示，避免重新拉取全部账号分组。
 */
export const applyItemGroupAssignment = (groups: ItemGroupSummary[], itemId: string, groupId: string): ItemGroupSummary[] =>
  groups.map(/* group 是被更新成员的分组。 */ group => {
    // itemIds 是移除该商品后的成员列表，目标分组再把商品加回。
    const itemIds = group.itemIds.filter(/* memberId 保留其他成员。 */ memberId => memberId !== itemId);
    if (group.id === groupId) itemIds.push(itemId);
    return { ...group, itemIds };
  });

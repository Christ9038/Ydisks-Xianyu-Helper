import type { Item, ItemGroupSummary } from './models';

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

/**
 * applyItemGroupBatchAssignment 在本地分组列表上应用一次批量改组结果：先把这批商品从
 * 全部分组移除，再按目标分组加入；groupId 为空表示批量移出全部分组。返回新数组，
 * 不改动入参，供批量改组请求成功后同步标签件数与行内分组展示。
 */
export const applyItemGroupBatchAssignment = (groups: ItemGroupSummary[], itemIds: string[], groupId: string): ItemGroupSummary[] => {
  // movingIds 是本批要改组的商品标识集合，重复标识只处理一次。
  const movingIds = new Set(itemIds);
  return groups.map(/* group 是被更新成员的分组。 */ group => {
    // memberIds 是移除本批商品后的成员列表，目标分组再把本批商品加回。
    const memberIds = group.itemIds.filter(/* memberId 保留不在本批中的成员。 */ memberId => !movingIds.has(memberId));
    if (group.id === groupId) memberIds.push(...movingIds);
    return { ...group, itemIds: memberIds };
  });
};

/**
 * ItemGroupTabFilter 是商品页分组标签栏的当前筛选：全部商品、未分组，
 * 或某个账号下的一个具体分组（分组按账号归属，跨账号同名分组互不混淆）。
 */
export type ItemGroupTabFilter =
  | { /** kind 表示不按分组筛选，展示全部商品。 */ kind: 'all' }
  | { /** kind 表示只展示未加入任何分组的商品。 */ kind: 'ungrouped' }
  | {
      /** kind 表示只展示指定分组内的商品。 */
      kind: 'group';
      /** cookieId 是该分组所属账号标识。 */
      cookieId: string;
      /** groupId 是该分组标识。 */
      groupId: string;
    };

/**
 * matchesItemGroupFilter 判断商品是否命中分组标签筛选；分组归属只看商品所属账号
 * 自己的分组列表，其他账号的同名或同标识分组不影响判断。
 */
export const matchesItemGroupFilter = (
  item: Pick<Item, 'cookie_id' | 'item_id'>,
  groupsByAccount: Record<string, ItemGroupSummary[]>,
  filter: ItemGroupTabFilter,
): boolean => {
  if (filter.kind === 'all') return true;
  // ownerGroupId 是该商品在所属账号下当前所在的分组，未分组时为空串。
  const ownerGroupId = itemGroupIdForItem(groupsByAccount[item.cookie_id] ?? [], item.item_id);
  if (filter.kind === 'ungrouped') return ownerGroupId === '';
  return item.cookie_id === filter.cookieId && ownerGroupId === filter.groupId;
};

/** itemSelectionKey 生成批量勾选的商品键（账号-商品），跨账号同标识商品互不冲突。 */
export const itemSelectionKey = (item: Pick<Item, 'cookie_id' | 'item_id'>): string =>
  `${item.cookie_id}-${item.item_id}`;

/**
 * selectionAccountId 返回已选商品共同所属的账号标识；未选或跨多个账号时返回空串，
 * 批量改组端点按账号调用，跨账号选择必须先按账号筛选才能加入或移出分组。
 */
export const selectionAccountId = (selectedItems: Pick<Item, 'cookie_id'>[]): string => {
  // accountIds 是已选商品涉及的账号集合，只有一个时才允许批量改组。
  const accountIds = new Set(selectedItems.map(/* item 是已选的一件商品。 */ item => item.cookie_id));
  return accountIds.size === 1 ? [...accountIds][0] : '';
};

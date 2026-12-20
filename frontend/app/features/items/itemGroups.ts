import type { Item, ItemGroupMember, ItemGroupSummary } from './models';

/**
 * isGroupMember 判断成员记录是否指向指定商品；成员带账号时账号与商品标识都须一致，
 * 服务端未回传账号（cookieId 为空串）时退化为只按商品标识匹配。
 */
const isGroupMember = (member: ItemGroupMember, cookieId: string, itemId: string): boolean =>
  member.itemId === itemId && (member.cookieId === '' || member.cookieId === cookieId);

/** itemGroupIdForItem 返回商品当前所属分组标识，未分组时为空串；一件商品至多属于一个分组。 */
export const itemGroupIdForItem = (groups: ItemGroupSummary[], cookieId: string, itemId: string): string =>
  groups.find(/* group 是候选分组，成员包含该商品时即为所属分组。 */ group => group.members.some(/* member 是该组的一条成员记录。 */ member => isGroupMember(member, cookieId, itemId)))?.id ?? '';

/**
 * applyItemGroupAssignment 在本地分组列表上应用一次改组结果：先把商品从全部分组移除，
 * 再按目标分组加入；groupId 为空表示移出全部分组。返回新数组，不改动入参，
 * 供改组请求成功后同步列表展示，避免重新拉取分组。
 */
export const applyItemGroupAssignment = (groups: ItemGroupSummary[], cookieId: string, itemId: string, groupId: string): ItemGroupSummary[] =>
  groups.map(/* group 是被更新成员的分组。 */ group => {
    // members 是移除该商品后的成员列表，目标分组再把商品加回。
    const members = group.members.filter(/* member 保留其他成员。 */ member => !isGroupMember(member, cookieId, itemId));
    if (group.id === groupId) members.push({ cookieId, itemId });
    return { ...group, members };
  });

/**
 * applyItemGroupBatchAssignment 在本地分组列表上应用一次批量改组结果：先把这批商品从
 * 全部分组移除，再按目标分组加入；groupId 为空表示批量移出全部分组。这批商品可跨账号，
 * 重复的账号-商品组合只保留一份。返回新数组，不改动入参，供批量改组请求成功后
 * 同步标签件数与行内分组展示。
 */
export const applyItemGroupBatchAssignment = (groups: ItemGroupSummary[], moving: ItemGroupMember[], groupId: string): ItemGroupSummary[] => {
  // movingMembers 是去重后的本批商品，重复的账号-商品组合只保留首次出现的一份。
  const movingMembers: ItemGroupMember[] = [];
  // movingKeys 是本批商品键集合（账号-商品），用于去重与移除判断。
  const movingKeys = new Set<string>();
  for (const /* member 是本批要改组的一件商品。 */ member of moving) {
    // memberKey 是该商品的账号-商品键。
    const memberKey = `${member.cookieId}-${member.itemId}`;
    if (movingKeys.has(memberKey)) continue;
    movingKeys.add(memberKey);
    movingMembers.push(member);
  }
  return groups.map(/* group 是被更新成员的分组。 */ group => {
    // members 是移除本批商品后的成员列表，目标分组再把本批商品加回。
    const members = group.members.filter(/* member 保留不在本批中的成员。 */ member => !movingKeys.has(`${member.cookieId}-${member.itemId}`)
      && !(member.cookieId === '' && movingMembers.some(/* movingMember 是本批商品，账号未知成员按商品标识比对。 */ movingMember => movingMember.itemId === member.itemId)));
    if (group.id === groupId) members.push(...movingMembers);
    return { ...group, members };
  });
};

/**
 * ItemGroupTabFilter 是商品页分组标签栏的当前筛选：全部商品、未分组，
 * 或一个具体的分组（分组不归属单个账号，标签对所有账号通用）。
 */
export type ItemGroupTabFilter =
  | { /** kind 表示不按分组筛选，展示全部商品。 */ kind: 'all' }
  | { /** kind 表示只展示未加入任何分组的商品。 */ kind: 'ungrouped' }
  | {
      /** kind 表示只展示指定分组内的商品。 */
      kind: 'group';
      /** groupId 是该分组标识。 */
      groupId: string;
    };

/**
 * matchesItemGroupFilter 判断商品是否命中分组标签筛选；分组对所有账号通用，
 * 商品所属账号不影响判断，成员记录决定归属。
 */
export const matchesItemGroupFilter = (
  item: Pick<Item, 'cookie_id' | 'item_id'>,
  groups: ItemGroupSummary[],
  filter: ItemGroupTabFilter,
): boolean => {
  if (filter.kind === 'all') return true;
  // ownerGroupId 是该商品当前所在的分组，未分组时为空串。
  const ownerGroupId = itemGroupIdForItem(groups, item.cookie_id, item.item_id);
  if (filter.kind === 'ungrouped') return ownerGroupId === '';
  return ownerGroupId === filter.groupId;
};

/** itemSelectionKey 生成批量勾选的商品键（账号-商品），跨账号同标识商品互不冲突。 */
export const itemSelectionKey = (item: Pick<Item, 'cookie_id' | 'item_id'>): string =>
  `${item.cookie_id}-${item.item_id}`;

/** countItemsInOtherGroups 返回这批商品中已属于其他分组、改组会被移走的件数。 */
export const countItemsInOtherGroups = (groups: ItemGroupSummary[], moving: ItemGroupMember[], targetGroupId: string): number =>
  moving.filter(/* member 是待改组商品。 */ member => {
    // ownerGroupId 是该商品当前所在分组。
    const ownerGroupId = itemGroupIdForItem(groups, member.cookieId, member.itemId);
    return ownerGroupId !== '' && ownerGroupId !== targetGroupId;
  }).length;

/** confirmItemGroupMove 在改组会移走其他分组商品时请用户确认；没有受影响商品时直接通过。 */
export const confirmItemGroupMove = (groups: ItemGroupSummary[], moving: ItemGroupMember[], targetGroupId: string): boolean => {
  // count 是会从其他分组移走的商品数。
  const count = countItemsInOtherGroups(groups, moving, targetGroupId);
  return count === 0 || window.confirm(`其中 ${count} 件商品已在其他分组，继续将从原分组移到目标分组。`);
};

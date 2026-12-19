// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import type { Item, ItemGroup } from './api';
import { createItemGroup, deleteItemGroup, getItemGroups, getItems, updateItemGroup, updateItemGroupItems } from './api';
import {
  emptyItemGroupDraft, itemGroupDraftFromGroup, itemGroupMoveWarnings, itemGroupPayloadFromDraft,
  itemGroupProtocolLabel, normalizeItemGroupItems, useItemGroups, validateItemGroupDraft,
} from './itemGroups';

vi.mock('./api', /* itemGroupApiMockFactory 提供商品分组 Hook 的确定性 API 替身，并补齐 agentReply 依赖的全局配置接口。 */ () => ({
  createItemGroup: vi.fn(),
  deleteItemGroup: vi.fn(),
  getItemGroups: vi.fn(),
  getItems: vi.fn(),
  updateItemGroup: vi.fn(),
  updateItemGroupItems: vi.fn(),
  getAgentReplySettings: vi.fn(),
  saveAgentReplySettings: vi.fn(),
  testAgentReplyConnection: vi.fn(),
}));

// groupsMock、itemsMock 是分组列表与商品候选读取的可控替身。
const groupsMock = vi.mocked(getItemGroups);
// itemsMock 是商品候选读取接口的可控替身。
const itemsMock = vi.mocked(getItems);
// createMock、updateMock、updateItemsMock、deleteMock 是分组写操作的可控替身。
const createMock = vi.mocked(createItemGroup);
// updateMock 是分组配置更新接口的可控替身。
const updateMock = vi.mocked(updateItemGroup);
// updateItemsMock 是分组商品集合保存接口的可控替身。
const updateItemsMock = vi.mocked(updateItemGroupItems);
// deleteMock 是分组删除接口的可控替身。
const deleteMock = vi.mocked(deleteItemGroup);

// groupFixture 是账号 a1 已启用且占用 item-1 的分组。
const groupFixture: ItemGroup = {
  id: 'g1', name: '领克签到', enabled: true, endpoint_url: 'https://agent.example.com/api',
  token_configured: true, request_timeout_seconds: 15, max_session_seconds: 120,
  order_context_enabled: false, protocol: 'fastgpt', model: '', system_prompt: '', item_ids: ['item-1'],
};
// itemsFixture 是账号 a1 的本地商品候选，含一条重复标识和一条其他账号商品以验证归一。
const itemsFixture: Item[] = [
  { id: 1, cookie_id: 'a1', item_id: 'item-1', item_title: '月卡' },
  { id: 2, cookie_id: 'a1', item_id: 'item-2', item_title: '年卡' },
  { id: 3, cookie_id: 'a1', item_id: 'item-1', item_title: '重复月卡' },
  { id: 4, cookie_id: 'a2', item_id: 'item-9', item_title: '其他账号商品' },
];

// deferred 创建可手动决定完成时机的 Promise，用于构造过期响应。
const deferred = <T,>() => {
  // resolve、reject 在测试需要时完成挂起的 Promise。
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  // promise 是由 resolve 与 reject 手动控制完成时机的挂起请求。
  const promise = new Promise<T>(/* executor 暴露 resolve 与 reject。 */ (ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};

describe('itemGroup draft helpers', /* 当前回调验证分组草稿映射、校验与移动提示等纯逻辑。 */ () => {
  test('草稿映射裁剪空白、令牌回到保留，校验复用全局 Agent 规则', /* 当前回调执行该行为用例。 */ () => {
    // draft 是由服务端分组生成的编辑草稿。
    const draft = itemGroupDraftFromGroup(groupFixture);
    expect(draft).toMatchObject({ id: 'g1', name: '领克签到', tokenConfigured: true, itemIDs: ['item-1'] });
    expect(draft.form).toMatchObject({ enabled: true, protocol: 'fastgpt', tokenAction: 'retain', tokenValue: '' });
    expect(itemGroupPayloadFromDraft({ ...draft, name: ' 领克签到 ' })).toMatchObject({ name: '领克签到', item_ids: ['item-1'], token_action: 'retain', token_value: '' });
    expect(validateItemGroupDraft(emptyItemGroupDraft())).toBe('请填写分组名称');
    expect(validateItemGroupDraft({ ...emptyItemGroupDraft(), name: '新组' })).toContain('地址');
    expect(validateItemGroupDraft({ ...emptyItemGroupDraft(), name: '组'.repeat(65) })).toContain('分组名称不能超过 64 个字符');
    expect(validateItemGroupDraft({ ...draft })).toBe('');
    expect(itemGroupProtocolLabel('fastgpt')).toBe('FastGPT');
    expect(itemGroupProtocolLabel('v1')).toBe('自建 Agent（v1）');
  });

  test('移动提示只包含其他分组占用的已选商品，商品候选去重并过滤其他账号', /* 当前回调执行该行为用例。 */ () => {
    // draft 是选中了 g1 商品的新分组草稿。
    const draft = { ...emptyItemGroupDraft(), name: '新组', itemIDs: ['item-1', 'item-2'] };
    expect(itemGroupMoveWarnings([groupFixture], draft)).toEqual([{ itemID: 'item-1', fromGroupName: '领克签到' }]);
    // 编辑 g1 自身时其原有商品不算移动。
    expect(itemGroupMoveWarnings([groupFixture], itemGroupDraftFromGroup(groupFixture))).toEqual([]);
    expect(normalizeItemGroupItems(itemsFixture, 'a1').map(/* item 是归一后的商品候选。 */ item => item.item_id)).toEqual(['item-1', 'item-2']);
  });
});

describe('useItemGroups', /* 当前回调覆盖商品分组 Hook 的加载、新建、编辑、删除、部分失败与账号切换。 */ () => {
  beforeEach(/* 当前回调重置替身为成功默认值。 */ () => {
    vi.clearAllMocks();
    groupsMock.mockResolvedValue([groupFixture]);
    itemsMock.mockResolvedValue(itemsFixture);
    createMock.mockResolvedValue({ ...groupFixture, id: 'g2', name: '新组', item_ids: ['item-1'] });
    updateMock.mockResolvedValue(groupFixture);
    updateItemsMock.mockResolvedValue(undefined);
    deleteMock.mockResolvedValue(undefined);
  });

  test('加载分组与商品候选，未选择账号时不发请求', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups('a1'));
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toEqual([groupFixture]));
    expect(result.current.items.map(/* item 是归一后的商品候选。 */ item => item.item_id)).toEqual(['item-1', 'item-2']);
    expect(groupsMock).toHaveBeenCalledWith('a1', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(itemsMock).toHaveBeenCalledWith('a1', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    // empty 提供未选择账号场景的 Hook 返回值。
    const empty = renderHook(/* 当前回调渲染未选择账号场景。 */ () => useItemGroups(''));
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(empty.result.current.loading).toBe(false));
    expect(groupsMock).toHaveBeenCalledTimes(1);
    expect(empty.result.current.groups).toEqual([]);
  });

  test('新建分组先保存配置再保存商品集合，成功后关闭编辑器并刷新', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups('a1'));
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开新建编辑器并填写草稿。 */ () => {
      result.current.openCreate();
      result.current.updateDraft({ name: '新组' });
      result.current.updateForm({ endpointUrl: 'https://new.example.com/api', protocol: 'fastgpt' });
      result.current.toggleItem('item-1', true);
      result.current.toggleItem('item-2', true);
      result.current.toggleItem('item-2', false);
    });
    expect(result.current.draft?.itemIDs).toEqual(['item-1']);
    // saved 保存本次保存是否成功。
    let saved = false;
    await act(/* 当前回调保存新分组。 */ async () => { saved = await result.current.save(); });
    expect(saved).toBe(true);
    expect(createMock).toHaveBeenCalledWith('a1', expect.objectContaining({ name: '新组', endpoint_url: 'https://new.example.com/api', item_ids: ['item-1'] }));
    expect(updateItemsMock).toHaveBeenCalledWith('a1', 'g2', ['item-1']);
    expect(result.current.draft).toBeNull();
    expect(result.current.toast).toEqual({ type: 'success', text: '保存成功' });
    await waitFor(/* 当前回调轮询等待保存后刷新完成。 */ () => expect(groupsMock).toHaveBeenCalledTimes(2));
  });

  test('校验失败不发写请求；编辑保存走更新接口', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups('a1'));
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开空白新建编辑器。 */ () => result.current.openCreate());
    await act(/* 当前回调在名称为空时保存。 */ async () => { await result.current.save(); });
    expect(result.current.toast).toEqual({ type: 'error', text: '请填写分组名称' });
    expect(createMock).not.toHaveBeenCalled();
    act(/* 当前回调改为编辑已有分组并更换令牌。 */ () => {
      result.current.openEdit(groupFixture);
      result.current.beginReplaceToken();
      result.current.setTokenValue('new-token');
    });
    await act(/* 当前回调保存编辑后的分组。 */ async () => { await result.current.save(); });
    expect(updateMock).toHaveBeenCalledWith('a1', 'g1', expect.objectContaining({ token_action: 'replace', token_value: 'new-token' }));
    expect(updateItemsMock).toHaveBeenCalledWith('a1', 'g1', ['item-1']);
    expect(result.current.draft).toBeNull();
  });

  test('配置已保存但商品集合失败时保留编辑器，再次保存更新同一分组', /* 当前回调执行该行为用例。 */ async () => {
    updateItemsMock.mockRejectedValueOnce(new Error('商品已被占用'));
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups('a1'));
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开新建编辑器并填写草稿与令牌。 */ () => {
      result.current.openCreate();
      result.current.updateDraft({ name: '新组' });
      result.current.updateForm({ endpointUrl: 'https://new.example.com/api' });
      result.current.setTokenValue('secret');
      result.current.toggleItem('item-2', true);
    });
    await act(/* 当前回调保存并在商品集合阶段失败。 */ async () => { await result.current.save(); });
    expect(result.current.toast?.text).toContain('分组配置已保存，但商品集合保存失败');
    // 草稿已切换到新建分组且令牌明文被丢弃。
    expect(result.current.draft).toMatchObject({ id: 'g2', tokenConfigured: true });
    expect(result.current.draft?.form).toMatchObject({ tokenAction: 'retain', tokenValue: '' });
    await act(/* 当前回调再次保存同一分组。 */ async () => { await result.current.save(); });
    expect(createMock).toHaveBeenCalledTimes(1);
    expect(updateMock).toHaveBeenCalledWith('a1', 'g2', expect.objectContaining({ name: '新组' }));
    expect(result.current.draft).toBeNull();
  });

  test('删除分组后刷新列表，正在编辑该组时关闭编辑器', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups('a1'));
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开该分组编辑器。 */ () => result.current.openEdit(groupFixture));
    await act(/* 当前回调删除该分组。 */ async () => { await result.current.remove(groupFixture); });
    expect(deleteMock).toHaveBeenCalledWith('a1', 'g1');
    expect(result.current.draft).toBeNull();
    expect(result.current.toast).toEqual({ type: 'success', text: '删除成功' });
  });

  test('切换账号丢弃草稿与旧账号过期响应', /* 当前回调执行该行为用例。 */ async () => {
    // slow 是故意延迟完成的旧账号分组请求。
    const slow = deferred<ItemGroup[]>();
    groupsMock.mockImplementationOnce(/* 当前回调返回由测试控制完成时机的挂起请求。 */ () => slow.promise);
    // result、rerender 提供 Hook 的最新返回值和重新渲染入口。
    const { result, rerender } = renderHook(/* 当前回调渲染被测 Hook。 */ ({ id }) => useItemGroups(id), { initialProps: { id: 'a1' } });
    groupsMock.mockResolvedValueOnce([{ ...groupFixture, id: 'g9', name: '账号二分组' }]);
    itemsMock.mockResolvedValueOnce([]);
    rerender({ id: 'a2' });
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups.map(/* group 是当前账号的分组。 */ group => group.id)).toEqual(['g9']));
    await act(/* 当前回调让旧账号过期响应此时到达。 */ async () => { slow.resolve([groupFixture]); await slow.promise; });
    expect(result.current.groups.map(/* group 是当前账号的分组。 */ group => group.id)).toEqual(['g9']);
    act(/* 当前回调在账号二打开编辑器并输入令牌。 */ () => {
      result.current.openCreate();
      result.current.setTokenValue('secret');
    });
    groupsMock.mockResolvedValueOnce([groupFixture]);
    itemsMock.mockResolvedValueOnce(itemsFixture);
    rerender({ id: 'a1' });
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups.map(/* group 是当前账号的分组。 */ group => group.id)).toEqual(['g1']));
    expect(result.current.draft).toBeNull();
  });
});

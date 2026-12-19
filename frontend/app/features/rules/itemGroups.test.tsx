// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import type { ItemGroup } from './api';
import { createItemGroup, deleteItemGroup, getItemGroups, getItems, updateItemGroup } from './api';
import {
  itemGroupDraftFromGroup, itemGroupPayloadFromDraft, itemGroupProtocolLabel, useItemGroups, validateItemGroupDraft,
} from './itemGroups';

vi.mock('./api', /* itemGroupApiMockFactory 提供商品分组 Hook 的确定性 API 替身，并补齐 agentReply 依赖的全局配置接口。 */ () => ({
  createItemGroup: vi.fn(),
  deleteItemGroup: vi.fn(),
  getItemGroups: vi.fn(),
  getItems: vi.fn(),
  updateItemGroup: vi.fn(),
  getAgentReplySettings: vi.fn(),
  saveAgentReplySettings: vi.fn(),
  testAgentReplyConnection: vi.fn(),
}));

// groupsMock 是分组列表读取的可控替身。
const groupsMock = vi.mocked(getItemGroups);
// itemsMock 是商品候选读取替身，Agent 配置 Hook 不应再调用。
const itemsMock = vi.mocked(getItems);
// createMock 是新建分组替身，分组在商品页新建，Hook 不应调用。
const createMock = vi.mocked(createItemGroup);
// updateMock 是分组 Agent 配置更新接口的可控替身。
const updateMock = vi.mocked(updateItemGroup);
// deleteMock 是分组删除接口的可控替身。
const deleteMock = vi.mocked(deleteItemGroup);

// groupFixture 是已启用且组内有 item-1 的全局分组。
const groupFixture: ItemGroup = {
  id: 'g1', name: '数码组', enabled: true, endpoint_url: 'https://agent.example.com/api',
  token_configured: true, request_timeout_seconds: 15, max_session_seconds: 120,
  order_context_enabled: false, protocol: 'fastgpt', model: '', system_prompt: '', items: [{ cookie_id: 'a1', item_id: 'item-1' }],
};

// deferred 创建可手动决定完成时机的 Promise，用于构造过期响应。
const deferred = <T,>() => {
  // resolve、reject 在测试需要时完成挂起的 Promise。
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  // promise 是由 resolve 与 reject 手动控制完成时机的挂起请求。
  const promise = new Promise<T>(/* executor 暴露 resolve 与 reject。 */ (ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
};

describe('itemGroup draft helpers', /* 当前回调验证 Agent 配置草稿映射与校验等纯逻辑。 */ () => {
  test('草稿映射裁剪空白、令牌回到保留，载荷不携带成员，校验复用全局 Agent 规则', /* 当前回调执行该行为用例。 */ () => {
    // draft 是由服务端分组生成的 Agent 配置草稿，不含成员集合。
    const draft = itemGroupDraftFromGroup(groupFixture);
    expect(draft).toMatchObject({ id: 'g1', name: '数码组', tokenConfigured: true });
    expect(draft).not.toHaveProperty('itemIDs');
    expect(draft.form).toMatchObject({ enabled: true, protocol: 'fastgpt', tokenAction: 'retain', tokenValue: '' });
    // 保存 Agent 配置的载荷成员为空，成员由商品页管理，不会被保存清掉。
    expect(itemGroupPayloadFromDraft({ ...draft, name: ' 数码组 ' })).toMatchObject({ name: '数码组', token_action: 'retain', token_value: '' });
    expect(itemGroupPayloadFromDraft(draft)).not.toHaveProperty('item_ids');
    expect(validateItemGroupDraft({ ...draft, name: '' })).toBe('请填写分组名称');
    expect(validateItemGroupDraft({ ...draft, form: { ...draft.form, endpointUrl: '' } })).toContain('地址');
    expect(validateItemGroupDraft({ ...draft, name: '组'.repeat(65) })).toContain('分组名称不能超过 64 个字符');
    expect(validateItemGroupDraft(draft)).toBe('');
    // 商品页新建的停用标签（无地址）草稿校验通过，启用后才要求地址。
    expect(validateItemGroupDraft(itemGroupDraftFromGroup({ ...groupFixture, enabled: false, endpoint_url: '' }))).toBe('');
    expect(itemGroupProtocolLabel('fastgpt')).toBe('FastGPT');
    expect(itemGroupProtocolLabel('v1')).toBe('自建 Agent（v1）');
  });
});

describe('useItemGroups', /* 当前回调覆盖全局分组 Agent 配置 Hook 的加载、保存、删除与过期响应。 */ () => {
  beforeEach(/* 当前回调重置替身为成功默认值。 */ () => {
    vi.clearAllMocks();
    groupsMock.mockResolvedValue([groupFixture]);
    itemsMock.mockResolvedValue([]);
    createMock.mockResolvedValue(groupFixture);
    updateMock.mockResolvedValue(groupFixture);
    deleteMock.mockResolvedValue(undefined);
  });

  test('挂载即加载全部分组列表，不依赖账号选择，也不读商品候选', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值，Hook 不接收账号参数。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups());
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toEqual([groupFixture]));
    expect(groupsMock).toHaveBeenCalledWith(expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(itemsMock).not.toHaveBeenCalled();
  });

  test('保存只更新 Agent 配置，不调用新建与成员接口，成功后关闭编辑器并刷新', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups());
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开已有分组编辑器并改地址与令牌。 */ () => {
      result.current.openEdit(groupFixture);
      result.current.updateForm({ endpointUrl: 'https://new.example.com/api' });
      result.current.beginReplaceToken();
      result.current.setTokenValue('new-token');
    });
    // saved 保存本次保存是否成功。
    let saved = false;
    await act(/* 当前回调保存 Agent 配置。 */ async () => { saved = await result.current.save(); });
    expect(saved).toBe(true);
    expect(updateMock).toHaveBeenCalledWith('g1', expect.objectContaining({ endpoint_url: 'https://new.example.com/api', token_action: 'replace', token_value: 'new-token' }));
    expect(createMock).not.toHaveBeenCalled();
    expect(result.current.draft).toBeNull();
    expect(result.current.toast).toEqual({ type: 'success', text: '保存成功' });
    await waitFor(/* 当前回调轮询等待保存后刷新完成。 */ () => expect(groupsMock).toHaveBeenCalledTimes(2));
  });

  test('校验失败不发写请求，保存失败保留编辑器以便修正', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups());
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开编辑器并清空名称。 */ () => {
      result.current.openEdit(groupFixture);
      result.current.updateDraft({ name: '' });
    });
    await act(/* 当前回调在名称为空时保存。 */ async () => { await result.current.save(); });
    expect(result.current.toast).toEqual({ type: 'error', text: '请填写分组名称' });
    expect(updateMock).not.toHaveBeenCalled();
    updateMock.mockRejectedValueOnce(new Error('保存失败'));
    act(/* 当前回调恢复名称后再次保存。 */ () => result.current.updateDraft({ name: '数码组' }));
    await act(/* 当前回调保存并在配置阶段失败。 */ async () => { await result.current.save(); });
    expect(result.current.toast?.type).toBe('error');
    expect(result.current.draft).toMatchObject({ id: 'g1', name: '数码组' });
  });

  test('删除分组后刷新列表，正在编辑该组时关闭编辑器', /* 当前回调执行该行为用例。 */ async () => {
    // result 提供被测 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups());
    await waitFor(/* 当前回调轮询等待断言条件成立。 */ () => expect(result.current.groups).toHaveLength(1));
    act(/* 当前回调打开该分组编辑器。 */ () => result.current.openEdit(groupFixture));
    await act(/* 当前回调删除该分组。 */ async () => { await result.current.remove(groupFixture); });
    expect(deleteMock).toHaveBeenCalledWith('g1');
    expect(result.current.draft).toBeNull();
    expect(result.current.toast).toEqual({ type: 'success', text: '删除成功' });
  });

  test('重新加载时旧一代过期响应不覆盖新结果', /* 当前回调执行该行为用例。 */ async () => {
    // slow 是故意延迟完成的第一代分组请求。
    const slow = deferred<ItemGroup[]>();
    groupsMock.mockImplementationOnce(/* 当前回调返回由测试控制完成时机的挂起请求。 */ () => slow.promise);
    // result 提供 Hook 的最新返回值。
    const { result } = renderHook(/* 当前回调渲染被测 Hook。 */ () => useItemGroups());
    groupsMock.mockResolvedValueOnce([{ ...groupFixture, id: 'g9', name: '服饰组' }]);
    await act(/* 当前回调触发新一代重新加载。 */ async () => { await result.current.reload(); });
    expect(result.current.groups.map(/* group 是最新一代的分组。 */ group => group.id)).toEqual(['g9']);
    await act(/* 当前回调让旧一代过期响应此时到达。 */ async () => { slow.resolve([groupFixture]); await slow.promise; });
    expect(result.current.groups.map(/* group 是最新一代的分组。 */ group => group.id)).toEqual(['g9']);
  });
});

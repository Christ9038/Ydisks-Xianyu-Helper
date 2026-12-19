import { beforeEach, describe, expect, test, vi } from 'vitest';

// apiMocks 保存商品分组请求使用的契约客户端替身。
const apiMocks = vi.hoisted(/* apiMockFactory 创建 GET、POST、PUT 与 DELETE 请求替身。 */ () => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), del: vi.fn() }));

// ContractMockResult 是测试契约请求回调返回的最小响应模型。
interface ContractMockResult {
  // data 是契约客户端解码后的成功数据。
  data?: unknown;
}

vi.mock('../../../shared/api-contract/client', /* contractClientMockFactory 提供商品分组 API 测试依赖。 */ () => ({
  // contractClientMock 暴露当前测试覆盖的 GET 与 PUT 方法。
  contractClient: { GET: apiMocks.get, POST: apiMocks.post, PUT: apiMocks.put, DELETE: apiMocks.del },
  // contractMultipartBodyMock 保留其他导出以满足商品 API 模块初始化。
  contractMultipartBody: <T>(/* form 是调用方提交的原生表单。 */ form: FormData) => form as unknown as T,
  // runContractRequestMock 执行 feature adapter 构造的请求并返回成功数据。
  runContractRequest: /* runContractRequestMock 执行商品 API 请求回调。 */ async (/* execute 是待运行的契约请求动作。 */ execute: (signal: AbortSignal) => Promise<ContractMockResult>) => (await execute(new AbortController().signal)).data,
}));

import { assignItemGroup, assignItemsGroupBatch, createItemGroup, deleteItemGroup, getItemGroups, renameItemGroup } from './api';

describe('商品分组 API 适配器', /* itemGroupAPIAdapterSuite 验证分组列表归一与单商品改组请求。 */ () => {
  beforeEach(/* apiMockReset 重置每个用例的请求替身。 */ () => {
    vi.clearAllMocks();
    apiMocks.get.mockResolvedValue({ data: [{ id: 'g1', name: '领克组', enabled: true, item_ids: ['item-1'] }] });
    apiMocks.put.mockResolvedValue({ data: { success: true, group_id: 'g1' } });
    apiMocks.post.mockResolvedValue({ data: { id: 'g3', name: '新组', enabled: false, item_ids: [] } });
    apiMocks.del.mockResolvedValue({ data: { success: true } });
  });

  test('按账号读取分组并归一成员字段', /* getGroupsCase 验证 GET 路径与 item_ids 映射。 */ async () => {
    // groups 是归一后的分组摘要。
    const groups = await getItemGroups('account-1');
    expect(apiMocks.get).toHaveBeenCalledWith('/api/v1/item-groups/{cookie_id}', expect.objectContaining({
      params: { path: { cookie_id: 'account-1' } },
      signal: expect.any(AbortSignal),
    }));
    expect(groups).toEqual([{ id: 'g1', name: '领克组', enabled: true, itemIds: ['item-1'] }]);
  });

  test('单商品改组提交目标分组，空串表示移出', /* assignCase 验证 PUT 路径与 group_id 请求体。 */ async () => {
    // groupId 是服务端确认的改组后分组。
    const groupId = await assignItemGroup('account-1', 'item-1', 'g1');
    expect(apiMocks.put).toHaveBeenCalledWith('/api/v1/items/{cookie_id}/{item_id}/group', expect.objectContaining({
      params: { path: { cookie_id: 'account-1', item_id: 'item-1' } },
      body: { group_id: 'g1' },
      signal: expect.any(AbortSignal),
    }));
    expect(groupId).toBe('g1');
  });
  test('新建分组只建停用标签，Agent 字段补零值', /* createCase 验证 POST 路径与零值请求体。 */ async () => {
    // created 是归一后的新建分组摘要。
    const created = await createItemGroup('account-1', ' 新组 ');
    expect(apiMocks.post).toHaveBeenCalledWith('/api/v1/item-groups/{cookie_id}', expect.objectContaining({
      params: { path: { cookie_id: 'account-1' } },
      body: expect.objectContaining({ name: '新组', enabled: false, endpoint_url: '', protocol: 'fastgpt', request_timeout_seconds: 0, max_session_seconds: 0, token_action: 'retain' }),
      signal: expect.any(AbortSignal),
    }));
    expect(created).toEqual({ id: 'g3', name: '新组', enabled: false, itemIds: [] });
  });

  test('重命名只提交新名称，删除走分组路径', /* renameDeleteCase 验证改名与删除端点。 */ async () => {
    await renameItemGroup('account-1', 'g1', ' 领克新组 ');
    expect(apiMocks.put).toHaveBeenCalledWith('/api/v1/item-groups/{cookie_id}/{group_id}/name', expect.objectContaining({
      params: { path: { cookie_id: 'account-1', group_id: 'g1' } },
      body: { name: '领克新组' },
      signal: expect.any(AbortSignal),
    }));
    await deleteItemGroup('account-1', 'g1');
    expect(apiMocks.del).toHaveBeenCalledWith('/api/v1/item-groups/{cookie_id}/{group_id}', expect.objectContaining({
      params: { path: { cookie_id: 'account-1', group_id: 'g1' } },
      signal: expect.any(AbortSignal),
    }));
  });

  test('批量改组提交商品集合与目标分组，空串表示批量移出', /* batchCase 验证批量端点路径与结果归一。 */ async () => {
    apiMocks.put.mockResolvedValue({ data: { success: true, group_id: '', item_count: 2 } });
    // result 是服务端确认的批量移出结果。
    const result = await assignItemsGroupBatch('account-1', ['item-1', 'item-2'], '');
    expect(apiMocks.put).toHaveBeenCalledWith('/api/v1/items/{cookie_id}/group/batch', expect.objectContaining({
      params: { path: { cookie_id: 'account-1' } },
      body: { item_ids: ['item-1', 'item-2'], group_id: '' },
      signal: expect.any(AbortSignal),
    }));
    expect(result).toEqual({ groupId: '', itemCount: 2 });
  });
});

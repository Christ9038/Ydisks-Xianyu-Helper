import { beforeEach, describe, expect, test, vi } from 'vitest';

// apiMocks 保存商品分组请求使用的契约客户端替身。
const apiMocks = vi.hoisted(/* apiMockFactory 创建 GET 与 PUT 请求替身。 */ () => ({ get: vi.fn(), put: vi.fn() }));

// ContractMockResult 是测试契约请求回调返回的最小响应模型。
interface ContractMockResult {
  // data 是契约客户端解码后的成功数据。
  data?: unknown;
}

vi.mock('../../../shared/api-contract/client', /* contractClientMockFactory 提供商品分组 API 测试依赖。 */ () => ({
  // contractClientMock 暴露当前测试覆盖的 GET 与 PUT 方法。
  contractClient: { GET: apiMocks.get, PUT: apiMocks.put },
  // contractMultipartBodyMock 保留其他导出以满足商品 API 模块初始化。
  contractMultipartBody: <T>(/* form 是调用方提交的原生表单。 */ form: FormData) => form as unknown as T,
  // runContractRequestMock 执行 feature adapter 构造的请求并返回成功数据。
  runContractRequest: /* runContractRequestMock 执行商品 API 请求回调。 */ async (/* execute 是待运行的契约请求动作。 */ execute: (signal: AbortSignal) => Promise<ContractMockResult>) => (await execute(new AbortController().signal)).data,
}));

import { assignItemGroup, getItemGroups } from './api';

describe('商品分组 API 适配器', /* itemGroupAPIAdapterSuite 验证分组列表归一与单商品改组请求。 */ () => {
  beforeEach(/* apiMockReset 重置每个用例的请求替身。 */ () => {
    vi.clearAllMocks();
    apiMocks.get.mockResolvedValue({ data: [{ id: 'g1', name: '领克组', enabled: true, item_ids: ['item-1'] }] });
    apiMocks.put.mockResolvedValue({ data: { success: true, group_id: 'g1' } });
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
});

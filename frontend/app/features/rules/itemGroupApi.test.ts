import { beforeEach, describe, expect, test, vi } from 'vitest';

// getMock、postMock、putMock、deleteMock 是商品分组契约请求的共享客户端替身。
const { getMock, postMock, putMock, deleteMock } = vi.hoisted(/* clientMockFactory 创建契约客户端方法替身。 */ () => ({ getMock: vi.fn(), postMock: vi.fn(), putMock: vi.fn(), deleteMock: vi.fn() }));

// ContractMockResult 是测试契约请求回调返回的最小响应模型。
interface ContractMockResult {
  // data 是契约客户端解码出的成功响应。
  data?: unknown;
}

vi.mock('../../../shared/api-contract/client', /* contractClientModuleMockFactory 提供商品分组 API 适配测试所需的契约依赖。 */ () => ({
  // contractClient 只提供本测试覆盖的 GET、POST、PUT 与 DELETE 操作。
  contractClient: { GET: getMock, POST: postMock, PUT: putMock, DELETE: deleteMock },
  // runContractRequest 执行 feature adapter 传入的请求回调。
  runContractRequest: /* runContractRequestMock 执行 feature adapter 传入的契约请求回调。 */ async (/* execute 是 feature adapter 构造的契约请求动作。 */ execute: (signal: AbortSignal) => Promise<ContractMockResult>) => (await execute(new AbortController().signal)).data,
}));

import { createItemGroup, deleteItemGroup, getItemGroups, updateItemGroup, updateItemGroupItems } from './api';
import type { ItemGroupPayload } from './api';

// payload 是新建与更新共用的分组写入载荷基线，令牌命令为保留且携带遗留明文以验证不会外发。
const payload: ItemGroupPayload = {
  name: '领克签到', enabled: true, endpoint_url: 'https://agent.example.com/v1',
  request_timeout_seconds: 10, max_session_seconds: 60, order_context_enabled: true,
  protocol: 'fastgpt', model: '', system_prompt: '', token_action: 'retain', token_value: 'leftover',
  item_ids: ['item-1', 'item-2'],
};

describe('itemGroup API adapter', /* 当前回调验证商品分组适配器的路径、请求体映射与响应归一化。 */ () => {
  beforeEach(/* 当前回调重置全部契约替身。 */ () => {
    getMock.mockReset();
    postMock.mockReset();
    putMock.mockReset();
    deleteMock.mockReset();
  });

  test('读取分组列表归一标识、协议与商品集合', /* 当前回调执行该行为用例。 */ async () => {
    getMock.mockResolvedValueOnce({ data: { groups: [
      { id: 7, name: '领克签到', enabled: true, endpoint_url: 'https://a.example.com', token_configured: true, request_timeout_seconds: 8, max_session_seconds: 90, order_context_enabled: true, protocol: 'fastgpt', model: '', system_prompt: '', item_ids: ['item-1', 2, 'item-1', ' '] },
      { id: 'g2', name: '其他', protocol: 'gemini' },
    ] } });
    await expect(getItemGroups('a1')).resolves.toEqual([
      { id: '7', name: '领克签到', enabled: true, endpoint_url: 'https://a.example.com', token_configured: true, request_timeout_seconds: 8, max_session_seconds: 90, order_context_enabled: true, protocol: 'fastgpt', model: '', system_prompt: '', item_ids: ['item-1', '2'] },
      { id: 'g2', name: '其他', enabled: false, endpoint_url: '', token_configured: false, request_timeout_seconds: 15, max_session_seconds: 120, order_context_enabled: false, protocol: 'v1', model: '', system_prompt: '', item_ids: [] },
    ]);
    expect(getMock.mock.calls[0][0]).toBe('/api/v1/item-groups/{cookie_id}');
    expect(getMock.mock.calls[0][1].params.path).toEqual({ cookie_id: 'a1' });
    // 服务端实际直接返回数组，与 agent-replies 的裸响应形态一致。
    getMock.mockResolvedValueOnce({ data: [{ id: 'g3', name: '裸数组组' }] });
    await expect(getItemGroups('a1')).resolves.toMatchObject([{ id: 'g3', name: '裸数组组' }]);
    // data 包裹与空响应同样归一为空列表或分组集合。
    getMock.mockResolvedValueOnce({ data: { data: { groups: [{ id: 1, name: '包裹组' }] } } });
    await expect(getItemGroups('a1')).resolves.toMatchObject([{ id: '1', name: '包裹组' }]);
    getMock.mockResolvedValueOnce({ data: null });
    await expect(getItemGroups('a1')).resolves.toEqual([]);
  });

  test('新建与更新只在替换命令下携带令牌明文，配置请求不含商品集合', /* 当前回调执行该行为用例。 */ async () => {
    postMock.mockResolvedValueOnce({ data: { id: 9, name: '领克签到', enabled: true, token_configured: false, item_ids: ['item-1', 'item-2'] } });
    await expect(createItemGroup('a1', payload)).resolves.toMatchObject({ id: '9', name: '领克签到' });
    expect(postMock.mock.calls[0][0]).toBe('/api/v1/item-groups/{cookie_id}');
    expect(postMock.mock.calls[0][1].params.path).toEqual({ cookie_id: 'a1' });
    expect(postMock.mock.calls[0][1].body).toEqual({
      name: '领克签到', enabled: true, endpoint_url: 'https://agent.example.com/v1',
      request_timeout_seconds: 10, max_session_seconds: 60, order_context_enabled: true,
      protocol: 'fastgpt', model: '', system_prompt: '',
      token_action: 'retain', token: '',
    });
    // 替换命令携带新令牌，清除命令不携带遗留明文；group 包裹响应同样归一。
    putMock.mockResolvedValueOnce({ data: { group: { id: '9', name: '领克签到', token_configured: true } } });
    await expect(updateItemGroup('a1', '9', { ...payload, token_action: 'replace', token_value: 'new-token' })).resolves.toMatchObject({ id: '9', token_configured: true });
    expect(putMock.mock.calls[0][0]).toBe('/api/v1/item-groups/{cookie_id}/{group_id}');
    expect(putMock.mock.calls[0][1].params.path).toEqual({ cookie_id: 'a1', group_id: '9' });
    expect(putMock.mock.calls[0][1].body).toMatchObject({ token_action: 'replace', token: 'new-token' });
    putMock.mockResolvedValueOnce({ data: { id: '9' } });
    await updateItemGroup('a1', '9', { ...payload, token_action: 'clear' });
    expect(putMock.mock.calls[1][1].body).toMatchObject({ token_action: 'clear', token: '' });
  });

  test('保存商品集合与删除分组使用分组路径', /* 当前回调执行该行为用例。 */ async () => {
    putMock.mockResolvedValueOnce({ data: { success: true } });
    await updateItemGroupItems('a1', '9', ['item-3']);
    expect(putMock.mock.calls[0][0]).toBe('/api/v1/item-groups/{cookie_id}/{group_id}/items');
    expect(putMock.mock.calls[0][1].params.path).toEqual({ cookie_id: 'a1', group_id: '9' });
    expect(putMock.mock.calls[0][1].body).toEqual({ item_ids: ['item-3'] });
    deleteMock.mockResolvedValueOnce({ data: { success: true } });
    await deleteItemGroup('a1', '9');
    expect(deleteMock.mock.calls[0][0]).toBe('/api/v1/item-groups/{cookie_id}/{group_id}');
    expect(deleteMock.mock.calls[0][1].params.path).toEqual({ cookie_id: 'a1', group_id: '9' });
  });
});

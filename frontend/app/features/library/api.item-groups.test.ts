import { beforeEach, describe, expect, test, vi } from 'vitest';

// getMock 是全局分组列表读取的契约客户端替身。
const { getMock } = vi.hoisted(/* clientMockFactory 创建契约客户端 GET 替身。 */ () => ({ getMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* contractClientModuleMockFactory 提供分组选项 API 测试所需的契约依赖。 */ () => ({
  // contractClient 只提供本测试覆盖的 GET 操作。
  contractClient: { GET: getMock },
  // contractMultipartBody 保留其他导出以满足图片库 API 模块初始化。
  contractMultipartBody: <T>(/* form 是调用方提交的原生表单。 */ form: FormData) => form as unknown as T,
  // runContractRequest 执行 feature adapter 传入的请求回调并返回成功数据。
  runContractRequest: /* runContractRequestMock 执行适配器构造的契约请求回调。 */ async (/* execute 是适配器构造的契约请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是契约客户端解码后的成功数据。 */ data?: unknown }>) => (await execute(new AbortController().signal)).data,
}));

import { listItemGroupOptions } from './api';

describe('listItemGroupOptions', /* 验证模板分组选项只读全局分组一份。 */ () => {
  beforeEach(/* 重置契约客户端替身。 */ () => { vi.clearAllMocks(); });

  test('一次读取全局分组并归一为下拉选项，不带账号标注', /* 全局路径与字段映射。 */ async () => {
    getMock.mockResolvedValue({ data: [
      { id: 'g1', name: '数码组', enabled: true, items: [{ cookie_id: 'a1', item_id: 'item-1' }] },
      { id: 2, name: '服饰组', enabled: false, items: [] },
      { name: '无标识组', enabled: true },
    ] });
    // options 是归一后的全局分组下拉选项。
    const options = await listItemGroupOptions();
    expect(getMock).toHaveBeenCalledTimes(1);
    expect(getMock).toHaveBeenCalledWith('/api/v1/item-groups', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(options).toEqual([
      { id: 'g1', name: '数码组', enabled: true },
      { id: '2', name: '服饰组', enabled: false },
    ]);
  });

  test('空响应归一为空选项', /* 空列表不报错。 */ async () => {
    getMock.mockResolvedValue({ data: null });
    await expect(listItemGroupOptions()).resolves.toEqual([]);
  });
});

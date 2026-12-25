import { beforeEach,describe,expect,test,vi } from 'vitest';

// getMock 是契约客户端 GET 替身。
const getMock = vi.hoisted(/* 创建请求替身。 */ () => vi.fn());

vi.mock('../../../shared/api-contract/client', /* 提供最小契约客户端。 */ () => ({
  contractClient: { GET: getMock },
  runContractRequest: /* execute 是适配器构造的请求。 */ async (execute: (signal: AbortSignal) => Promise<{ /** data 是响应正文。 */ data: unknown }>) => (await execute(new AbortController().signal)).data,
}));

import { ApiError } from '../../../shared/http/client';
import { getItemSkuSpecs } from './api';
import { SkuReadBlockedError } from './models';

describe('getItemSkuSpecs', /* 验证字段归一与错误说明。 */ () => {
  beforeEach(/* 重置替身。 */ () => { getMock.mockReset(); });

  test('读取一次并转换规格字段', /* 不携带库存标识。 */ async () => {
    getMock.mockResolvedValue({ data: { success: true, data: { item_id: 'i', multi_spec: true, quantity: 3, skus: [{ key: 'k', label: '红', spec_name: '颜色', spec_value: '红', price_cents: 990, quantity: 3 }] } } });
    await expect(getItemSkuSpecs('acc', 'i')).resolves.toEqual({ multiSpec: true, skus: [{ specName: '颜色', specValue: '红', label: '红', priceCents: 990 }] });
    expect(getMock).toHaveBeenCalledTimes(1);
    expect(getMock).toHaveBeenCalledWith('/api/v1/items/{cookie_id}/{item_id}/stock', expect.objectContaining({ params: { path: { cookie_id: 'acc', item_id: 'i' } } }));
  });

  test.each(['platform_risk_verification', 'platform_session_expired'])('%s 转换为账号受限错误并保留原因', /* code 是账号级错误码。 */ async code => {
    getMock.mockRejectedValueOnce(new ApiError(502, { code, message: '账号受限', request_id: 'r' }));
    // failure 是适配器抛出的错误。
    const failure = await getItemSkuSpecs('acc', 'i').catch(/* error 是失败原因。 */ (error: unknown) => error);
    expect(failure).toBeInstanceOf(SkuReadBlockedError);
    expect((failure as Error).message).toBe('账号受限');
  });

  test('类目不支持时换成手动填写说明，其他错误原样抛出', /* 错误映射。 */ async () => {
    getMock.mockRejectedValueOnce(new ApiError(422, { code: 'item_edit_unsupported', message: '请在闲鱼 App 中修改库存', request_id: 'r' }));
    await expect(getItemSkuSpecs('acc', 'i')).rejects.toThrow('手动填写');
    // failure 是普通平台失败。
    const failure = new Error('网络错误');
    getMock.mockRejectedValueOnce(failure);
    await expect(getItemSkuSpecs('acc', 'i')).rejects.toBe(failure);
  });
});

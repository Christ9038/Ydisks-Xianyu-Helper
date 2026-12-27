import { describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../../shared/http/client';

// getMock 记录请求路径与参数；optionsMock 记录超时与取消选项。
const { getMock, optionsMock } = vi.hoisted(/* contractMocksFactory 创建契约 GET 与选项替身。 */ () => ({ getMock: vi.fn(), optionsMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* contractModuleFactory 提供违规详情适配所需契约替身。 */ () => ({
  // contractClient 暴露违规详情适配使用的 GET 方法。
  contractClient: { GET: getMock },
  // runContractRequest 执行适配器构造的 GET 动作并透传成功响应。
  runContractRequest: /* executeMock 执行契约请求动作。 */ async (/* execute 是适配器构造的请求动作。 */ execute: (signal: AbortSignal) => Promise<{ /** data 是成功响应体。 */ data?: unknown; /** error 是失败响应体。 */ error?: unknown }>, /* options 是超时与取消选项。 */ options?: unknown) => {
    optionsMock(options);
    // result 是契约请求动作返回的原始响应。
    const result = await execute(new AbortController().signal);
    if (result.error) throw new Error('contract-error');
    return result.data;
  },
}));

import { fetchSecurityViolationDetail, fetchSecurityViolations, isAccountBlockedError } from './api';

describe('fetchSecurityViolationDetail', /* 违规详情请求适配用例集合。 */ () => {
  test('携带账号与数字违规编号请求详情并返回 data', /* 验证详情路径、查询参数与响应解包。 */ async () => {
    getMock.mockResolvedValue({ data: { success: true, data: { punish_id: '1206345041129', item_id: '1108876813178', item_title: '测试商品' } } });
    await expect(fetchSecurityViolationDetail({ cookie_id: 'account-1', punish_id: 1206345041129 })).resolves.toEqual({ punish_id: '1206345041129', item_id: '1108876813178', item_title: '测试商品' });
    expect(getMock).toHaveBeenCalledWith('/api/v1/security/violations/detail', {
      params: { query: { cookie_id: 'account-1', punish_id: 1206345041129 } },
      signal: expect.any(AbortSignal),
    });
  });
});

describe('安全中心查询时限', /* 等待后台扫描的时限用例集合。 */ () => {
  test('列表与详情都使用 120 秒时限并保留取消信号', /* 验证排队等待扫描时不会按默认 30 秒超时。 */ async () => {
    getMock.mockResolvedValue({ data: { success: true, data: [] } });
    // signal 是页面传入的取消信号。
    const { signal } = new AbortController();
    await fetchSecurityViolations({ cookie_id: 'account-1' }, { signal });
    expect(optionsMock).toHaveBeenLastCalledWith({ timeoutMs: 120_000, signal });
    await fetchSecurityViolationDetail({ cookie_id: 'account-1', punish_id: 1 }, { signal });
    expect(optionsMock).toHaveBeenLastCalledWith({ timeoutMs: 120_000, signal });
  });
});

describe('isAccountBlockedError', /* 账号阻断错误识别用例集合。 */ () => {
  test.each([
    ['platform_risk_verification', true],
    ['platform_session_expired', true],
    ['platform_query_paused', true],
    ['http_502', false],
  ])('%s 是否属于账号阻断：%s', /* code、expected 是错误码与期望判断结果。 */ (code, expected) => {
    expect(isAccountBlockedError(new ApiError(502, { code, message: '失败', request_id: 'r1' }))).toBe(expected);
  });

  test('普通错误不属于账号阻断', /* 断言非接口错误仍可重试。 */ () => {
    expect(isAccountBlockedError(new Error('请求超时'))).toBe(false);
  });
});

import { expect, test, vi } from 'vitest';

// postMock 是契约客户端 POST 替身；runMock 记录请求控制参数。
const { postMock, runMock } = vi.hoisted(/* 创建契约客户端方法替身。 */ () => ({ postMock: vi.fn(), runMock: vi.fn() }));

vi.mock('../../../shared/api-contract/client', /* 提供卡密 API 适配测试所需的契约依赖。 */ () => ({
  contractClient: { GET: vi.fn(), POST: postMock, PUT: vi.fn(), DELETE: vi.fn() },
  contractMultipartBody: vi.fn(),
  runContractRequest: /* 执行请求回调并记录控制参数。 */ async (execute: (signal: AbortSignal) => Promise<{ /** data 是解码后的成功响应。 */ data?: unknown }>, options?: unknown) => {
    runMock(options);
    return (await execute(new AbortController().signal)).data;
  },
}));

import { testCardAPI } from './api';

test('卡密 API 测试的页面等待上限长于最长 60 秒请求超时且允许调用方覆盖', /* 当前回调验证超时与取消参数。 */ async () => {
  postMock.mockResolvedValue({ data: { status: 'success' } });
  // config 是超时配置为最大值的临时测试草稿。
  const config = { url: 'https://api.example.com', method: 'POST', timeout_seconds: 60, headers: '', params: '', body: '' } as unknown as Parameters<typeof testCardAPI>[0];
  // signal 是调用方传入的取消信号，必须原样保留。
  const signal = new AbortController().signal;
  await testCardAPI(config, 7, { signal });
  expect(postMock.mock.calls[0][0]).toBe('/api/v1/cards/test-api');
  expect(runMock).toHaveBeenLastCalledWith({ timeoutMs: 75_000, signal });
  await testCardAPI(config, undefined, { timeoutMs: 5 });
  expect(runMock).toHaveBeenLastCalledWith({ timeoutMs: 5 });
});

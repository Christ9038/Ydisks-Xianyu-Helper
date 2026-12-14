// @vitest-environment jsdom
import { act,renderHook,waitFor } from '@testing-library/react';
import { beforeEach,describe,expect,test,vi } from 'vitest';
import * as api from '../api';
import { useAccountProxies } from './hooks';
import type { AccountProxy } from './models';

vi.mock('../api', /* proxyApiMockFactory 提供代理 Hook 的确定性 API 替身。 */ () => ({
  listAccountProxies: vi.fn(),
  createAccountProxy: vi.fn(),
  updateAccountProxy: vi.fn(),
  deleteAccountProxy: vi.fn(),
  testAccountProxy: vi.fn(),
  assignAccountsToProxy: vi.fn(),
}));

// makeProxy 构造代理 UI 模型夹具。
const makeProxy = (id: number, name: string): AccountProxy => ({
  id, name, scheme: 'http', host: 'h', port: 1, username: '', hasPassword: false, accountIds: [],
  lastCheck: { ok: false, ip: '', latencyMs: 0, error: '', checkedAt: 0 },
});

// deferred 创建可手动结算的 Promise，用于构造请求乱序。
const deferred = <T,>() => {
  // resolve、reject 是外部可调用的结算函数。
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  // promise 是由外部结算的 Promise。
  const promise = new Promise<T>(/* executor 保存结算函数。 */ (res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
};

describe('useAccountProxies', /* 当前回调验证代理 Hook 的加载、失败、过期响应与变更动作。 */ () => {
  beforeEach(/* 当前回调重置 API 替身。 */ () => { vi.resetAllMocks(); });

  test('加载成功后暴露代理列表', /* 当前回调验证成功路径。 */ async () => {
    vi.mocked(api.listAccountProxies).mockResolvedValue([makeProxy(1, '东京')]);
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    await waitFor(/* 等待加载完成。 */ () => expect(hook.result.current.loading).toBe(false));
    expect(hook.result.current.proxies.map(/* proxy 是代理。 */ proxy => proxy.name)).toEqual(['东京']);
    expect(hook.result.current.error).toBe('');
  });

  test('加载失败时给出错误且不抛出', /* 当前回调验证失败路径。 */ async () => {
    vi.mocked(api.listAccountProxies).mockRejectedValue(new Error('网络错误'));
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    await waitFor(/* 等待失败结算。 */ () => expect(hook.result.current.error).toBe('网络错误'));
    expect(hook.result.current.loading).toBe(false);
    expect(hook.result.current.proxies).toEqual([]);
  });

  test('过期的加载响应不会覆盖最新结果', /* 当前回调验证乱序响应保护。 */ async () => {
    // first 是先发出的旧请求。
    const first = deferred<AccountProxy[]>();
    // second 是后发出的新请求。
    const second = deferred<AccountProxy[]>();
    vi.mocked(api.listAccountProxies).mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    // reloading 是第二次加载的 Promise。
    let reloading!: Promise<void>;
    act(/* 触发第二次加载。 */ () => { reloading = hook.result.current.reload(); });
    await act(/* 先结算新请求，再结算旧请求。 */ async () => {
      second.resolve([makeProxy(2, '新')]);
      await reloading;
      first.resolve([makeProxy(1, '旧')]);
      await first.promise;
    });
    expect(hook.result.current.proxies.map(/* proxy 是代理。 */ proxy => proxy.name)).toEqual(['新']);
  });

  test('卸载会取消在途加载且不再写状态', /* 当前回调验证取消语义。 */ async () => {
    // pending 是可手动结算的在途请求。
    const pending = deferred<AccountProxy[]>();
    // signal 是 Hook 传给 API 的取消信号。
    let signal: AbortSignal | undefined;
    vi.mocked(api.listAccountProxies).mockImplementation(/* 记录取消信号。 */ options => { signal = options?.signal; return pending.promise; });
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    hook.unmount();
    expect(signal?.aborted).toBe(true);
    await act(/* 卸载后结算旧请求。 */ async () => { pending.resolve([makeProxy(1, '旧')]); await pending.promise; });
  });

  test('创建、更新、删除、转移都会在成功后刷新列表', /* 当前回调验证变更动作。 */ async () => {
    vi.mocked(api.listAccountProxies).mockResolvedValue([]);
    vi.mocked(api.createAccountProxy).mockResolvedValue({ affectedAccountIds: [], restartFailures: [], routesPending: false });
    vi.mocked(api.updateAccountProxy).mockResolvedValue({ affectedAccountIds: [], restartFailures: [], routesPending: false });
    vi.mocked(api.deleteAccountProxy).mockResolvedValue(undefined);
    vi.mocked(api.assignAccountsToProxy).mockResolvedValue({ affectedAccountIds: ['a'], restartFailures: [], routesPending: false });
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.loading).toBe(false));
    // input 是代理表单输入夹具。
    const input = { name: 'n', scheme: 'http' as const, host: 'h', port: 1, username: '' };
    await act(/* 依次执行四类变更。 */ async () => {
      await hook.result.current.create(input);
      await hook.result.current.update(1, input);
      await hook.result.current.remove(1);
      await hook.result.current.assign(['a'], null);
    });
    expect(api.listAccountProxies).toHaveBeenCalledTimes(5);
    expect(api.assignAccountsToProxy).toHaveBeenCalledWith(['a'], null);
  });

  test('变更失败时错误向调用方抛出且不刷新', /* 当前回调验证失败路径。 */ async () => {
    vi.mocked(api.listAccountProxies).mockResolvedValue([]);
    vi.mocked(api.assignAccountsToProxy).mockRejectedValue(new Error('越权'));
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.loading).toBe(false));
    await expect(hook.result.current.assign(['a'], 1)).rejects.toThrow('越权');
    expect(api.listAccountProxies).toHaveBeenCalledTimes(1);
  });

  test('连通性检测结果只合并到对应代理', /* 当前回调验证函数式更新。 */ async () => {
    vi.mocked(api.listAccountProxies).mockResolvedValue([makeProxy(1, 'A'), makeProxy(2, 'B')]);
    vi.mocked(api.testAccountProxy).mockResolvedValue({ ...makeProxy(2, 'B'), lastCheck: { ok: true, ip: '1.2.3.4', latencyMs: 5, error: '', checkedAt: 9 } });
    const hook = renderHook(/* 渲染 Hook。 */ () => useAccountProxies());
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.proxies).toHaveLength(2));
    await act(/* 检测代理 2。 */ async () => { await hook.result.current.test(2); });
    expect(hook.result.current.proxies[0].lastCheck.checkedAt).toBe(0);
    expect(hook.result.current.proxies[1].lastCheck.ip).toBe('1.2.3.4');
  });
});

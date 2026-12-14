import { beforeEach,describe,expect,test,vi } from 'vitest';

// runMock 是共享契约运行时替身：直接执行请求工厂并返回其结果，便于断言请求形状。
const contractMocks = vi.hoisted(/* contractMockFactory 创建契约客户端替身。 */ () => ({
  GET: vi.fn(), POST: vi.fn(), PUT: vi.fn(), DELETE: vi.fn(),
}));

vi.mock('../../../shared/api-contract/client', /* contractClientMockFactory 提供契约客户端与运行器替身。 */ () => ({
  contractClient: contractMocks,
  runContractRequest: /* runContractRequestMock 直接执行请求工厂。 */ (factory: (signal: AbortSignal) => Promise<unknown>) => factory(new AbortController().signal).then(/* result 是 openapi-fetch 的结果包，真实运行器返回其 data。 */ (result: any) => result.data),
}));

import { assignAccountsToProxy,createAccountProxy,deleteAccountProxy,listAccountProxies,testAccountProxy,toProxy,updateAccountProxy } from './api';

// dto 是后端代理响应夹具。
const dto = { id: 3, name: '东京', scheme: 'socks5', host: 'h', port: 1080, username: 'u', has_password: true, account_ids: ['a'], last_check: { ok: true, ip: '1.1.1.1', latency_ms: 8, error: '', checked_at: 5 } };

describe('账号代理 API 适配器', /* 当前回调验证 DTO 转换与请求形状。 */ () => {
  beforeEach(/* 当前回调重置契约客户端替身。 */ () => { vi.resetAllMocks(); });

  test('toProxy 转换字段并对缺省值与未知协议做归一', /* 当前回调验证归一化。 */ () => {
    expect(toProxy(dto as never)).toMatchObject({ id: 3, scheme: 'socks5', hasPassword: true, accountIds: ['a'], lastCheck: { ok: true, ip: '1.1.1.1', latencyMs: 8, checkedAt: 5 } });
    // bare 是缺省字段与未知协议的代理 DTO 转换结果。
    const bare = toProxy({ id: 1, name: 'x', scheme: 'weird', host: 'h', port: 1, username: '', has_password: false } as never);
    expect(bare.scheme).toBe('http');
    expect(bare.accountIds).toEqual([]);
    expect(bare.lastCheck.checkedAt).toBe(0);
  });

  test('列表、创建、更新、删除、检测、转移的请求形状正确且不带空密码', /* 当前回调验证各接口。 */ async () => {
    contractMocks.GET.mockResolvedValue({ data: { data: [dto] } });
    contractMocks.POST.mockResolvedValueOnce({ data: { data: dto, affected_account_ids: ['a'], restart_failures: [{ account_id: 'a', message: 'm' }] } });
    contractMocks.PUT.mockResolvedValue({ data: { data: dto, affected_account_ids: [], restart_failures: [] } });
    contractMocks.DELETE.mockResolvedValue({ data: { success: true } });
    expect(await listAccountProxies()).toHaveLength(1);
    // input 是带空密码和多余空白的表单输入。
    const input = { name: ' n ', scheme: 'http' as const, host: ' h ', port: 1, username: ' u ', password: '', accountIds: ['a'] };
    // created 是创建结果。
    const created = await createAccountProxy(input);
    expect(created.restartFailures).toEqual([{ accountId: 'a', message: 'm' }]);
    expect(contractMocks.POST).toHaveBeenCalledWith('/api/v1/account-proxies', expect.objectContaining({ body: { name: 'n', scheme: 'http', host: 'h', port: 1, username: 'u', account_ids: ['a'] } }));
    await updateAccountProxy(3, { ...input, password: 'pw', clearPassword: true });
    expect(contractMocks.PUT).toHaveBeenCalledWith('/api/v1/account-proxies/{proxy_id}', expect.objectContaining({ params: { path: { proxy_id: '3' } }, body: expect.objectContaining({ password: 'pw', clear_password: true }) }));
    await deleteAccountProxy(3);
    expect(contractMocks.DELETE).toHaveBeenCalledWith('/api/v1/account-proxies/{proxy_id}', expect.objectContaining({ params: { path: { proxy_id: '3' } } }));
    contractMocks.POST.mockResolvedValueOnce({ data: { data: dto } });
    expect((await testAccountProxy(3)).id).toBe(3);
    contractMocks.PUT.mockResolvedValueOnce({ data: { affected_account_ids: ['a'], restart_failures: [] } });
    // assigned 是转移结果。
    const assigned = await assignAccountsToProxy(['a'], null);
    expect(assigned.affectedAccountIds).toEqual(['a']);
    expect(assigned.routesPending).toBe(false);
    expect(contractMocks.PUT).toHaveBeenLastCalledWith('/api/v1/accounts/proxy-assignment', expect.objectContaining({ body: { account_ids: ['a'], proxy_id: null } }));
    // 路由刷新失败时响应带 routes_pending，适配器必须把它传给界面提示。
    contractMocks.PUT.mockResolvedValueOnce({ data: { affected_account_ids: ['a'], restart_failures: [], routes_pending: true } });
    expect((await assignAccountsToProxy(['a'], 3)).routesPending).toBe(true);
  });
});

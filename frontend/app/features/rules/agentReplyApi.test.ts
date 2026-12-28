import { beforeEach, describe, expect, test, vi } from 'vitest';

// getMock、putMock、postMock 是 Agent 回复契约请求的共享客户端替身；runMock 记录请求控制参数。
const { getMock, putMock, postMock, runMock } = vi.hoisted(/* clientMockFactory 创建契约客户端方法替身。 */ () => ({ getMock: vi.fn(), putMock: vi.fn(), postMock: vi.fn(), runMock: vi.fn() }));

// ContractMockResult 是测试契约请求回调返回的最小响应模型。
interface ContractMockResult {
  // data 是契约客户端解码出的成功响应。
  data?: unknown;
}

vi.mock('../../../shared/api-contract/client', /* contractClientModuleMockFactory 提供 Agent 回复 API 适配测试所需的契约依赖。 */ () => ({
  // contractClient 只提供本测试覆盖的 GET、PUT 与 POST 操作。
  contractClient: { GET: getMock, PUT: putMock, POST: postMock },
  // runContractRequest 执行 feature adapter 传入的请求回调。
  runContractRequest: /* runContractRequestMock 执行 feature adapter 传入的契约请求回调。 */ async (/* execute 是 feature adapter 构造的契约请求动作。 */ execute: (signal: AbortSignal) => Promise<ContractMockResult>, /* options 是取消与超时控制参数。 */ options?: unknown) => {
    runMock(options);
    return (await execute(new AbortController().signal)).data;
  },
}));

import { getAgentReplySettings, saveAgentReplySettings, testAgentReplyConnection } from './api';
import type { AgentReplyPayload } from './api';

// payload 是保存与测试共用的表单载荷基线。
const payload: AgentReplyPayload = { enabled: true, endpoint_url: 'https://agent.example.com/v1', request_timeout_seconds: 10, max_session_seconds: 60, order_context_enabled: true, protocol: 'v1', model: '', system_prompt: '', token_action: 'retain', token_value: 'leftover' };

describe('agentReply API adapter', /* 当前回调验证 Agent 回复适配器的路径、请求体映射与响应归一化。 */ () => {
  beforeEach(/* 当前回调重置全部契约替身。 */ () => {
    getMock.mockReset();
    putMock.mockReset();
    postMock.mockReset();
    runMock.mockReset();
  });

  test('个人范围使用同一契约但不向管理 API 发送账号或用户标识', /* 验证全局配置三个入口的固定路径与共享字段。 */ async () => {
    getMock.mockResolvedValue({ data: { cookie_id: '', enabled: false } });
    putMock.mockResolvedValue({ data: { cookie_id: '', enabled: true } });
    postMock.mockResolvedValue({ data: { status: 'ok', reply_count: 0 } });
    await getAgentReplySettings('local-state-key', undefined, 'personal');
    await saveAgentReplySettings('local-state-key', payload, 'personal');
    await testAgentReplyConnection('local-state-key', payload, undefined, 'personal');
    expect(getMock.mock.calls[0][0]).toBe('/api/v1/global-agent-reply');
    expect(putMock.mock.calls[0][0]).toBe('/api/v1/global-agent-reply');
    expect(postMock.mock.calls[0][0]).toBe('/api/v1/global-agent-reply/test');
    expect(getMock.mock.calls[0][1]).not.toHaveProperty('params');
    expect(putMock.mock.calls[0][1].body).not.toHaveProperty('user_id');
    expect(putMock.mock.calls[0][1].body).not.toHaveProperty('cookie_id');
    expect(postMock.mock.calls[0][1].body.token).toEqual({ action: 'retain', value: '' });
  });

  test('读取配置使用账号路径并归一缺失字段', /* 当前回调执行该行为用例。 */ async () => {
    getMock.mockResolvedValueOnce({ data: { cookie_id: 'a1', enabled: true, endpoint_url: 'https://a.example.com', token_configured: true, request_timeout_seconds: 8, max_session_seconds: 90, order_context_enabled: true } });
    await expect(getAgentReplySettings('a1')).resolves.toEqual({ cookie_id: 'a1', enabled: true, endpoint_url: 'https://a.example.com', token_configured: true, request_timeout_seconds: 8, max_session_seconds: 90, order_context_enabled: true, protocol: 'v1', model: '', system_prompt: '' });
    expect(getMock.mock.calls[0][0]).toBe('/api/v1/agent-replies/{cookie_id}');
    expect(getMock.mock.calls[0][1].params.path).toEqual({ cookie_id: 'a1' });
    // 缺失或类型错误的字段回退到关闭状态与默认超时，账号标识回退到请求账号。
    getMock.mockResolvedValueOnce({ data: { enabled: 'yes', endpoint_url: 3 } });
    await expect(getAgentReplySettings('a2')).resolves.toEqual({ cookie_id: 'a2', enabled: false, endpoint_url: '', token_configured: false, request_timeout_seconds: 15, max_session_seconds: 120, order_context_enabled: false, protocol: 'v1', model: '', system_prompt: '' });
    getMock.mockResolvedValueOnce({ data: null });
    await expect(getAgentReplySettings('a3')).resolves.toMatchObject({ cookie_id: 'a3', enabled: false });
  });

  test('保存只在替换命令下携带令牌明文', /* 当前回调执行该行为用例。 */ async () => {
    putMock.mockResolvedValue({ data: { cookie_id: 'a1', enabled: true, endpoint_url: 'https://agent.example.com/v1', token_configured: true, request_timeout_seconds: 10, max_session_seconds: 60 } });
    await saveAgentReplySettings('a1', payload);
    expect(putMock.mock.calls[0][0]).toBe('/api/v1/agent-replies/{cookie_id}');
    expect(putMock.mock.calls[0][1].body).toEqual({ enabled: true, endpoint_url: 'https://agent.example.com/v1', request_timeout_seconds: 10, max_session_seconds: 60, order_context_enabled: true, protocol: 'v1', model: '', system_prompt: '', token: { action: 'retain', value: '' } });
    await saveAgentReplySettings('a1', { ...payload, token_action: 'replace', token_value: 'new-token' });
    expect(putMock.mock.calls[1][1].body.token).toEqual({ action: 'replace', value: 'new-token' });
    // 清除命令不携带遗留明文。
    await saveAgentReplySettings('a1', { ...payload, token_action: 'clear' });
    expect(putMock.mock.calls[2][1].body.token).toEqual({ action: 'clear', value: '' });
  });

  test('协议字段：读取时校验取值，保存与测试按协议映射请求体', /* 当前回调执行该行为用例。 */ async () => {
    // 服务端返回 anthropic 协议及模型；未知协议回退到 v1。
    getMock.mockResolvedValueOnce({ data: { protocol: 'anthropic', model: 'claude-x', system_prompt: '你是客服' } });
    await expect(getAgentReplySettings('a1')).resolves.toMatchObject({ protocol: 'anthropic', model: 'claude-x', system_prompt: '你是客服' });
    // 新增的 dify、fastgpt 协议被原样接受。
    getMock.mockResolvedValueOnce({ data: { protocol: 'dify' } });
    await expect(getAgentReplySettings('a1')).resolves.toMatchObject({ protocol: 'dify' });
    getMock.mockResolvedValueOnce({ data: { protocol: 'fastgpt' } });
    await expect(getAgentReplySettings('a1')).resolves.toMatchObject({ protocol: 'fastgpt' });
    getMock.mockResolvedValueOnce({ data: { protocol: 'gemini', model: 3, system_prompt: null } });
    await expect(getAgentReplySettings('a1')).resolves.toMatchObject({ protocol: 'v1', model: '', system_prompt: '' });
    // 保存与测试都携带协议和模型；系统提示词只随保存提交。
    putMock.mockResolvedValue({ data: {} });
    await saveAgentReplySettings('a1', { ...payload, protocol: 'openai', model: 'gpt-x', system_prompt: 'p' });
    expect(putMock.mock.calls[0][1].body).toMatchObject({ protocol: 'openai', model: 'gpt-x', system_prompt: 'p' });
    postMock.mockResolvedValue({ data: { status: 'ok' } });
    await testAgentReplyConnection('a1', { ...payload, protocol: 'openai', model: 'gpt-x', system_prompt: 'p' });
    expect(postMock.mock.calls[0][1].body).toMatchObject({ protocol: 'openai', model: 'gpt-x' });
    expect(postMock.mock.calls[0][1].body).not.toHaveProperty('system_prompt');
  });

  test('连接测试映射请求体并校验诊断状态', /* 当前回调执行该行为用例。 */ async () => {
    postMock.mockResolvedValueOnce({ data: { status: 'ok', status_code: 200, duration_ms: 12, handled: true, working: false, reply_count: 2 } });
    await expect(testAgentReplyConnection('a1', { ...payload, token_action: 'replace', token_value: 't' })).resolves.toEqual({ status: 'ok', status_code: 200, duration_ms: 12, handled: true, working: false, reply_count: 2 });
    expect(postMock.mock.calls[0][0]).toBe('/api/v1/agent-replies/{cookie_id}/test');
    expect(postMock.mock.calls[0][1].body).toEqual({ endpoint_url: 'https://agent.example.com/v1', request_timeout_seconds: 10, protocol: 'v1', model: '', token: { action: 'replace', value: 't' } });
    // 未知状态与缺失字段按不可达归一，数值字段回退为 0。
    postMock.mockResolvedValueOnce({ data: { status: 'weird' } });
    await expect(testAgentReplyConnection('a1', payload)).resolves.toEqual({ status: 'unreachable', status_code: 0, duration_ms: 0, handled: false, working: false, reply_count: 0 });
    postMock.mockResolvedValueOnce({ data: 'oops' });
    await expect(testAgentReplyConnection('a1', payload)).resolves.toMatchObject({ status: 'unreachable' });
  });

  test('连接测试的页面等待上限长于最长请求超时且允许调用方覆盖', /* 当前回调验证两种范围的超时参数。 */ async () => {
    postMock.mockResolvedValue({ data: { status: 'ok' } });
    // signal 是调用方传入的取消信号，必须原样保留。
    const signal = new AbortController().signal;
    await testAgentReplyConnection('a1', payload, { signal });
    expect(runMock).toHaveBeenLastCalledWith({ timeoutMs: 45_000, signal });
    await testAgentReplyConnection('a1', payload, { timeoutMs: 5 }, 'personal');
    expect(runMock).toHaveBeenLastCalledWith({ timeoutMs: 5 });
  });
});

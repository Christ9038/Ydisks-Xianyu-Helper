import type { OperationResponse,SystemSettings } from './models';
import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import { normalizeSystemSettingsUpdate,SENSITIVE_SYSTEM_SETTING_KEYS } from '../../../shared/api-contract/settings';
import { type RequestControlOptions } from '../../../shared/http/client';
import type { SystemSettingsUpdate } from '../../../shared/api-contract/settings';
export type * from './models';
export { normalizeSystemSettingsUpdate,SENSITIVE_SYSTEM_SETTING_KEYS } from '../../../shared/api-contract/settings';
export type { SensitiveSettingChange,SystemSettingsUpdate } from '../../../shared/api-contract/settings';

/** 设置页面使用的会话状态传输契约，避免跨 feature 依赖。 */
export interface SettingsSessionStatusResponse {
  /** 当前浏览器会话是否已认证。 */
  authenticated: boolean;
  /** 服务是否已经完成首次管理员初始化。 */
  initialized?: boolean;
  /** 当前用户的数据库标识。 */
  user_id?: number;
  /** 当前用户的登录名称。 */
  username?: string;
  /** 当前用户是否具有管理员权限。 */
  is_admin?: boolean;
}

/** 将服务端可兼容的字符串和数值设置归一为 UI 可消费的只读契约。 */
const normalizeSettings = (settings: Record<string, unknown>): SystemSettings => {
  // result 是不修改原始响应的设置副本。
  const result: Record<string, unknown> = { ...settings };
  // sensitiveKey 是当前需要转为布尔状态的敏感键。
  for (const /* sensitiveKey 是当前需要读取配置状态的敏感设置键。 */ sensitiveKey of SENSITIVE_SYSTEM_SETTING_KEYS) {
    // configuredKey 是敏感键对应的配置状态字段。
    const configuredKey = `${sensitiveKey}_configured`;
    if (configuredKey in result) result[configuredKey] = result[configuredKey] === true || result[configuredKey] === 'true';
  }
  if ('renewal_log_retention_days' in result) {
    // days 是完成数值转换后的日志保留天数。
    const days = Number(result.renewal_log_retention_days);
    result.renewal_log_retention_days = Number.isFinite(days) ? days : 10;
  }
  if ('outbound_http_public_only' in result) {
    // publicOnly 保存统一出站策略的布尔状态，兼容旧服务端返回的字符串。
    result.outbound_http_public_only = result.outbound_http_public_only === true || result.outbound_http_public_only === 'true';
  }
  return result as SystemSettings;
};

/** 修改当前管理员的密码。 */
export const changePassword = async (currentPassword: string, newPassword: string): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次管理员密码更新请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/session/password', { body: { current_password: currentPassword, new_password: newPassword }, signal }), { skipAuthLogout: true });

/** 修改当前管理员的登录名称与可选密码。 */
export const updateLoginCredentials = async (data: { /** 当前密码用于服务端重新验证身份。 */ current_password: string; /** 新的管理员名称。 */ new_username: string; /** 可选的新密码。 */ new_password?: string }, options?: RequestControlOptions): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次管理员凭据更新请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/session/credentials', { body: data, signal }), { ...options, skipAuthLogout: true });

/** 获取系统设置；仅保留敏感值是否已配置的状态，不接收敏感明文。 */
export const getSystemSettings = async (options?: RequestControlOptions): Promise<SystemSettings> => {
  // response 是 OpenAPI 约束的脱敏系统设置键值对象。
  const response = await runContractRequest(/* signal 是本次系统设置读取请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/settings/system', { signal }), options);
  return normalizeSettings(response);
};

/** 保存普通系统配置和敏感设置命令。 */
export const updateSystemSettings = async (settings: Partial<SystemSettings> | SystemSettingsUpdate, options?: RequestControlOptions): Promise<OperationResponse> =>
  runContractRequest(/* signal 是本次系统设置更新请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/settings/system', {
    body: normalizeSystemSettingsUpdate(settings),
    signal,
  }), options);

/** AIProtocol 是全局 AI 接口协议：openai 兼容或 anthropic。 */
export type AIProtocol = 'openai' | 'anthropic';

/** 向服务端请求指定人工智能服务的可用模型列表；protocol 决定服务端使用的接口格式。 */
export const fetchAIModels = async (baseURL: string, apiKey = '', options?: RequestControlOptions, protocol: AIProtocol = 'openai'): Promise<string[]> => {
  // response 是模型发现接口的具名响应。
  const response = await runContractRequest(/* signal 是本次模型发现请求的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/ai-models', {
    body: { base_url: baseURL, api_key: apiKey, protocol },
    signal,
  }), options);
  return Array.isArray(response.models) ? response.models : [];
};

/** AI 连接测试结果。 */
export interface AIConnectionTestResult {
  /** 测试是否成功。 */
  success: boolean;
  /** 实际被测试的模型名称。 */
  model: string;
  /** 请求耗时毫秒数。 */
  latency_ms: number;
  /** 模型回复摘要。 */
  reply: string;
}

/** 发送一次最小对话请求验证 AI API 地址、密钥和模型的组合是否可用。 */
export const testAIConnection = async (baseURL: string, apiKey: string, model: string, options?: RequestControlOptions, protocol: AIProtocol = 'openai'): Promise<AIConnectionTestResult> => {
  // response 是由版本化 OpenAPI operation 校验后的非敏感连接诊断结果。
  const response = await runContractRequest(/* signal 是本次长时连接测试的超时与取消控制信号。 */ signal => contractClient.POST('/api/v1/settings/ai-test', {
    body: { base_url: baseURL, api_key: apiKey, model, protocol },
    signal,
  }), { timeoutMs: 60_000, ...options });
  return response;
};

/** 在保存登录凭据前读取当前会话状态。 */
export const verifySession = async (options?: RequestControlOptions): Promise<SettingsSessionStatusResponse> =>
  runContractRequest(/* signal 是本次设置页会话校验请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/session', { signal }), options);


/** 外部 API 访问令牌允许签发的最小权限。 */
export type APIAccessScope =
  | 'accounts:read'
  | 'items:read'
  | 'items:publish'
  | 'items:unpublish'
  | 'orders:read'
  | 'orders:ship'
  | 'chat:read'
  | 'chat:send'
  | 'chat:takeover'
  | 'replies:manage'
  | 'automation:read'
  | 'automation:manage'
  | 'cards:read'
  | 'cards:manage'
  | 'library:read'
  | 'library:manage'
  | 'accounts:manage'
  | 'items:manage'
  | 'chat:manage'
  | 'analytics:read'
  | 'notifications:read'
  | 'violations:read';

/** 外部 API 访问令牌的非敏感管理摘要。 */
export interface APIAccessTokenSummary {
  /** 本地令牌记录标识。 */
  id: string;
  /** 用户为令牌设置的用途名称。 */
  name: string;
  /** 仅用于识别令牌的公开前缀。 */
  prefix: string;
  /** 令牌被授予的权限集合。 */
  scopes: APIAccessScope[];
  /** 签发时间的 Unix 秒数。 */
  created_at: number;
  /** 失效时间的 Unix 秒数。 */
  expires_at: number;
  /** 最近一次认证成功时间；0 表示尚未使用。 */
  last_used_at: number;
  /** 撤销时间；0 表示尚未撤销。 */
  revoked_at: number;
  /** 每小时写请求上限，0 表示不限。 */
  write_limit_per_hour: number;
}

/** 一条令牌写请求审计记录。 */
export interface APIAccessTokenAuditEntry {
  /** 审计记录标识。 */
  id: number;
  /** HTTP 方法。 */
  method: string;
  /** 请求路径，不含查询串与请求体。 */
  path: string;
  /** 响应状态码；0 表示结果未知。 */
  status: number;
  /** 请求时间的 Unix 秒数。 */
  created_at: number;
}

/** 令牌列表接口的响应。 */
export interface APIAccessTokenListResponse {
  /** 请求是否成功。 */
  success: boolean;
  /** 当前用户拥有的令牌摘要。 */
  data: APIAccessTokenSummary[];
}

/** 新令牌签发响应；token 只在创建时返回一次。 */
export interface APIAccessTokenCreatedResponse {
  /** 请求是否成功。 */
  success: boolean;
  /** 新生成的明文令牌。 */
  token: string;
  /** 不含明文或摘要的令牌管理信息。 */
  data: APIAccessTokenSummary;
}

/** 列出当前用户拥有的外部 API 访问令牌。 */
export const listAPIAccessTokens = async (): Promise<APIAccessTokenListResponse> =>
  runContractRequest(signal => contractClient.GET('/api/v1/access-tokens', { signal }));

/** 签发外部 API 访问令牌；明文只在本次响应中返回。 */
export const createAPIAccessToken = async (input: {
  /** 令牌用途名称。 */
  name: string;
  /** 本次令牌授予的最小权限集合。 */
  scopes: APIAccessScope[];
  /** 有效期天数，0 由服务端使用默认值。 */
  expires_in_days: number;
  /** 每小时写请求上限，未选择不限时默认每小时 60 次。 */
  write_limit_per_hour?: number;
  /** 显式选择不限时设为 true，并省略有限的写请求上限。 */
  unlimited_writes?: boolean;
}): Promise<APIAccessTokenCreatedResponse> =>
  runContractRequest(signal => contractClient.POST('/api/v1/access-tokens', { body: input, signal }));

/** 撤销当前用户拥有的指定外部 API 访问令牌。 */
export const revokeAPIAccessToken = async (tokenId: string): Promise<{ /** 撤销请求是否成功。 */ success: boolean }> =>
  runContractRequest(/* signal 是本次撤销请求的取消信号。 */ signal => contractClient.DELETE('/api/v1/access-tokens/{token_id}', {
    params: { path: { token_id: tokenId } },
    signal,
  }));

/** 读取当前用户某个令牌的最近写请求审计；signal 由调用方用于取消过期读取。 */
export const listAPIAccessTokenAudit = async (tokenId: string, signal?: AbortSignal): Promise<{ /** 读取是否成功。 */ success: boolean; /** 按时间倒序的记录。 */ data: APIAccessTokenAuditEntry[] }> =>
  runContractRequest(
    /* requestSignal 是合并调用方取消后的请求信号。 */
    requestSignal => contractClient.GET('/api/v1/access-tokens/{token_id}/audit', { params: { path: { token_id: tokenId } }, signal: requestSignal }),
    { signal },
  );

/** 局域网访问开关的 UI 模型。 */
export interface NetworkAccessState {
  /** 当前部署是否允许切换监听范围；false 时界面不展示开关。 */
  configurable: boolean;
  /** 已保存、服务重启后生效的开关值。 */
  allowLanAccess: boolean;
  /** 服务当前实际监听地址。 */
  listenAddr: string;
  /** 已保存的值是否仍需重启服务才能生效。 */
  restartRequired: boolean;
}

/** 把局域网访问响应归一为 UI 模型。 */
const toNetworkAccessState = (response: { /** 是否可配置。 */ configurable: boolean; /** 已保存开关。 */ allow_lan_access: boolean; /** 监听地址。 */ listen_addr: string; /** 是否需重启。 */ restart_required: boolean }): NetworkAccessState => ({
  configurable: response.configurable === true,
  allowLanAccess: response.allow_lan_access === true,
  listenAddr: response.listen_addr,
  restartRequired: response.restart_required === true,
});

/** 读取当前部署的局域网访问状态。 */
export const getNetworkAccess = async (options?: RequestControlOptions): Promise<NetworkAccessState> =>
  toNetworkAccessState(await runContractRequest(/* signal 是本次读取请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/settings/network-access', { signal }), options));

/** 保存局域网访问开关；新的监听范围在服务重启后生效。 */
export const updateNetworkAccess = async (allowLanAccess: boolean, options?: RequestControlOptions): Promise<NetworkAccessState> =>
  toNetworkAccessState(await runContractRequest(/* signal 是本次保存请求的超时与取消控制信号。 */ signal => contractClient.PUT('/api/v1/settings/network-access', { body: { allow_lan_access: allowLanAccess }, signal }), options));

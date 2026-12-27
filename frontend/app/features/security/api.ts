// 安全中心（闲气值 + 违规记录）只读查询。
import { ApiError, type RequestControlOptions } from '../../../shared/http/client';
import { contractClient, runContractRequest } from '../../../shared/api-contract/client';
import type { SecurityViolationDetailTransport, SecurityViolationListTransport, SecurityViolationTransport } from '../../../shared/api-contract/security';

export type * from './types';

/** SecurityViolation 表示一条违规记录（对齐卖家工作台「安全中心」表格列）。 */
export type SecurityViolation = SecurityViolationTransport;
/** SecurityViolationList 是违规列表查询的稳定响应。 */
export type SecurityViolationList = SecurityViolationListTransport;
/** SecurityViolationDetail 表示某条违规关联的商品名称与商品 ID。 */
export type SecurityViolationDetail = SecurityViolationDetailTransport;
/** AccountOption 是账号选择器使用的账号摘要。 */
export interface AccountOption {
  /** id 是账号标识。 */
  id: string;
  /** nickname 是账号展示名。 */
  nickname: string;
}

/** ViolationStatusTab 是违规状态筛选项。 */
export interface ViolationStatusTab {
  /** value 是传给后端的处罚状态筛选值。 */
  value: string;
  /** label 是展示给用户的中文标签。 */
  label: string;
}

/** SecurityViolationQuery 是违规列表查询参数。 */
export interface SecurityViolationQuery {
  /** cookie_id 是要查询的账号标识。 */
  cookie_id: string;
  /** page 是页码（从 1 开始）。 */
  page?: number;
  /** page_size 是单页大小。 */
  page_size?: number;
  /** status 是处罚状态筛选（空=全部，'0'=处罚中，'10'=待处罚）。 */
  status?: string;
}

/** SecurityViolationDetailQuery 是单条违规详情查询参数。 */
export interface SecurityViolationDetailQuery {
  /** cookie_id 是要查询的账号标识。 */
  cookie_id: string;
  /** punish_id 是平台违规编号（正整数）。 */
  punish_id: number;
}

/** 违规状态筛选项。 */
export const VIOLATION_STATUS_TABS: ReadonlyArray<ViolationStatusTab> = [
  { value: '', label: '全部' },
  { value: '10', label: '待处罚' },
  { value: '0', label: '处罚中' },
];

/** SECURITY_REQUEST_TIMEOUT_MS 是安全中心查询的等待上限；同账号的查询要等后台违规扫描结束，扫描含节流与令牌重试，可能超过默认的 30 秒。 */
const SECURITY_REQUEST_TIMEOUT_MS = 120_000;

/** fetchSecurityViolations 查询指定账号的一页违规记录并附带闲气值。 */
export const fetchSecurityViolations = async (query: SecurityViolationQuery, options?: RequestControlOptions): Promise<SecurityViolationList> => {
  // response 是违规列表的传输响应。
  const response = await runContractRequest(/* signal 是本次违规列表请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/security/violations', {
    params: { query: { cookie_id: query.cookie_id, page: query.page, page_size: query.page_size, status: query.status } },
    signal,
  }), { timeoutMs: SECURITY_REQUEST_TIMEOUT_MS, ...options });
  return response;
};

/** fetchSecurityViolationDetail 按需读取单条违规关联的商品名称与商品 ID；只应在用户点击查看时调用。 */
export const fetchSecurityViolationDetail = async (query: SecurityViolationDetailQuery, options?: RequestControlOptions): Promise<SecurityViolationDetail> => {
  // response 是违规详情的传输响应。
  const response = await runContractRequest(/* signal 是本次违规详情请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/security/violations/detail', {
    params: { query: { cookie_id: query.cookie_id, punish_id: query.punish_id } },
    signal,
  }), { timeoutMs: SECURITY_REQUEST_TIMEOUT_MS, ...options });
  return response.data;
};

/** ACCOUNT_BLOCKED_CODES 是账号查询已暂停、重试无效的服务端错误码。 */
const ACCOUNT_BLOCKED_CODES: ReadonlySet<string> = new Set(['platform_risk_verification', 'platform_session_expired', 'platform_query_paused']);

/** isAccountBlockedError 判断错误是否为平台风控、登录失效或令牌耗尽；这类错误重试无效，需先处理账号。 */
export const isAccountBlockedError = (error: unknown): boolean =>
  error instanceof ApiError && ACCOUNT_BLOCKED_CODES.has(error.code);

/** fetchAccounts 返回账号选择器使用的账号摘要列表。 */
export const fetchAccounts = async (options?: RequestControlOptions): Promise<AccountOption[]> => {
  // response 是账号摘要传输 DTO 集合，转换后只暴露选择器需要的非敏感字段。
  const response = await runContractRequest(/* signal 是本次账号摘要请求的超时与取消控制信号。 */ signal => contractClient.GET('/api/v1/accounts/details', { signal }), options);
  return response.map(/* item 是当前待转换的账号摘要 DTO。 */ item => ({ id: item.id, nickname: item.nickname || item.remark || `账号 ${item.id.substring(0, 6)}` }));
};

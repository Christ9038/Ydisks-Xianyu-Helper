// 安全中心（闲气值 + 违规记录）只读查询。注意：该端点尚未并入 OpenAPI 生成的 contractClient 类型，
// 待执行 `npm run api:generate` 后再切换为 contractClient.GET('/api/v1/security/violations', ...) 保持全仓库一致。
import { getAccountDetails, type AccountDetail } from '../accounts/api';

export type * from './types';

/** SecurityViolation 表示一条违规记录（对齐卖家工作台「安全中心」表格列）。 */
export interface SecurityViolation {
  /** 违规编号。 */
  punish_id: string;
  /** 违规名称。 */
  title: string;
  /** 违规原因。 */
  reason: string;
  /** 违规影响。 */
  impact: string;
  /** 闲气值扣分。 */
  point: number;
  /** 违规时间（Unix 毫秒）。 */
  punish_time: number;
  /** 处罚结束时间（Unix 毫秒，处罚中记录才有意义）。 */
  punish_end_time: number;
  /** 处罚状态：0=处罚中，1=处罚完结，10=待处罚。 */
  status: number;
  /** 处罚状态中文。 */
  status_text: string;
  /** 平台规则码。 */
  rule_code: string;
}

/** SecurityViolationList 是违规列表查询的稳定响应。 */
export interface SecurityViolationList {
  success: boolean;
  /** 当前账号闲气值。 */
  score: number;
  data: SecurityViolation[];
  total: number;
  page: number;
  page_size: number;
  has_next: boolean;
}

/** SecurityQuery 描述一次违规列表查询的参数。 */
export interface SecurityQuery {
  cookie_id: string;
  page?: number;
  page_size?: number;
  /** 空=全部，'0'=处罚中，'10'=待处罚。 */
  status?: string;
}

/** 违规状态筛选项。 */
export const VIOLATION_STATUS_TABS: ReadonlyArray<{ value: string; label: string }> = [
  { value: '', label: '全部' },
  { value: '10', label: '待处罚' },
  { value: '0', label: '处罚中' },
];

/** fetchSecurityViolations 查询指定账号的一页违规记录并附带闲气值。 */
export const fetchSecurityViolations = async (query: SecurityQuery, signal?: AbortSignal): Promise<SecurityViolationList> => {
  // search 只携带后端支持的查询参数，空状态筛选不发送。
  const search = new URLSearchParams();
  search.set('cookie_id', query.cookie_id);
  if (query.page !== undefined) search.set('page', String(query.page));
  if (query.page_size !== undefined) search.set('page_size', String(query.page_size));
  if (query.status) search.set('status', query.status);
  const response = await fetch(`/api/v1/security/violations?${search.toString()}`, { credentials: 'include', signal });
  if (!response.ok) {
    throw new Error(`安全中心查询失败（HTTP ${response.status}）`);
  }
  return (await response.json()) as SecurityViolationList;
};

export { getAccountDetails };
export type { AccountDetail };

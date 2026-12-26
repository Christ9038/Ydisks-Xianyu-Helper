// 安全中心页面使用的 UI 视图模型与展示辅助。
import type { SecurityViolation, SecurityViolationDetail } from './api';

/** SECURITY_PAUSED_HINT 是账号安全中心查询已暂停时的处理提示。 */
export const SECURITY_PAUSED_HINT = '该账号的安全中心查询已暂停：处理完成后请更新 Cookie 或重新登录，且至少 30 分钟后才会恢复。';

/** ViolationRow 是表格渲染用的违规记录视图模型。 */
export interface ViolationRow extends SecurityViolation {
  /** 违规时间格式化后的本地展示文本。 */
  timeText: string;
}

/** ViolationItemDetailState 是单条违规关联商品详情的按需加载状态。 */
export interface ViolationItemDetailState {
  /** loading 表示详情请求仍在进行。 */
  loading: boolean;
  /** detail 是读取成功后的违规关联商品信息。 */
  detail?: SecurityViolationDetail;
  /** error 是详情读取失败时的用户提示。 */
  error?: string;
  /** blocked 表示失败原因是账号查询已暂停，重试无效。 */
  blocked?: boolean;
}

/** formatPunishTime 把 Unix 毫秒时间戳格式化为本地时间文本。 */
export const formatPunishTime = (ms: number): string => {
  if (!ms) return '—';
  return new Date(ms).toLocaleString('zh-CN', { hour12: false });
};

/** toViolationRow 把后端违规记录转换为表格行。 */
export const toViolationRow = (violation: SecurityViolation): ViolationRow => ({
  ...violation,
  timeText: formatPunishTime(violation.punish_time),
});

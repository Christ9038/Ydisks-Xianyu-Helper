// 安全中心页面使用的 UI 视图模型与展示辅助。
import type { SecurityViolation } from './api';

/** ViolationRow 是表格渲染用的违规记录视图模型。 */
export interface ViolationRow extends SecurityViolation {
  /** 违规时间格式化后的本地展示文本。 */
  timeText: string;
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

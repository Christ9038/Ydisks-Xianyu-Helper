import type { AccountDetail,AccountTaskRunsResponse,AccountTaskSettings,AccountTaskSummary } from './api';
import type { AccountTaskType } from './accountAutomationTypes';

/** 根据账号详情创建任务设置初始草稿。 */
export const buildAccountTaskDefaults = (account: AccountDetail): AccountTaskSettings => ({
  account_id: account.id,
  auto_rate_enabled: account.auto_rate_enabled === true,
  rate_content: account.rate_content || '不错的买家，交易愉快',
  auto_polish_enabled: account.auto_polish_enabled === true,
  polish_time: account.polish_time || '03:00',
  auto_flower_enabled: account.auto_flower_enabled === true,
  last_rate_scan_at: account.last_rate_scan_at,
  last_polish_date: account.last_polish_date,
  last_polish_at: account.last_polish_at,
});

/** 判断账号任务响应是否仍属于当前编辑账号和请求代次。 */
export const isCurrentAccountTaskRequest = (currentSequence: number, requestSequence: number, signal: AbortSignal): boolean => (
  currentSequence === requestSequence && !signal.aborted
);

/** 统一提取账号任务请求错误文本。 */
export const accountTaskErrorMessage = (error: unknown, fallback: string): string => error instanceof Error ? error.message : fallback;

/** alertAccountFailure 记录并提示账号操作失败；label 是失败动作，error 是请求错误。 */
export const alertAccountFailure = (label: string, error: unknown): void => {
  console.error(label, error);
  alert(`${label}：${accountTaskErrorMessage(error, '请重试')}`);
};

/** 判断错误是否来自请求主动取消。 */
export const isAccountTaskAbortError = (error: unknown): boolean => error instanceof Error && error.message === '请求已取消';

/** 判断账号任务动作是否允许重复提交。 */
export const canStartAccountTask = (saving: boolean, running: '' | AccountTaskType): boolean => !saving && running === '';

/** 可手动执行的全部账号任务类型。 */
export const accountTaskTypes: AccountTaskType[] = ['auto_rate', 'auto_polish', 'auto_flower'];

/** 账号任务类型的展示名称。 */
export const accountTaskLabels: Record<AccountTaskType, string> = { auto_rate: '评价', auto_polish: '擦亮', auto_flower: '求小红花' };

/** 一类任务的后台状态：正在执行、已结束，或没有可用记录。 */
export type AccountTaskState =
  | { /** 任务正在执行。 */ kind: 'running'; /** 是否为手动触发的任务。 */ manual: boolean; }
  | { /** 任务已结束。 */ kind: 'finished'; /** 最终统计。 */ summary: AccountTaskSummary; /** 失败原因，成功时为空。 */ error: string }
  | { /** 没有记录，例如服务已重启。 */ kind: 'unknown' };

/**
 * 从运行记录响应中解析 taskType 的后台状态。
 * 擦亮可能由定时任务或重启续跑执行，状态取自持久化的当日运行；评价和求花只有手动任务状态。
 * 任务结束后，manual 为 true（跟踪的是手动任务）时以手动任务结果为准，避免把“今天已执行过”或执行前的失败误报为旧批次的结果。
 */
export const accountTaskState = (response: AccountTaskRunsResponse, taskType: AccountTaskType, manual: boolean): AccountTaskState => {
  // manualTask 是该类任务最近一次手动执行的状态。
  const manualTask = response.manual_tasks.find(/* task 是当前检查的手动任务。 */ task => task.summary.task_type === taskType);
  // run 是最近一次擦亮批次；其他任务按订单记录，不代表整批状态。
  const run = taskType === 'auto_polish' ? response.runs.find(/* item 是当前检查的运行记录。 */ item => item.task_type === taskType) : undefined;
  if (manualTask?.summary.in_progress || run?.status === 'running') {
    return { kind: 'running', manual: manualTask?.summary.in_progress === true };
  }
  if (manual && manualTask) return { kind: 'finished', summary: manualTask.summary, error: manualTask.error };
  if (run) {
    return {
      kind: 'finished',
      summary: { task_type: 'auto_polish', found: run.success_count + run.failed_count, success: run.success_count, failed: run.failed_count, skipped: 0, message: run.status === 'success' ? run.error_message || '擦亮已完成' : undefined },
      error: run.status === 'success' ? '' : `擦亮未完成：${run.error_message || '请查看运行日志'}`,
    };
  }
  return manualTask ? { kind: 'finished', summary: manualTask.summary, error: manualTask.error } : { kind: 'unknown' };
};

/**
 * 生成任务结束后的说明，没有可展示的内容时返回空文本。
 * 擦亮一次对账号全部商品生效，只展示结果说明，失败原因由错误提示展示；评价和求花按订单展示统计。
 */
export const accountTaskSummaryText = (summary: AccountTaskSummary | null): string => {
  if (!summary) return '';
  if (summary.task_type === 'auto_polish') return summary.message ? `${summary.message}。` : '';
  return `本次发现 ${summary.found} 项，成功 ${summary.success}，失败 ${summary.failed}，跳过 ${summary.skipped}。${summary.message || ''}`;
};

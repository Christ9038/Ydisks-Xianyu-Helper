import type { AccountDetail,AccountTaskSettings,AccountTaskSummary } from './api';

/** 账号任务类型。 */
export type AccountTaskType = 'auto_rate' | 'auto_polish' | 'auto_flower';

/** 正在后台执行的任务类型，未执行的类型不出现。 */
export type BackgroundTasks = Partial<Record<AccountTaskType, true>>;

/** AccountAutomation Hook 的输入参数。 */
export type AccountAutomationOptions = {
  /** 当前编辑的账号。 */
  account: AccountDetail;
  /** 保存成功后的页面同步回调。 */
  onSaved: (settings: AccountTaskSettings) => void;
};

/** AccountAutomation Hook 的状态和动作。 */
export type AccountAutomationState = {
  /** 账号任务设置草稿。 */
  form: AccountTaskSettings;
  /** 最近一次手动保存已成功且草稿未再改动。 */
  saved: boolean;
  /** 初始设置加载状态。 */
  loading: boolean;
  /** 保存设置状态。 */
  saving: boolean;
  /** 当前运行中的任务类型。 */
  running: '' | AccountTaskType;
  /** 最近一次任务统计。 */
  summary: AccountTaskSummary | null;
  /** 正在后台执行的任务；没有执行中的任务时为空对象。 */
  background: BackgroundTasks;
  /** 当前错误信息。 */
  error: string;
  /** 是否存在可重试动作。 */
  retryAvailable: boolean;
};

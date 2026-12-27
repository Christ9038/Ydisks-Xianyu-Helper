import { useCallback,useEffect,useRef,useState } from 'react';
import type { AccountTaskSettings,AccountTaskSummary } from './api';
import { getAccountTaskSettings,listAccountTaskRuns,runAccountTask,updateAccountTaskSettings } from './accountAutomationApi';
import { accountTaskErrorMessage,accountTaskLabels,accountTaskState,accountTaskTypes,buildAccountTaskDefaults,canStartAccountTask,isAccountTaskAbortError,isCurrentAccountTaskRequest } from './accountAutomationState';
import type { AccountAutomationOptions,AccountAutomationState,AccountTaskType,BackgroundTasks } from './accountAutomationTypes';

// taskPollIntervalMs 是后台任务进度的刷新间隔；只读取本地运行记录。
const taskPollIntervalMs = 1_000;

/** AccountAutomation Hook 的完整返回值。 */
export type UseAccountAutomationResult = AccountAutomationState & {
  /** 更新任务设置草稿。 */
  setForm: React.Dispatch<React.SetStateAction<AccountTaskSettings>>;
  /** 保存任务设置。 */
  save: () => Promise<void>;
  /** 立即运行指定任务。 */
  run: (taskType: AccountTaskType) => Promise<void>;
  /** 重试最近一次失败动作。 */
  retry: () => Promise<void>;
};

/** 管理账号自动评价和自动擦亮的设置、执行、取消与重试。 */
export const useAccountAutomation = ({ account, onSaved }: AccountAutomationOptions): UseAccountAutomationResult => {
  // form 保存当前账号任务设置草稿。
  const [form, setFormState] = useState<AccountTaskSettings>(/* 当前回调处理用户交互或异步状态变化。 */ () => buildAccountTaskDefaults(account));
  // loading 表示账号任务设置是否正在读取。
  const [loading, setLoading] = useState(true);
  // saving 表示任务设置是否正在保存。
  const [saving, setSaving] = useState(false);
  // running 保存当前执行中的任务类型。
  const [running, setRunning] = useState<'' | AccountTaskType>('');
  // error 保存最近一次任务操作错误。
  const [error, setError] = useState('');
  // summary 保存最近一次任务执行统计。
  const [summary, setSummary] = useState<AccountTaskSummary | null>(null);
  // retryAction 保存最近一次失败动作。
  const [retryAction, setRetryAction] = useState<(() => Promise<void>) | null>(null);
  // saved 表示最近一次手动保存已成功且之后草稿未再改动。
  const [saved, setSaved] = useState(false);
  // background 保存正在后台执行的任务及其进度。
  const [background, setBackground] = useState<BackgroundTasks>({});
  // taskWatch 在每次任务转入后台时生成新对象，用于重新开始跟踪。
  const [taskWatch, setTaskWatch] = useState<object | null>(null);
  // following 保存需要展示最终结果的任务：由本次点击触发，或曾观察到正在执行；切换账号时清空。
  const following = useRef<{ /** accountId 是跟踪所属账号。 */ accountId: string; /** types 是正在跟踪的任务类型及其是否为手动触发。 */ types: Map<AccountTaskType, boolean> }>({ accountId: account.id, types: new Map() });
  // onSavedRef 保存最新的页面同步回调，避免父组件重渲染时重启进度跟踪。
  const onSavedRef = useRef(onSaved);
  useEffect(/* 当前回调在渲染提交后同步最新回调。 */ () => { onSavedRef.current = onSaved; }, [onSaved]);
  // requestSequence 隔离账号切换后的旧响应。
  const requestSequence = useRef(0);
  // requestController 保存当前账号任务请求控制器。
  const requestController = useRef<AbortController | null>(null);

  useEffect(/* 当前回调同步 React 副作用和资源生命周期。 */ () => {
    // sequence 请求序号。
    const sequence = ++requestSequence.current;
    requestController.current?.abort();
    // controller 请求取消控制器。
    const controller = new AbortController();
    requestController.current = controller;
    setFormState(buildAccountTaskDefaults(account));
    setSaved(false);
    setSummary(null);
    setError('');
    setSaving(false);
    setRunning('');
    setRetryAction(null);
    setLoading(true);
    getAccountTaskSettings(account.id, { signal: controller.signal }).then(/* 当前回调处理异步操作结果。 */ settings => {
      if (!isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) return;
      setFormState(settings);
    }).catch(/* 当前回调处理异步操作结果。 */ loadError => {
      if (isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal) && !isAccountTaskAbortError(loadError)) setError(accountTaskErrorMessage(loadError, '加载任务设置失败'));
    }).finally(/* 当前回调处理异步操作结果。 */ () => {
      if (isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) setLoading(false);
    });
    return /* 当前回调处理用户交互或异步状态变化。 */ () => controller.abort();
  }, [account.id]);

  useEffect(/* 当前回调同步 React 副作用和资源生命周期。 */ () => /* 当前回调同步 React 副作用和资源生命周期。 */ () => requestController.current?.abort(), []);

  // 跟踪后台任务：打开弹窗时检查一次，有任务执行则定时刷新到全部结束；切换账号或卸载时取消请求和定时器。
  useEffect(/* 当前回调读取本地任务状态并安排下一次刷新。 */ () => {
    // controller 取消进度请求。
    const controller = new AbortController();
    // timer 是下一次刷新的定时器。
    let timer: ReturnType<typeof setTimeout> | undefined;
    if (following.current.accountId !== account.id) following.current = { accountId: account.id, types: new Map() };
    // types 是当前账号正在跟踪的任务类型。
    const types = following.current.types;
    setBackground(Object.fromEntries([...types.keys()].map(/* type 是刚转入后台的任务类型。 */ type => [type, { total: 0, success: 0, failed: 0 }])));
    /** 读取一次状态；读取失败时，正在跟踪的任务会在下个周期重试。 */
    const poll = async (): Promise<void> => {
      try {
        // response 是本地运行记录与手动任务状态。
        const response = await listAccountTaskRuns(account.id, { signal: controller.signal });
        if (controller.signal.aborted) return;
        // next 收集仍在执行的任务进度。
        const next: BackgroundTasks = {};
        // finished 表示本次读取发现有跟踪中的任务结束。
        let finished = false;
        for (const taskType /* taskType 是当前检查的任务类型。 */ of accountTaskTypes) {
          // state 是该任务的后台状态。
          const state = accountTaskState(response, taskType, types.get(taskType) === true);
          if (state.kind === 'running') {
            types.set(taskType, state.manual);
            next[taskType] = state.progress;
            continue;
          }
          if (!types.delete(taskType)) continue;
          finished = true;
          if (state.kind === 'unknown') {
            setError(`${accountTaskLabels[taskType]}任务状态已丢失，服务可能已重启，请重新执行`);
            continue;
          }
          setSummary(state.summary);
          if (state.error) setError(state.error);
        }
        setBackground(next);
        if (finished) {
          // stored 是包含最新执行时间的任务设置。
          const stored = await getAccountTaskSettings(account.id, { signal: controller.signal });
          if (controller.signal.aborted) return;
          // 只合并执行时间，保留用户尚未保存的草稿。
          setFormState(/* current 是当前草稿。 */ current => ({ ...current, last_rate_scan_at: stored.last_rate_scan_at, last_polish_date: stored.last_polish_date, last_polish_at: stored.last_polish_at }));
          onSavedRef.current(stored);
        }
      } catch {
        // 进度读取失败不影响后台任务，下个周期重试。
      }
      if (types.size > 0 && !controller.signal.aborted) timer = setTimeout(/* 当前回调启动下一次刷新。 */ () => void poll(), taskPollIntervalMs);
    };
    void poll();
    return /* 当前回调取消进度跟踪。 */ () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [account.id, taskWatch]);

  /** 更新草稿；旧的成功提示、错误和绑定旧草稿的重试动作随之失效。 */
  const setForm = useCallback(/* 当前回调写入草稿并清除过期提示。 */ (next: React.SetStateAction<AccountTaskSettings>): void => {
    setFormState(next);
    setSaved(false);
    setError('');
    setRetryAction(null);
  }, []);

  /** 保存任务设置并在成功后同步账号列表。 */
  const save = useCallback(/* 当前回调封装可复用的交互处理逻辑。 */ async (): Promise<void> => {
    // 读取完成前草稿只是列表兜底值，且保存会取消读取请求，因此不允许提交。
    if (loading || !canStartAccountTask(saving, running)) return;
    // sequence 请求序号。
    const sequence = ++requestSequence.current;
    requestController.current?.abort();
    // controller 请求取消控制器。
    const controller = new AbortController();
    requestController.current = controller;
    setSaving(true);
    setSaved(false);
    setError('');
    setRetryAction(null);
    try {
      // stored 已保存数据。
      const stored = await updateAccountTaskSettings(account.id, form, { signal: controller.signal });
      if (!isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) return;
      setFormState(stored);
      setSaved(true);
      onSaved(stored);
    } catch (/* saveError 表示保存错误。 */ saveError) {
      if (isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal) && !isAccountTaskAbortError(saveError)) {
        setError(accountTaskErrorMessage(saveError, '保存失败'));
        setRetryAction(/* 当前回调处理用户交互或异步状态变化。 */ () => save);
      }
    } finally {
      if (isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) setSaving(false);
    }
  }, [account.id, form, loading, onSaved, running, saving]);

  /** 保存设置后立即执行指定账号任务并刷新结果。 */
  const run = useCallback(/* 当前回调封装可复用的交互处理逻辑。 */ async (taskType: AccountTaskType): Promise<void> => {
    if (loading || !canStartAccountTask(saving, running) || !account.enabled) return;
    // sequence 请求序号。
    const sequence = ++requestSequence.current;
    requestController.current?.abort();
    // controller 请求取消控制器。
    const controller = new AbortController();
    requestController.current = controller;
    setRunning(taskType);
    setSaved(false);
    setError('');
    setSummary(null);
    setRetryAction(null);
    try {
      await updateAccountTaskSettings(account.id, form, { signal: controller.signal });
      // result 处理结果。
      const result = await runAccountTask(account.id, taskType, { signal: controller.signal });
      if (!isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) return;
      if (result.summary.in_progress) {
        // 任务已在后台执行，由进度跟踪负责结束后的结果与设置刷新。
        following.current.types.set(taskType, true);
        setTaskWatch({});
        return;
      }
      setSummary(result.summary);
      // stored 已保存数据。
      const stored = await getAccountTaskSettings(account.id, { signal: controller.signal });
      if (!isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) return;
      setFormState(stored);
      onSaved(stored);
    } catch (/* runError 表示执行错误。 */ runError) {
      if (isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal) && !isAccountTaskAbortError(runError)) {
        setError(accountTaskErrorMessage(runError, '任务执行失败'));
        setRetryAction(/* 当前回调处理用户交互或异步状态变化。 */ () => /* 当前回调处理用户交互或异步状态变化。 */ () => run(taskType));
      }
    } finally {
      if (isCurrentAccountTaskRequest(requestSequence.current, sequence, controller.signal)) setRunning('');
    }
  }, [account.enabled, account.id, form, loading, onSaved, running, saving]);

  /** 重试最近一次保存或执行动作。 */
  const retry = useCallback(/* 当前回调封装可复用的交互处理逻辑。 */ async (): Promise<void> => {
    if (retryAction) await retryAction();
  }, [retryAction]);

  return { form, loading, saving, saved, running, summary, background, error, retryAvailable: retryAction !== null, setForm, save, run, retry };
};

import { useCallback,useEffect,useRef,useState } from 'react';
import { applySaleCosts,previewSaleCosts } from './api';
import type { SaleCostBackfillInput,SaleCostPreview } from './models';

// errorText 把失败原因转换为可展示的中文提示。
const errorText = (error: unknown, fallback: string): string => (error instanceof Error && error.message ? error.message : fallback);

// localDateTimeSeconds 把 datetime-local 文本按浏览器时区转换为 Unix 秒；空或非法文本返回 0。
export const localDateTimeSeconds = (value: string): number => {
  // time 是解析出的毫秒时间。
  const time = value ? new Date(value).getTime() : NaN;
  return Number.isNaN(time) ? 0 : Math.floor(time / 1000);
};

// localDaySeconds 返回 yyyy-mm-dd 所在本地日零点之后 offsetDays 天的 Unix 秒；空或非法文本返回 0 表示不限。
export const localDaySeconds = (value: string, offsetDays = 0): number => {
  // date 是本地日零点；按日历加天数以兼容夏令时。
  const date = new Date(`${value}T00:00:00`);
  if (!value || Number.isNaN(date.getTime())) return 0;
  date.setDate(date.getDate() + offsetDays);
  return Math.floor(date.getTime() / 1000);
};

// SaleSubmission 暴露一次写入操作的状态。
export interface SaleSubmission {
  // submitting 表示写入进行中，期间忽略重复提交。
  submitting: boolean;
  // error 是最近一次失败的提示。
  error: string | null;
  // failure 是最近一次失败的原始原因，供 api 适配层的判断函数识别需要再次确认的冲突。
  failure: unknown;
  // submit 执行写入并返回是否成功。
  submit: (task: () => Promise<unknown>) => Promise<boolean>;
  // clearError 清除旧错误，供表单内容变化时调用。
  clearError: () => void;
}

// useSaleSubmission 管理台账写入；onBusy 在写入开始与结束时通知弹窗锁定和解锁，避免发起写入的组件提前卸载而丢失失败提示。
// 写入本身不可取消，避免服务端已提交而页面误以为没有执行。
export const useSaleSubmission = (fallback: string, onBusy: (busy: boolean) => void): SaleSubmission => {
  // submitting 保存写入进行中状态。
  const [submitting, setSubmitting] = useState(false);
  // failure 保存最近一次失败的原始原因；null 表示没有失败。
  const [failure, setFailure] = useState<unknown>(null);
  // running 同步拦截同一渲染周期内的重复提交。
  const running = useRef(false);
  // submit 执行一次写入，结果以布尔值返回，错误转为状态。
  const submit = useCallback(/* task 是实际写入请求。 */ async (task: () => Promise<unknown>) => {
    if (running.current) return false;
    running.current = true;
    setSubmitting(true);
    onBusy(true);
    setFailure(null);
    try {
      await task();
      return true;
    } catch (error /* error 是写入失败原因。 */) {
      setFailure(error ?? new Error(fallback));
      return false;
    } finally {
      running.current = false;
      setSubmitting(false);
      onBusy(false);
    }
  }, [fallback, onBusy]);
  // clearError 清除失败状态。
  const clearError = useCallback(/* 丢弃上次失败的原因。 */ () => setFailure(null), []);
  return { submitting, error: failure === null ? null : errorText(failure, fallback), failure, submit, clearError };
};

// CostBackfillResult 暴露批量修正的预览、提交状态和操作。
export interface CostBackfillResult {
  // preview 是与当前条件对应的预览；条件变化后为空，必须重新预览才能提交。
  preview: SaleCostPreview | null;
  // previewing 表示预览请求进行中。
  previewing: boolean;
  // applying 表示提交进行中。
  applying: boolean;
  // error 是预览或提交失败的提示。
  error: string | null;
  // runPreview 按 input 请求预览，取消上一次未完成的预览。
  runPreview: (input: SaleCostBackfillInput) => Promise<void>;
  // apply 提交最近一次预览，成功时返回修正条数，失败返回 null。
  apply: () => Promise<number | null>;
  // reset 在条件变化时丢弃预览并取消进行中的预览请求。
  reset: () => void;
}

// useCostBackfill 管理先预览后提交的批量成本修正；过期的预览响应不会覆盖新条件；onBusy 只在提交写入期间通知，预览可随时放弃。
export const useCostBackfill = (cardId: number, onBusy: (busy: boolean) => void): CostBackfillResult => {
  // confirmed 保存预览及产生它的条件，提交时使用同一份条件。
  const [confirmed, setConfirmed] = useState<{ /* input 是预览条件。 */ input: SaleCostBackfillInput; /* preview 是预览结果。 */ preview: SaleCostPreview } | null>(null);
  // previewing 保存预览请求状态。
  const [previewing, setPreviewing] = useState(false);
  // previewError 保存预览失败提示。
  const [previewError, setPreviewError] = useState<string | null>(null);
  // submission 管理提交请求。
  const submission = useSaleSubmission('批量修正成本失败', onBusy);
  // active 是进行中的预览控制器，新预览、重置或卸载时取消。
  const active = useRef<AbortController | null>(null);

  useEffect(
    // 卸载时取消预览；已提交的写入不取消。
    () => /* 清理函数：中止未完成的预览。 */ () => active.current?.abort(),
    [],
  );

  // reset 取消预览并清空结果与错误。
  const reset = () => {
    active.current?.abort();
    setConfirmed(null);
    setPreviewing(false);
    setPreviewError(null);
    submission.clearError();
  };
  // runPreview 发起新预览。
  const runPreview = async (input: SaleCostBackfillInput) => {
    reset();
    // controller 绑定本次预览。
    const controller = new AbortController();
    active.current = controller;
    setPreviewing(true);
    try {
      // preview 是服务端按当前台账计算的结果。
      const preview = await previewSaleCosts(cardId, input, { signal: controller.signal });
      if (!controller.signal.aborted) setConfirmed({ input, preview });
    } catch (error /* error 是预览失败原因；被取消的请求不展示。 */) {
      if (!controller.signal.aborted) setPreviewError(errorText(error, '预览失败'));
    } finally {
      if (!controller.signal.aborted) setPreviewing(false);
    }
  };
  // apply 提交已确认的预览；失败后丢弃预览，因为记录可能已变化。
  const apply = async (): Promise<number | null> => {
    if (!confirmed) return null;
    // updated 是服务端修正的记录数。
    let updated = 0;
    // saved 表示提交是否成功。
    const saved = await submission.submit(/* 提交预览对应的条件与汇总。 */ async () => { updated = await applySaleCosts(cardId, confirmed.input, confirmed.preview); });
    if (saved) return updated;
    setConfirmed(null);
    return null;
  };
  return { preview: confirmed?.preview ?? null, previewing, applying: submission.submitting, error: previewError ?? submission.error, runPreview, apply, reset };
};

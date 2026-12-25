/** SequentialFailure 是逐项执行中单个失败项。 */
export interface SequentialFailure {
  /** id 是执行失败的资源主键。 */
  id: number;
  /** message 是用户可见的失败原因。 */
  message: string;
}

/** SequentialResult 是一次逐项执行的汇总结果。 */
export interface SequentialResult {
  /** succeeded 是执行成功的主键。 */
  succeeded: number[];
  /** failures 是失败项及原因，单项失败不会中断其余项。 */
  failures: SequentialFailure[];
}

/**
 * runSequentially 对一批本地资源逐个执行 runOne 并汇总结果：单项失败经 messageOf 转为提示后记录、不中断；
 * signal 取消后立即停止，未处理的项既不算成功也不算失败。串行执行是为了避免对本地接口并发扇出。
 */
export const runSequentially = async (ids: number[], runOne: (id: number, signal?: AbortSignal) => Promise<unknown>, messageOf: (error: unknown) => string, signal?: AbortSignal): Promise<SequentialResult> => {
  // result 累积成功与失败项。
  const result: SequentialResult = { succeeded: [], failures: [] };
  for (const /* id 是当前要处理的资源主键。 */ id of ids) {
    if (signal?.aborted) break;
    try {
      await runOne(id, signal);
      result.succeeded.push(id);
    } catch (failure /* failure 是该项执行失败原因。 */) {
      if (signal?.aborted) break;
      result.failures.push({ id, message: messageOf(failure) });
    }
  }
  return result;
};

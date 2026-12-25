import { describe,expect,test,vi } from 'vitest';
import { runSequentially } from './sequential';

// messageOf 把任意失败原因转换为固定格式的提示。
const messageOf = (error: unknown): string => `失败:${(error as Error).message}`;

describe('runSequentially', /* 逐项执行、失败汇总与取消。 */ () => {
  test('单项失败不中断其余项并保留原因', /* 部分失败分支。 */ async () => {
    // runOne 让第二项失败。
    const runOne = vi.fn(/* id 是当前主键。 */ async (id: number) => { if (id === 2) throw new Error('被引用'); });
    expect(await runSequentially([1, 2, 3], runOne, messageOf)).toEqual({ succeeded: [1, 3], failures: [{ id: 2, message: '失败:被引用' }] });
  });

  test('取消后停止剩余项，进行中失败的项不计入结果', /* 取消分支。 */ async () => {
    // controller 在处理第二项时中止。
    const controller = new AbortController();
    // runOne 在第二项中止并抛错。
    const runOne = vi.fn(/* id 是当前主键。 */ async (id: number) => { if (id === 2) { controller.abort(); throw new Error('取消'); } });
    expect(await runSequentially([1, 2, 3], runOne, messageOf, controller.signal)).toEqual({ succeeded: [1], failures: [] });
    expect(runOne).toHaveBeenCalledTimes(2);
    expect(await runSequentially([4], runOne, messageOf, controller.signal)).toEqual({ succeeded: [], failures: [] });
  });
});

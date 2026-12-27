// @vitest-environment jsdom
import { act,renderHook,waitFor } from '@testing-library/react';
import { beforeEach,describe,expect,test,vi } from 'vitest';
import type { AccountDetail,AccountTaskRunResponse,AccountTaskSettingsResponse } from './api';
import { getAccountTaskSettings,listAccountTaskRuns,runAccountTask,updateAccountTaskSettings } from './accountAutomationApi';
import { useAccountAutomation } from './accountAutomationHooks';

vi.mock('./accountAutomationApi', /* apiMockFactory 提供账号任务 Hook 的确定性 API 替身。 */ () => ({
  getAccountTaskSettings: vi.fn(),
  listAccountTaskRuns: vi.fn(),
  runAccountTask: vi.fn(),
  updateAccountTaskSettings: vi.fn(),
}));

// getSettingsMock 是读取账号任务设置的可控请求替身。
const getSettingsMock = vi.mocked(getAccountTaskSettings);
// listRunsMock 是读取运行记录的可控请求替身。
const listRunsMock = vi.mocked(listAccountTaskRuns);
// polishRunFixture 构造指定状态与进度的擦亮运行记录。
const polishRunFixture = (status: string, success: number, errorMessage = ''): AccountTaskRunResponse => ({ id: 1, run_key: 'polish', account_id: 'account-1', task_type: 'auto_polish', target_id: '', run_date: '2026-12-27', status, total_count: 3, success_count: success, failed_count: 0, error_message: errorMessage, next_retry_at: 0, started_at: 1, finished_at: 0 });
// runTaskMock 是立即执行账号任务的可控请求替身。
const runTaskMock = vi.mocked(runAccountTask);
// updateSettingsMock 是保存账号任务设置的可控请求替身。
const updateSettingsMock = vi.mocked(updateAccountTaskSettings);

// accountFixture 是 Hook 测试使用的启用账号对象。
const accountFixture: AccountDetail = { id: 'account-1', enabled: true, auto_confirm: false, auto_consign: false, auto_bargain: false, auto_rate_enabled: true, rate_content: '交易愉快', auto_polish_enabled: false, polish_time: '03:00' };

// settingsFixture 是账号任务接口返回的完整设置对象。
const settingsFixture: AccountTaskSettingsResponse = { account_id: 'account-1', auto_rate_enabled: true, rate_content: '已保存文案', auto_polish_enabled: true, polish_time: '04:00', auto_flower_enabled: true, last_rate_scan_at: 0, last_polish_date: '', last_polish_at: 0 };

// onSavedFixture 是保存或执行成功后的页面同步回调替身。
const onSavedFixture = vi.fn();

// renderAutomationHook 是渲染账号任务 Hook 的具名回调。
const renderAutomationHook = () => useAccountAutomation({ account: accountFixture, onSaved: onSavedFixture });

describe('useAccountAutomation', /* 当前回调处理账号任务 Hook 的请求与动作状态。 */ () => {
  beforeEach(/* 当前回调重置所有 API 替身和页面回调。 */ () => {
    vi.clearAllMocks();
    getSettingsMock.mockResolvedValue(settingsFixture);
    listRunsMock.mockReset().mockResolvedValue({ runs: [], manual_tasks: [] });
    updateSettingsMock.mockResolvedValue(settingsFixture);
    runTaskMock.mockResolvedValue({ success: true, summary: { task_type: 'auto_rate', found: 1, success: 1, failed: 0, skipped: 0 } });
  });

  test('加载设置后可以保存和立即执行任务', /* 当前回调验证成功加载、保存和执行路径。 */ async () => {
    // hook 是账号任务 Hook 的渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(
      // loadingAssertion 等待首次设置请求完成。
      () => expect(hook.result.current.loading).toBe(false),
    );
    expect(hook.result.current.form).toEqual(settingsFixture);

    await act(
      // saveAction 执行设置保存动作。
      async () => hook.result.current.save(),
    );
    expect(updateSettingsMock).toHaveBeenCalledWith('account-1', settingsFixture, expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(onSavedFixture).toHaveBeenCalledWith(settingsFixture);

    await act(
      // runAction 执行自动擦亮任务。
      async () => hook.result.current.run('auto_polish'),
    );
    expect(runTaskMock).toHaveBeenCalledWith('account-1', 'auto_polish', expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(hook.result.current.summary).toMatchObject({ success: 1 });
    expect(hook.result.current.error).toBe('');
  });

  test('保存失败后可通过 retry 重试并清除错误', /* 当前回调验证失败状态和安全重试路径。 */ async () => {
    // hook 是保存失败场景下的账号任务 Hook 渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(
      // loadingAssertion 等待失败场景的首次设置请求完成。
      () => expect(hook.result.current.loading).toBe(false),
    );
    updateSettingsMock.mockRejectedValueOnce(new Error('保存失败'));
    await act(
      // saveAction 执行预期失败的设置保存动作。
      async () => hook.result.current.save(),
    );
    expect(hook.result.current.error).toBe('保存失败');
    expect(hook.result.current.retryAvailable).toBe(true);
    await act(
      // retryAction 触发最近一次保存动作的重试。
      async () => hook.result.current.retry(),
    );
    expect(updateSettingsMock).toHaveBeenCalledTimes(2);
    expect(hook.result.current.error).toBe('');
    hook.unmount();
  });

  test('读取完成前不提交保存或执行', /* 当前回调验证加载门禁。 */ async () => {
    getSettingsMock.mockReturnValue(new Promise(/* 保持读取请求未完成。 */ () => {}));
    // hook 是读取中的账号任务 Hook。
    const hook = renderHook(renderAutomationHook);
    await act(/* 读取中尝试保存和执行。 */ async () => { await hook.result.current.save(); await hook.result.current.run('auto_polish'); });
    expect(updateSettingsMock).not.toHaveBeenCalled();
    expect(runTaskMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('保存成功给出提示，修改草稿后提示与旧重试失效', /* 当前回调验证提示生命周期。 */ async () => {
    // hook 是账号任务 Hook 的渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(/* 等待设置读取。 */ () => expect(hook.result.current.loading).toBe(false));
    await act(/* 保存成功。 */ async () => hook.result.current.save());
    expect(hook.result.current.saved).toBe(true);
    act(/* 修改草稿。 */ () => hook.result.current.setForm(/* 改文案。 */ current => ({ ...current, rate_content: '新文案' })));
    expect(hook.result.current.saved).toBe(false);
    updateSettingsMock.mockRejectedValueOnce(new Error('保存失败'));
    await act(/* 保存失败。 */ async () => hook.result.current.save());
    expect(hook.result.current.saved).toBe(false);
    act(/* 再次修改草稿。 */ () => hook.result.current.setForm(/* 改时间。 */ current => ({ ...current, polish_time: '05:00' })));
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.retryAvailable).toBe(false);
    hook.unmount();
  });

  test('禁用账号不会发起立即执行请求', /* 当前回调验证账号运行门禁。 */ async () => {
    // disabledAccount 是不允许执行账号级计划任务的账号对象。
    const disabledAccount = { ...accountFixture, enabled: false };
    // renderDisabledHook 是禁用账号 Hook 的渲染回调。
    const renderDisabledHook = () => useAccountAutomation({ account: disabledAccount, onSaved: onSavedFixture });
    // hook 是禁用账号 Hook 的渲染结果。
    const hook = renderHook(renderDisabledHook);
    await waitFor(
      // loadingAssertion 等待禁用账号的设置读取完成。
      () => expect(hook.result.current.loading).toBe(false),
    );
    await act(
      // runAction 验证禁用账号不会提交自动评价任务。
      async () => hook.result.current.run('auto_rate'),
    );
    expect(runTaskMock).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('加载设置失败时展示业务错误', /* 当前回调验证首次读取失败分支。 */ async () => {
    getSettingsMock.mockRejectedValueOnce(new Error('读取失败'));
    // hook 是读取失败场景下的账号任务 Hook 渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(
      // loadingAssertion 等待读取失败状态完成。
      () => expect(hook.result.current.loading).toBe(false),
    );
    expect(hook.result.current.error).toBe('读取失败');
    hook.unmount();
  });

  test('执行失败后可通过 retry 重试', /* 当前回调验证执行失败与重试动作。 */ async () => {
    // hook 是执行失败场景下的账号任务 Hook 渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(
      // loadingAssertion 等待首次设置请求完成。
      () => expect(hook.result.current.loading).toBe(false),
    );
    runTaskMock.mockRejectedValueOnce(new Error('执行失败'));
    await act(
      // runAction 执行预期失败的账号任务。
      async () => hook.result.current.run('auto_rate'),
    );
    expect(hook.result.current.error).toBe('执行失败');
    expect(hook.result.current.retryAvailable).toBe(true);
    await act(
      // retryAction 触发最近一次执行动作的重试。
      async () => hook.result.current.retry(),
    );
    expect(runTaskMock).toHaveBeenCalledTimes(2);
    expect(hook.result.current.error).toBe('');
    hook.unmount();
  });

  test('保存进行中时忽略重复保存动作', /* 当前回调验证账号任务保存的并发门禁。 */ async () => {
    // resolveUpdate 是延迟保存请求的完成控制器。
    let resolveUpdate: (value: AccountTaskSettingsResponse) => void = () => undefined;
    // pendingUpdate 是保持 saving 状态的保存请求 Promise。
    const pendingUpdate = new Promise<AccountTaskSettingsResponse>(/* updateExecutor 保存延迟 Promise 的完成函数。 */ resolve => { resolveUpdate = resolve; });
    updateSettingsMock.mockReturnValueOnce(pendingUpdate);
    // hook 是保存并发门禁场景的账号任务 Hook 渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(
      // loadingAssertion 等待任务设置初始加载完成。
      () => expect(hook.result.current.loading).toBe(false),
    );
    // firstSave 是保持进行中的首次保存动作。
    const firstSave = hook.result.current.save();
    await waitFor(
      // savingAssertion 等待保存状态打开。
      () => expect(hook.result.current.saving).toBe(true),
    );
    await act(
      // duplicateSaveAction 触发重复保存并验证门禁。
      async () => hook.result.current.save(),
    );
    expect(updateSettingsMock).toHaveBeenCalledTimes(1);
    resolveUpdate(settingsFixture);
    await act(
      // resolveAction 完成首次保存请求并收口状态。
      async () => firstSave,
    );
    hook.unmount();
  });

  test('擦亮转入后台后跟踪进度直到完成，且不覆盖草稿', /* 当前回调验证后台擦亮的进度跟踪。 */ async () => {
    vi.useFakeTimers();
    try {
      runTaskMock.mockResolvedValue({ success: true, summary: { task_type: 'auto_polish', found: 0, success: 0, failed: 0, skipped: 0, in_progress: true } });
      // hook 是账号任务 Hook 的渲染结果。
      const hook = renderHook(renderAutomationHook);
      await act(/* 等待初始读取。 */ async () => { await vi.advanceTimersByTimeAsync(0); });
      listRunsMock.mockResolvedValueOnce({ runs: [polishRunFixture('running', 1)], manual_tasks: [] }).mockRejectedValueOnce(new Error('网络中断')).mockResolvedValue({ runs: [polishRunFixture('success', 3)], manual_tasks: [] });
      await act(/* 触发擦亮。 */ async () => { await hook.result.current.run('auto_polish'); });
      expect(hook.result.current.running).toBe('');
      expect(hook.result.current.summary).toBeNull();
      expect(hook.result.current.background.auto_polish).toEqual({ total: 3, success: 1, failed: 0 });
      act(/* 擦亮期间修改草稿。 */ () => hook.result.current.setForm(/* 改文案。 */ current => ({ ...current, rate_content: '草稿' })));
      getSettingsMock.mockResolvedValue({ ...settingsFixture, last_polish_at: 99 });
      await act(/* 首次刷新失败，保持进度。 */ async () => { await vi.advanceTimersByTimeAsync(1_000); });
      expect(hook.result.current.background.auto_polish).toBeDefined();
      await act(/* 再次刷新得到终态。 */ async () => { await vi.advanceTimersByTimeAsync(1_000); });
      expect(hook.result.current.background).toEqual({});
      expect(hook.result.current.summary).toMatchObject({ found: 3, success: 3, message: '擦亮已完成。' });
      expect(hook.result.current.form).toMatchObject({ rate_content: '草稿', last_polish_at: 99 });
      // calls 是终态时的读取次数，之后不得继续轮询。
      const calls = listRunsMock.mock.calls.length;
      await act(/* 越过多个刷新周期。 */ async () => { await vi.advanceTimersByTimeAsync(10_000); });
      expect(listRunsMock).toHaveBeenCalledTimes(calls);
      hook.unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  test('手动擦亮以本次结果为准，不把旧批次误报为完成', /* 当前回调验证重复点击与执行前失败的提示。 */ async () => {
    // hook 是账号任务 Hook 的渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(/* 等待初始读取。 */ () => expect(hook.result.current.loading).toBe(false));
    runTaskMock.mockResolvedValue({ success: true, summary: { task_type: 'auto_polish', found: 0, success: 0, failed: 0, skipped: 0, in_progress: true } });
    listRunsMock.mockResolvedValue({ runs: [polishRunFixture('success', 3)], manual_tasks: [{ summary: { task_type: 'auto_polish', found: 0, success: 0, failed: 0, skipped: 1, message: '今天已经执行过擦亮' }, error: '' }] });
    await act(/* 当天完成后再次点击。 */ async () => { await hook.result.current.run('auto_polish'); });
    await waitFor(/* 等待结果。 */ () => expect(hook.result.current.summary).toMatchObject({ skipped: 1, message: '今天已经执行过擦亮' }));
    listRunsMock.mockResolvedValue({ runs: [polishRunFixture('success', 3)], manual_tasks: [{ summary: { task_type: 'auto_polish', found: 0, success: 0, failed: 0, skipped: 1 }, error: '账号登录已失效' }] });
    await act(/* 次日执行前登录失效，最近批次仍是前一天的成功记录。 */ async () => { await hook.result.current.run('auto_polish'); });
    await waitFor(/* 等待失败原因。 */ () => expect(hook.result.current.error).toBe('账号登录已失效'));
    hook.unmount();
  });

  test('重新打开弹窗时恢复进度，未完成时说明原因，关闭后停止刷新', /* 当前回调验证恢复跟踪与取消。 */ async () => {
    vi.useFakeTimers();
    try {
      listRunsMock.mockResolvedValueOnce({ runs: [polishRunFixture('running', 2)], manual_tasks: [] }).mockResolvedValue({ runs: [polishRunFixture('failed', 2, '服务停止')], manual_tasks: [] });
      // hook 是重新打开弹窗后的 Hook。
      const hook = renderHook(renderAutomationHook);
      await act(/* 等待首次检查。 */ async () => { await vi.advanceTimersByTimeAsync(0); });
      expect(hook.result.current.background.auto_polish).toMatchObject({ success: 2 });
      await act(/* 刷新到失败终态。 */ async () => { await vi.advanceTimersByTimeAsync(3_000); });
      expect(hook.result.current.error).toContain('服务停止');
      hook.unmount();
      listRunsMock.mockClear().mockResolvedValue({ runs: [polishRunFixture('running', 0)], manual_tasks: [] });
      // closing 是执行期间被关闭的弹窗。
      const closing = renderHook(renderAutomationHook);
      await act(/* 等待首次检查。 */ async () => { await vi.advanceTimersByTimeAsync(0); });
      closing.unmount();
      await vi.advanceTimersByTimeAsync(10_000);
      expect(listRunsMock).toHaveBeenCalledTimes(1);
      expect(listRunsMock.mock.calls[0][1]?.signal?.aborted).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  test('打开弹窗时已结束的擦亮不重复提示', /* 当前回调验证历史结果不被当成本次结果。 */ async () => {
    listRunsMock.mockResolvedValue({ runs: [polishRunFixture('success', 3)], manual_tasks: [] });
    // hook 是账号任务 Hook 的渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(/* 等待读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    expect(hook.result.current.summary).toBeNull();
    expect(hook.result.current.background).toEqual({});
    hook.unmount();
  });

  test('评价与求花转入后台后分别展示结果、失败与状态丢失', /* 当前回调验证非擦亮任务的后台跟踪。 */ async () => {
    vi.useFakeTimers();
    try {
      // manualTask 构造一类任务的后台状态。
      const manualTask = (taskType: 'auto_rate' | 'auto_flower', inProgress: boolean, success = 0, error = '') => ({ summary: { task_type: taskType, found: success, success, failed: 0, skipped: 0, in_progress: inProgress }, error });
      // hook 是账号任务 Hook 的渲染结果。
      const hook = renderHook(renderAutomationHook);
      await act(/* 等待初始读取。 */ async () => { await vi.advanceTimersByTimeAsync(0); });
      runTaskMock.mockResolvedValue({ success: true, summary: { task_type: 'auto_rate', found: 0, success: 0, failed: 0, skipped: 0, in_progress: true } });
      listRunsMock.mockResolvedValue({ runs: [], manual_tasks: [manualTask('auto_rate', true), manualTask('auto_flower', true)] });
      await act(/* 触发评价。 */ async () => { await hook.result.current.run('auto_rate'); });
      expect(Object.keys(hook.result.current.background)).toEqual(['auto_rate', 'auto_flower']);
      listRunsMock.mockResolvedValue({ runs: [], manual_tasks: [manualTask('auto_rate', false, 4), manualTask('auto_flower', true)] });
      await act(/* 评价先完成。 */ async () => { await vi.advanceTimersByTimeAsync(3_000); });
      expect(hook.result.current.summary).toMatchObject({ task_type: 'auto_rate', success: 4 });
      expect(Object.keys(hook.result.current.background)).toEqual(['auto_flower']);
      listRunsMock.mockResolvedValue({ runs: [], manual_tasks: [manualTask('auto_flower', false, 0, '触发安全验证')] });
      await act(/* 求花失败。 */ async () => { await vi.advanceTimersByTimeAsync(3_000); });
      expect(hook.result.current.error).toBe('触发安全验证');
      expect(hook.result.current.background).toEqual({});
      listRunsMock.mockResolvedValue({ runs: [], manual_tasks: [] });
      await act(/* 再次触发评价，但服务已重启。 */ async () => { await hook.result.current.run('auto_rate'); });
      expect(hook.result.current.error).toContain('服务可能已重启');
      hook.unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  test('任务已转入后台时，设置刷新失败不会误报执行失败', /* 当前回调验证已受理的任务始终进入跟踪。 */ async () => {
    // hook 是账号任务 Hook 的渲染结果。
    const hook = renderHook(renderAutomationHook);
    await waitFor(/* 等待初始读取。 */ () => expect(hook.result.current.loading).toBe(false));
    runTaskMock.mockResolvedValue({ success: true, summary: { task_type: 'auto_polish', found: 0, success: 0, failed: 0, skipped: 0, in_progress: true } });
    getSettingsMock.mockRejectedValue(new Error('网络中断'));
    listRunsMock.mockResolvedValue({ runs: [polishRunFixture('running', 1)], manual_tasks: [] });
    await act(/* 触发擦亮。 */ async () => { await hook.result.current.run('auto_polish'); });
    await waitFor(/* 等待进度显示。 */ () => expect(hook.result.current.background.auto_polish).toMatchObject({ success: 1 }));
    expect(hook.result.current.error).toBe('');
    expect(hook.result.current.retryAvailable).toBe(false);
    hook.unmount();
  });
});

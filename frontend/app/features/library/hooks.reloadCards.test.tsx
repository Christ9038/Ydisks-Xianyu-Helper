// @vitest-environment jsdom
import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';
import * as api from './api';
import { useAutomationOptions } from './hooks';
import type { LibraryCardOption } from './types';

vi.mock('./api', /* 保留真实纯函数并替换四个读取接口。 */ async (importOriginal) => {
  // original 保留真实的 libraryErrorMessage 等纯函数。
  const original = await importOriginal<typeof import('./api')>();
  return { ...original, listCardOptions: vi.fn(), listDeliveryTemplateOptions: vi.fn(), listAccountOptions: vi.fn(), listItemGroupOptions: vi.fn() };
});

describe('useAutomationOptions.reloadCards', /* 只刷新卡密，且丢弃过期响应。 */ () => {
  beforeEach(/* 重置替身。 */ () => {
    vi.clearAllMocks();
    vi.mocked(api.listCardOptions).mockResolvedValue([{ id: 1, name: '旧卡', type: 'data' }]);
    vi.mocked(api.listDeliveryTemplateOptions).mockResolvedValue([]);
    vi.mocked(api.listAccountOptions).mockResolvedValue([]);
    vi.mocked(api.listItemGroupOptions).mockResolvedValue([]);
  });

  test('分组选项仅在读取成功后标记为已读取', /* 空列表只有读取成功后才能说明分组不存在。 */ async () => {
    // loaded 是读取成功的 Hook。
    const loaded = renderHook(/* 创建 Hook。 */ () => useAutomationOptions(true));
    expect(loaded.result.current.itemGroupsLoaded).toBe(false);
    await waitFor(/* 等待首次加载。 */ () => expect(loaded.result.current.itemGroupsLoaded).toBe(true));
    vi.mocked(api.listItemGroupOptions).mockRejectedValue(new Error('读取失败'));
    // failed 是分组读取失败的 Hook。
    const failed = renderHook(/* 创建 Hook。 */ () => useAutomationOptions(true));
    await waitFor(/* 等待错误写入。 */ () => expect(failed.result.current.error).not.toBe(''));
    expect(failed.result.current.itemGroupsLoaded).toBe(false);
    expect(failed.result.current.cards).toHaveLength(1);
  });

  test('重新读取失败时撤销已读取标记', /* 旧分组列表不能再用来判定分组不存在。 */ async () => {
    // hook 支持切换启用状态以触发重读。
    const hook = renderHook(/* enabled 控制是否读取。 */ ({ enabled }) => useAutomationOptions(enabled), { initialProps: { enabled: true } });
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.itemGroupsLoaded).toBe(true));
    vi.mocked(api.listItemGroupOptions).mockRejectedValue(new Error('读取失败'));
    hook.rerender({ enabled: false });
    hook.rerender({ enabled: true });
    await waitFor(/* 等待失败写入。 */ () => expect(hook.result.current.itemGroupsLoaded).toBe(false));
  });

  test('刷新后出现新卡密，其余选项不变', /* 成功路径。 */ async () => {
    // hook 是被测 Hook。
    const hook = renderHook(/* 创建 Hook。 */ () => useAutomationOptions(true));
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.cards).toHaveLength(1));
    vi.mocked(api.listCardOptions).mockResolvedValue([{ id: 1, name: '旧卡', type: 'data' }, { id: 2, name: '新卡', type: 'text' }]);
    await act(/* 触发刷新。 */ async () => hook.result.current.reloadCards());
    expect(hook.result.current.cards.map(/* card 提取名称。 */ card => card.name)).toEqual(['旧卡', '新卡']);
    expect(api.listDeliveryTemplateOptions).toHaveBeenCalledTimes(1);
  });

  test('较早的刷新晚于较新的刷新返回时被丢弃', /* 过期响应。 */ async () => {
    // hook 是被测 Hook。
    const hook = renderHook(/* 创建 Hook。 */ () => useAutomationOptions(true));
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.cards).toHaveLength(1));
    // releaseOld 用于最后才结束较早的刷新。
    let releaseOld: (cards: LibraryCardOption[]) => void = () => undefined;
    vi.mocked(api.listCardOptions).mockReturnValueOnce(new Promise(/* resolver 捕获 resolve。 */ resolve => { releaseOld = resolve; }));
    vi.mocked(api.listCardOptions).mockResolvedValueOnce([{ id: 9, name: '最新', type: 'text' }]);
    // first 是较早的刷新。
    let first: Promise<void> = Promise.resolve();
    await act(/* 先后发起两次刷新。 */ async () => { first = hook.result.current.reloadCards(); await hook.result.current.reloadCards(); });
    await act(/* 较早的刷新此时才返回。 */ async () => { releaseOld([{ id: 5, name: '过期', type: 'text' }]); await first; });
    expect(hook.result.current.cards.map(/* card 提取名称。 */ card => card.name)).toEqual(['最新']);
  });

  test('刷新失败只写入错误，取消不提示', /* 失败路径。 */ async () => {
    // hook 是被测 Hook。
    const hook = renderHook(/* 创建 Hook。 */ () => useAutomationOptions(true));
    await waitFor(/* 等待首次加载。 */ () => expect(hook.result.current.cards).toHaveLength(1));
    vi.mocked(api.listCardOptions).mockRejectedValueOnce(new Error('网络错误'));
    await act(/* 触发失败刷新。 */ async () => hook.result.current.reloadCards());
    expect(hook.result.current.error).toContain('网络错误');
    expect(hook.result.current.cards).toHaveLength(1);
  });
});

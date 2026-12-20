// @vitest-environment jsdom
import { act,renderHook,waitFor } from '@testing-library/react';
import { beforeEach,describe,expect,test,vi } from 'vitest';
import * as api from './api';
import type { ItemGroupSummary } from './models';
import { useItemGroups } from './useItemGroups';

vi.mock('./api', /* 只替换分组读取。 */ async (importOriginal) => ({ ...(await importOriginal<typeof import('./api')>()), getItemGroups: vi.fn() }));

// group 按标识构造测试分组。
const group = (id: string): ItemGroupSummary => ({ id, name: id, members: [] }) as unknown as ItemGroupSummary;

describe('useItemGroups', /* 验证过期响应保护与失败提示。 */ () => {
  beforeEach(/* 重置替身。 */ () => { vi.mocked(api.getItemGroups).mockReset(); });

  test('读取期间发生本地写入时丢弃旧响应并重读', /* 旧数据不能覆盖新改组。 */ async () => {
    // release 放行首个读取。
    let release: (groups: ItemGroupSummary[]) => void = () => undefined;
    vi.mocked(api.getItemGroups)
      .mockImplementationOnce(/* 首个读取保持在途。 */ () => new Promise(/* 保存放行函数。 */ resolve => { release = resolve; }))
      .mockResolvedValue([group('新')]);
    // hook 是被测 Hook。
    const hook = renderHook(/* 创建 Hook。 */ () => useItemGroups());
    act(/* 模拟改组写入。 */ () => hook.result.current.updateGroups([group('本地')]));
    await act(/* 放行旧响应。 */ async () => release([group('旧')]));
    await waitFor(/* 等待重读结果。 */ () => expect(hook.result.current.groups.map(/* 取标识。 */ entry => entry.id)).toEqual(['新']));
    expect(api.getItemGroups).toHaveBeenCalledTimes(2);
  });

  test('首次读取失败时给出提示', /* 失败路径。 */ async () => {
    vi.mocked(api.getItemGroups).mockRejectedValue(new Error('读取失败'));
    // hook 是被测 Hook。
    const hook = renderHook(/* 创建 Hook。 */ () => useItemGroups());
    await waitFor(/* 等待提示。 */ () => expect(hook.result.current.error).not.toBe(''));
    expect(hook.result.current.groups).toEqual([]);
  });
});

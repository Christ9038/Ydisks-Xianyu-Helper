// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, test, vi } from 'vitest';

// listMock 替换审计读取适配器。
const { listMock } = vi.hoisted(/* createListMock 创建读取替身。 */ () => ({ listMock: vi.fn() }));
vi.mock('./api', /* apiModuleFactory 只提供审计读取。 */ () => ({ listAPIAccessTokenAudit: listMock }));

import { useAPIAccessTokenAudit } from './useAPIAccessTokenAudit';

describe('useAPIAccessTokenAudit', /* 覆盖展开、收起、切换过期响应和失败。 */ () => {
  beforeEach(/* 重置替身。 */ () => { listMock.mockReset(); });

  test('展开读取、再次点击收起', /* 验证基本开合。 */ async () => {
    listMock.mockResolvedValue({ success: true, data: [{ id: 1 }] });
    // result 是 Hook 当前值。
    const { result } = renderHook(/* render 挂载 Hook。 */ () => useAPIAccessTokenAudit());
    await act(/* open 展开。 */ async () => { await result.current.toggle('a'); });
    expect(result.current.openId).toBe('a');
    expect(result.current.entries).toHaveLength(1);
    await act(/* close 收起。 */ async () => { await result.current.toggle('a'); });
    expect(result.current.openId).toBe('');
    expect(result.current.entries).toHaveLength(0);
    expect(listMock).toHaveBeenCalledTimes(1);
  });

  test('切换后旧响应不覆盖新结果，且旧请求被取消', /* 验证过期响应隔离。 */ async () => {
    // resolveOld 控制第一个请求何时返回。
    let resolveOld: (value: unknown) => void = /* noop 占位。 */ () => {};
    listMock.mockImplementationOnce(/* slow 返回悬挂请求。 */ () => new Promise(/* hold 保存 resolve。 */ resolve => { resolveOld = resolve; }));
    listMock.mockResolvedValueOnce({ success: true, data: [{ id: 2 }] });
    // result 是 Hook 当前值。
    const { result } = renderHook(/* render 挂载 Hook。 */ () => useAPIAccessTokenAudit());
    // first 是悬挂中的第一次展开。
    let first: Promise<void> = Promise.resolve();
    act(/* openOld 发起第一次读取。 */ () => { first = result.current.toggle('a'); });
    await act(/* openNew 切到另一个令牌。 */ async () => { await result.current.toggle('b'); });
    await act(/* finishOld 让旧请求返回。 */ async () => { resolveOld({ success: true, data: [{ id: 1 }] }); await first; });
    expect(result.current.openId).toBe('b');
    expect(result.current.entries).toEqual([{ id: 2 }]);
    expect(listMock.mock.calls[0][1].aborted).toBe(true);
  });

  test('读取失败给出提示', /* 验证错误状态。 */ async () => {
    listMock.mockRejectedValue(new Error('x'));
    // result 与 unmount 是 Hook 当前值和卸载函数。
    const { result, unmount } = renderHook(/* render 挂载 Hook。 */ () => useAPIAccessTokenAudit());
    await act(/* open 展开。 */ async () => { await result.current.toggle('a'); });
    expect(result.current.error).toContain('失败');
    expect(result.current.loading).toBe(false);
    unmount();
  });
});

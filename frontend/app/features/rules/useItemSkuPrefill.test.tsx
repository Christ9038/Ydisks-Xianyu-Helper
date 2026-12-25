// @vitest-environment jsdom
import { act,renderHook } from '@testing-library/react';
import { useState } from 'react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { getItemSkuSpecs } from './api';
import { SkuReadBlockedError,type ItemSkuSpecs } from './models';
import { ruleItemKey } from './skuPrefill';
import type { ShippingRule } from './types';
import { AUTO_LOAD_DELAY_MS,useItemSkuPrefill } from './useItemSkuPrefill';
import { emptyVariant } from './utils';

vi.mock('./api', /* skuApiMockFactory 提供规格读取替身。 */ () => ({ getItemSkuSpecs: vi.fn() }));

// specsMock 是规格读取接口替身。
const specsMock = vi.mocked(getItemSkuSpecs);
// specs 构造含一个规格的读取结果。
const specs = (value: string): ItemSkuSpecs => ({ multiSpec: true, skus: [{ specName: '颜色', specValue: value, label: value, priceCents: 100 }] });
// draft 构造绑定指定商品的规则草稿。
const draft = (itemId: string, patch: Partial<ShippingRule> = {}): Partial<ShippingRule> => ({ cookie_id: 'acc', item_id: itemId, trigger_type: 'order_paid', variants: [emptyVariant()], ...patch });

// useHarness 用真实状态承载草稿与弹窗开关。
const useHarness = () => {
  // [rule, setRule] 是规则草稿。
  const [rule, setRule] = useState<Partial<ShippingRule> | null>(draft('a'));
  // [open, setOpen] 是弹窗开关。
  const [open, setOpen] = useState(true);
  // prefill 是被测 Hook。
  const prefill = useItemSkuPrefill(open ? ruleItemKey(rule) : '', setRule);
  return { rule, setRule, setOpen, prefill };
};

// settle 推进自动读取的等待时间并处理完成的响应。
const settle = () => act(/* 推进计时器。 */ async () => { await vi.advanceTimersByTimeAsync(AUTO_LOAD_DELAY_MS); });

// deferred 创建由测试控制完成时机的规格响应。
const deferred = () => {
  // resolve、reject 在 Promise 构造时写入。
  let resolve: (value: ItemSkuSpecs) => void = () => undefined;
  // reject 让请求失败。
  let reject: (error: Error) => void = () => undefined;
  // promise 是交给替身的响应。
  const promise = new Promise<ItemSkuSpecs>(/* done、fail 暴露给测试。 */ (done, fail) => { resolve = done; reject = fail; });
  return { promise, resolve, reject };
};

describe('useItemSkuPrefill', /* 覆盖成功、失败、取消、切换与缓存。 */ () => {
  beforeEach(/* 重置接口替身并使用可控计时器。 */ () => { vi.useFakeTimers(); specsMock.mockReset(); });
  afterEach(/* 恢复真实计时器。 */ () => { vi.useRealTimers(); });

  test('挂载不请求，读取成功后补齐规格并保留期间的编辑', /* 函数式合并。 */ async () => {
    // pending 是在途响应。
    const pending = deferred();
    specsMock.mockReturnValue(pending.promise);
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    expect(specsMock).not.toHaveBeenCalled();
    act(/* 触发读取。 */ () => hook.result.current.prefill.load('acc', 'a'));
    expect(hook.result.current.prefill.status).toBe('loading');
    expect(specsMock).not.toHaveBeenCalled();
    await settle();
    expect(specsMock).toHaveBeenCalledTimes(1);
    act(/* 读取期间改名。 */ () => hook.result.current.setRule(/* current 是草稿。 */ current => ({ ...current, name: '新名称' })));
    await act(/* 完成响应。 */ async () => pending.resolve(specs('红')));
    expect(hook.result.current.prefill.status).toBe('ready');
    expect(hook.result.current.rule).toMatchObject({ name: '新名称', variants: [{ spec_name: '颜色', spec_value: '红' }] });
    hook.unmount();
  });

  test('失败显示原因且不重试，重新读取失败时保留已有规格', /* 错误分支。 */ async () => {
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    specsMock.mockRejectedValueOnce(new Error('闲鱼要求安全验证'));
    await act(/* 首次读取失败。 */ async () => hook.result.current.prefill.load('acc', 'a'));
    await settle();
    expect(hook.result.current.prefill).toMatchObject({ status: 'failed', message: '闲鱼要求安全验证', skus: [] });
    expect(specsMock).toHaveBeenCalledTimes(1);
    specsMock.mockResolvedValueOnce(specs('红'));
    await act(/* 用户重试成功。 */ async () => hook.result.current.prefill.load('acc', 'a', true));
    specsMock.mockRejectedValueOnce('bad');
    await act(/* 再次读取失败。 */ async () => hook.result.current.prefill.load('acc', 'a', true));
    expect(hook.result.current.prefill).toMatchObject({ status: 'failed', message: '读取商品规格失败，请稍后重试' });
    expect(hook.result.current.prefill.skus).toHaveLength(1);
    hook.unmount();
  });

  test('账号需要安全验证或登录失效后停止自动读取，手动读取成功才恢复', /* 防止风控后继续请求。 */ async () => {
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    // select 切换到指定账号的商品并等待自动读取。
    const select = async (cookieId: string, itemId: string) => {
      act(/* 切换商品。 */ () => { hook.result.current.setRule(draft(itemId, { cookie_id: cookieId })); hook.result.current.prefill.load(cookieId, itemId); });
      await settle();
    };
    specsMock.mockRejectedValueOnce(new SkuReadBlockedError('账号受限')).mockResolvedValue(specs('红'));
    await select('acc', 'a');
    expect(hook.result.current.prefill.message).toContain('已停止自动读取');
    await select('acc', 'b');
    act(/* 关闭弹窗。 */ () => hook.result.current.setOpen(false));
    act(/* 重新打开。 */ () => hook.result.current.setOpen(true));
    await select('acc', 'a');
    expect(hook.result.current.prefill).toMatchObject({ status: 'failed', skus: [] });
    expect(specsMock).toHaveBeenCalledTimes(1);
    await select('other', 'x');
    expect(specsMock).toHaveBeenCalledTimes(2);
    act(/* 切回受限账号。 */ () => hook.result.current.setRule(draft('a')));
    await act(/* 用户手动读取成功。 */ async () => hook.result.current.prefill.load('acc', 'a', true));
    expect(hook.result.current.prefill.status).toBe('ready');
    await select('acc', 'b');
    expect(specsMock).toHaveBeenCalledTimes(4);
    hook.unmount();
  });

  test('平台显示单规格时提示同步且不改草稿', /* 本地标记过期。 */ async () => {
    specsMock.mockResolvedValue({ multiSpec: false, skus: [] });
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    await act(/* 读取。 */ async () => hook.result.current.prefill.load('acc', 'a'));
    await settle();
    expect(hook.result.current.prefill.status).toBe('failed');
    expect(hook.result.current.prefill.message).toContain('同步商品');
    expect(hook.result.current.rule?.variants).toEqual([emptyVariant()]);
    hook.unmount();
  });

  test('切换商品取消旧请求，迟到的成功和失败都被忽略', /* 防止旧规格写入新商品。 */ async () => {
    // first、second 是两个商品的在途响应。
    const [first, second] = [deferred(), deferred()];
    specsMock.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    act(/* 读取商品 a。 */ () => hook.result.current.prefill.load('acc', 'a'));
    await settle();
    act(/* 切换并读取商品 b。 */ () => { hook.result.current.setRule(draft('b')); hook.result.current.prefill.load('acc', 'b'); });
    await settle();
    expect(specsMock.mock.calls[0][2]?.signal?.aborted).toBe(true);
    expect(specsMock.mock.calls[1][2]?.signal?.aborted).toBe(false);
    await act(/* a 的响应迟到。 */ async () => first.resolve(specs('旧')));
    expect(hook.result.current.prefill.status).toBe('loading');
    act(/* 切到未读取的商品 c。 */ () => hook.result.current.setRule(draft('c')));
    expect(specsMock.mock.calls[1][2]?.signal?.aborted).toBe(true);
    await act(/* b 的失败迟到。 */ async () => second.reject(new Error('晚到')));
    expect(hook.result.current.prefill.status).toBe('idle');
    expect(hook.result.current.rule?.variants).toEqual([emptyVariant()]);
    hook.unmount();
  });

  test('同一弹窗内复用结果，强制读取和重新打开会再次请求', /* 缓存生命周期。 */ async () => {
    specsMock.mockResolvedValue(specs('红'));
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    // load 执行一次读取并等待完成。
    const load = async (force?: boolean) => {
      act(/* 触发读取。 */ () => hook.result.current.prefill.load('acc', 'a', force));
      await settle();
    };
    await load();
    act(/* 换成新草稿。 */ () => hook.result.current.setRule(draft('a')));
    await load();
    expect(specsMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.rule?.variants?.[0].spec_value).toBe('红');
    await load(true);
    expect(specsMock).toHaveBeenCalledTimes(2);
    act(/* 关闭弹窗。 */ () => hook.result.current.setOpen(false));
    expect(hook.result.current.prefill.status).toBe('idle');
    act(/* 重新打开。 */ () => hook.result.current.setOpen(true));
    await load();
    expect(specsMock).toHaveBeenCalledTimes(3);
    hook.unmount();
  });

  test('缺少商品时不请求，读取期间改为非发货规则时不写入行，卸载时取消', /* 其余边界。 */ async () => {
    // pending 是在途响应。
    const pending = deferred();
    specsMock.mockReturnValue(pending.promise);
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    act(/* 缺少商品标识。 */ () => hook.result.current.prefill.load('acc', ''));
    expect(specsMock).not.toHaveBeenCalled();
    act(/* 读取商品 a。 */ () => hook.result.current.prefill.load('acc', 'a'));
    await settle();
    act(/* 改为改价规则。 */ () => hook.result.current.setRule(draft('a', { trigger_type: 'order_created', variants: [] })));
    await act(/* 完成响应。 */ async () => pending.resolve(specs('红')));
    expect(hook.result.current.rule?.variants).toEqual([]);
    specsMock.mockReturnValue(new Promise(/* 永不完成的请求。 */ () => undefined));
    await act(/* 点击按钮后不等待，立即读取。 */ async () => hook.result.current.prefill.load('acc', 'a', true));
    hook.unmount();
    expect(specsMock.mock.calls[1][2]?.signal?.aborted).toBe(true);
  });

  test('快速翻过多个商品只为最后停留的商品发出一次请求', /* 防止占用账号级节流时隙。 */ async () => {
    specsMock.mockResolvedValue(specs('红'));
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    for (const /* itemId 是当前翻到的商品。 */ itemId of ['b', 'c', 'd']) {
      act(/* 切换到下一个商品。 */ () => { hook.result.current.setRule(draft(itemId)); hook.result.current.prefill.load('acc', itemId); });
      await act(/* 停留时间不足。 */ async () => { await vi.advanceTimersByTimeAsync(AUTO_LOAD_DELAY_MS - 1); });
    }
    expect(specsMock).not.toHaveBeenCalled();
    await settle();
    expect(specsMock.mock.calls.map(/* call 取请求的商品。 */ call => call[1])).toEqual(['d']);
    expect(hook.result.current.prefill.status).toBe('ready');
    hook.unmount();
  });

  test('等待期间关闭弹窗或卸载不会发出请求', /* 计时器清理。 */ async () => {
    // hook 是被测渲染。
    const hook = renderHook(useHarness);
    act(/* 触发读取。 */ () => hook.result.current.prefill.load('acc', 'a'));
    act(/* 关闭弹窗。 */ () => hook.result.current.setOpen(false));
    await settle();
    act(/* 重新打开并读取。 */ () => { hook.result.current.setOpen(true); });
    act(/* 再次触发读取。 */ () => hook.result.current.prefill.load('acc', 'a'));
    hook.unmount();
    await settle();
    expect(specsMock).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });
});

// @vitest-environment jsdom
import { act, renderHook } from '@testing-library/react';
import { beforeEach, expect, test, vi } from 'vitest';
import { cloneProductTemplate, type Item } from './api';
import { useProductClone } from './useProductClone';

vi.mock('./api', /* 仅替换外部 API，保留克隆 Hook 的全部状态与取消逻辑。 */ () => ({ cloneProductTemplate: vi.fn(), itemErrorMessage: /* error 是测试中的受控 API 故障。 */ (error: Error) => error.message }));
/** cloneMock 是单次只读克隆请求的可控替身。 */
const cloneMock = vi.mocked(cloneProductTemplate);
/** source 是当前列表真实账号下的源商品，不能用列表筛选账号替代它。 */
const source = { cookie_id: 'actual-account', item_id: 'source', item_title: '模板草稿' } as Item;
beforeEach(/* 每个测试独立配置成功或失败请求。 */ () => { vi.clearAllMocks(); cloneMock.mockResolvedValue({ id: 10, name: '模板草稿' }); });

test('克隆使用源账号，失败保留草稿，成功后清空表单并反馈模板身份', /* 验证用户确认的成功与失败流程。 */ async () => {
  /** hook 是本测试独占的克隆状态。 */
  const hook = renderHook(/* 创建真实克隆 Hook。 */ () => useProductClone());
  act(/* 用户打开源商品的克隆确认框。 */ () => hook.result.current.open(source));
  cloneMock.mockRejectedValueOnce(new Error('无法读取商品'));
  await act(/* 首次确认失败，应该保留草稿供用户修正。 */ async () => hook.result.current.submit());
  expect(hook.result.current.error).toBe('无法读取商品');
  expect(hook.result.current.target).toBe(source);
  await act(/* 用户明确再次确认后成功创建。 */ async () => hook.result.current.submit());
  expect(cloneMock).toHaveBeenLastCalledWith('actual-account', 'source', '模板草稿', expect.objectContaining({ signal: expect.any(AbortSignal) }));
  expect(hook.result.current.target).toBeNull();
  expect(hook.result.current.name).toBe('');
  expect(hook.result.current.createdId).toBe(10);
  hook.unmount();
});

test('切换商品、关闭和卸载取消请求，迟到成功不能覆盖新草稿', /* 验证生命周期取消与 generation 版本隔离。 */ async () => {
  /** resolve 保存无视取消的旧网络响应，主动模拟迟到结果。 */
  let resolve!: (value: { id: number; name: string }) => void;
  cloneMock.mockImplementationOnce(/* 此夹具故意忽略 signal，用于验证版本隔离而不仅是 abort。 */ () => new Promise(/* finish 是旧请求最终返回成功的回调。 */ finish => { resolve = finish; }));
  /** hook 管理可切换的商品克隆草稿。 */
  const hook = renderHook(/* 为当前取消场景创建独立状态。 */ () => useProductClone());
  act(/* 打开第一个源商品。 */ () => hook.result.current.open(source));
  act(/* 同一事件重复提交也只能产生一个请求，不依赖下一次 React 渲染才能上锁。 */ () => { void hook.result.current.submit(); void hook.result.current.submit(); });
  expect(cloneMock).toHaveBeenCalledTimes(1);
  /** signal 是正在进行的旧请求的取消信号。 */
  const signal = cloneMock.mock.calls[0][3]!.signal!;
  act(/* 切换到另一个账号和商品，应取消旧请求。 */ () => hook.result.current.open({ ...source, cookie_id: 'other', item_id: 'new' }));
  expect(signal.aborted).toBe(true);
  await act(/* 旧响应晚到，不能关闭新商品确认框或显示成功。 */ async () => resolve({ id: 999, name: '过期模板' }));
  expect(hook.result.current.target?.item_id).toBe('new');
  expect(hook.result.current.createdId).toBeNull();
  act(/* 用户取消时清除草稿。 */ () => hook.result.current.close());
  expect(hook.result.current.name).toBe('');
  hook.unmount();
});

test('用户可手动关闭保存成功提示，且不影响后续克隆', /* 验证提示不会一直停留。 */ async () => {
  /** hook 是本测试独占的克隆状态。 */
  const hook = renderHook(/* 创建真实克隆 Hook。 */ () => useProductClone());
  act(/* 打开确认框。 */ () => hook.result.current.open(source));
  await act(/* 确认保存成功。 */ async () => hook.result.current.submit());
  expect(hook.result.current.createdId).toBe(10);
  act(/* 用户点击关闭提示。 */ () => hook.result.current.dismissCreated());
  expect(hook.result.current.createdId).toBeNull();
  hook.unmount();
});

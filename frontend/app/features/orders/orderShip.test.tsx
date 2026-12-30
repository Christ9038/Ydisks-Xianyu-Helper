// @vitest-environment jsdom
import { act,renderHook } from '@testing-library/react';
import { afterEach,beforeEach,expect,test,vi } from 'vitest';
import type { OrderBatchResponse } from './api';
import { manualShipOrder } from './api';
import { useOrderShip } from './orderShip';

vi.mock('./api', /* 只替换会触发平台动作的发货接口。 */ () => ({ manualShipOrder: vi.fn() }));

/** shipResponse 构造单笔订单的发货响应。 */
const shipResponse = (success: boolean, message: string, status?: 'needs_confirmation'): OrderBatchResponse => ({ results: [{ order_id: 'a', success, message, status }] } as OrderBatchResponse);

/** renderShip 渲染发货 Hook，并返回订单刷新替身。 */
const renderShip = () => {
  // onChanged 记录订单刷新次数。
  const onChanged = vi.fn();
  return { onChanged, hook: renderHook(/* 固定刷新函数。 */ () => useOrderShip({ onChanged })) };
};

/** deferShip 让下一次发货保持未完成，返回由测试控制的完成函数。 */
const deferShip = () => {
  // control 保存在途请求的完成函数，发货提交后才会赋值。
  const control = {} as { /** 以响应完成请求。 */ resolve: (value: OrderBatchResponse) => void; /** 以异常结束请求。 */ reject: (error: Error) => void };
  vi.mocked(manualShipOrder).mockImplementationOnce(/* 请求由测试收束。 */ () => new Promise(/* resolve、reject 是请求的完成函数。 */ (resolve, reject) => { control.resolve = resolve; control.reject = reject; }));
  return control;
};

beforeEach(/* 重置接口与浏览器提示替身。 */ () => {
  vi.resetAllMocks();
  vi.spyOn(window, 'alert').mockImplementation(/* 屏蔽提示。 */ () => undefined);
});
afterEach(/* 恢复浏览器替身。 */ () => { vi.restoreAllMocks(); });

test('成功后展示结果并刷新，失败与异常只展示原因', /* 验证三种直接结果。 */ async () => {
  // hook、onChanged 是被测实例与刷新替身。
  const { hook, onChanged } = renderShip();
  act(/* 打开订单 a。 */ () => hook.result.current.handleShip('a'));
  vi.mocked(manualShipOrder).mockResolvedValueOnce(shipResponse(false, '账号未在线')).mockRejectedValueOnce(new Error('网络错误')).mockResolvedValueOnce(shipResponse(true, '发货成功'));
  await act(/* 业务失败。 */ async () => hook.result.current.executeShip('full_delivery'));
  expect(hook.result.current.shipResult).toEqual({ success: false, message: '账号未在线' });
  await act(/* 请求异常。 */ async () => hook.result.current.executeShip('full_delivery'));
  expect(hook.result.current.shipResult).toEqual({ success: false, message: '网络错误' });
  expect(onChanged).not.toHaveBeenCalled();
  await act(/* 发货成功。 */ async () => hook.result.current.executeShip('status_only'));
  expect(hook.result.current.shipResult).toEqual({ success: true, message: '发货成功' });
  expect(manualShipOrder).toHaveBeenLastCalledWith(['a'], 'status_only');
  expect(onChanged).toHaveBeenCalledTimes(1);
});

test('曾发过货时取消不重发，确认后带标记提交', /* 验证二次确认。 */ async () => {
  // hook 是被测实例。
  const { hook } = renderShip();
  // confirm 依次模拟取消与同意。
  const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
  act(/* 打开订单 a。 */ () => hook.result.current.handleShip('a'));
  vi.mocked(manualShipOrder).mockResolvedValueOnce(shipResponse(false, '曾发过货', 'needs_confirmation'));
  await act(/* 用户取消。 */ async () => hook.result.current.executeShip('full_delivery'));
  expect(manualShipOrder).toHaveBeenCalledTimes(1);
  expect(hook.result.current.shipResult?.message).toContain('已取消');
  vi.mocked(manualShipOrder).mockResolvedValueOnce(shipResponse(false, '曾发过货', 'needs_confirmation')).mockResolvedValueOnce(shipResponse(true, '完成'));
  await act(/* 用户同意。 */ async () => hook.result.current.executeShip('full_delivery'));
  expect(manualShipOrder).toHaveBeenLastCalledWith(['a'], 'full_delivery', true);
  expect(confirm).toHaveBeenCalledTimes(2);
});

test('在途时重复点击和换单都不能再次提交，迟到失败提示原订单', /* 验证重复提交保护与换单隔离。 */ async () => {
  // hook、onChanged 是被测实例与刷新替身。
  const { hook, onChanged } = renderShip();
  // pending 控制订单 a 的在途发货。
  const pending = deferShip();
  act(/* 打开订单 a。 */ () => hook.result.current.handleShip('a'));
  // task 是订单 a 的发货任务。
  let task!: Promise<void>;
  act(/* 提交订单 a。 */ () => { task = hook.result.current.executeShip('full_delivery'); });
  await act(/* 重复点击。 */ async () => hook.result.current.executeShip('full_delivery'));
  act(/* 换到订单 b。 */ () => hook.result.current.handleShip('b'));
  expect(hook.result.current.shipLoading).toBe(true);
  await act(/* 换单后尝试提交。 */ async () => hook.result.current.executeShip('full_delivery'));
  expect(manualShipOrder).toHaveBeenCalledTimes(1);
  await act(/* 订单 a 迟到失败。 */ async () => { pending.resolve(shipResponse(false, '库存不足')); await task; });
  expect(window.alert).toHaveBeenCalledWith('订单 a：库存不足');
  expect(onChanged).toHaveBeenCalledTimes(1);
  expect(hook.result.current).toMatchObject({ shipOrderId: 'b', shipResult: null, shipLoading: false });
});

test('关闭后成功只刷新，卸载后异常不刷新也不提示', /* 验证关闭与卸载的不同收束。 */ async () => {
  // hook、onChanged 是被测实例与刷新替身。
  const { hook, onChanged } = renderShip();
  act(/* 打开订单 a。 */ () => hook.result.current.handleShip('a'));
  // first 控制关闭前提交的发货。
  const first = deferShip();
  // task 是当前在途任务。
  let task!: Promise<void>;
  act(/* 提交后关闭。 */ () => { task = hook.result.current.executeShip('status_only'); });
  act(/* 关闭弹窗。 */ () => hook.result.current.closeShipModal());
  await act(/* 关闭后成功。 */ async () => { first.resolve(shipResponse(true, '完成')); await task; });
  expect(onChanged).toHaveBeenCalledTimes(1);
  expect(hook.result.current.showShipModal).toBe(false);
  // second 控制卸载前提交的发货。
  const second = deferShip();
  act(/* 再次提交。 */ () => { task = hook.result.current.executeShip('status_only'); });
  hook.unmount();
  await act(/* 卸载后异常。 */ async () => { second.reject(new Error('断开')); await task; });
  expect(onChanged).toHaveBeenCalledTimes(1);
  expect(window.alert).not.toHaveBeenCalled();
});

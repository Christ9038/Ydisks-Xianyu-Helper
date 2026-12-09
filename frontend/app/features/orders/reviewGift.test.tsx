// @vitest-environment jsdom
import { act,cleanup,fireEvent,render,renderHook,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { sendOrderReviewGift } from './api';
import { ReviewGiftSection } from './components/ReviewGiftSection';
import type { OrderReviewGiftResult } from './models';
import { useOrderReviewGift } from './reviewGift';

vi.mock('./api', /* reviewGiftApiMockFactory 提供补发评价赠品的确定性 API 替身。 */ () => ({
  sendOrderReviewGift: vi.fn(),
}));

// sendMock 是补发接口替身。
const sendMock = vi.mocked(sendOrderReviewGift);

// deferred 创建可由测试手动完成的 Promise，用于构造卸载后才完成或并发点击的请求。
const deferred = <T,>() => {
  // resolve 在测试中手动触发。
  let resolve!: (value: T) => void;
  // promise 是挂起的请求。
  const promise = new Promise<T>(/* settle 捕获 Promise 的完成函数。 */ res => { resolve = res; });
  return { promise, resolve };
};

describe('useOrderReviewGift', /* 验证补发的成功、失败、重复点击与卸载丢弃。 */ () => {
  beforeEach(/* 重置替身。 */ () => vi.clearAllMocks());
  afterEach(/* 卸载渲染树。 */ () => cleanup());

  test('成功后记录结果并清空错误，失败后展示原因', /* 验证成功与失败路径。 */ async () => {
    sendMock.mockRejectedValueOnce(new Error('该订单的评价赠品已发送、正在发送或已被取消，不会重复发送')).mockRejectedValueOnce('boom')
      .mockResolvedValueOnce({ status: 'queued', startedRules: 1 });
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染订单 order-1 的补发状态。 */ () => useOrderReviewGift('order-1'));
    await act(/* 第一次补发失败。 */ async () => hook.result.current.send());
    expect(hook.result.current.error).toContain('不会重复发送');
    expect(hook.result.current.result).toBeNull();
    await act(/* 非 Error 失败使用兜底文案。 */ async () => hook.result.current.send());
    expect(hook.result.current.error).toBe('补发评价赠品失败');
    await act(/* 第三次补发成功。 */ async () => hook.result.current.send());
    expect(sendMock).toHaveBeenLastCalledWith('order-1');
    expect(hook.result.current.result).toEqual({ status: 'queued', startedRules: 1 });
    expect(hook.result.current.error).toBeNull();
    expect(hook.result.current.busy).toBe(false);
  });

  test('提交中重复点击只发送一次请求', /* 验证同步提交闸门。 */ async () => {
    // pending 是挂起的补发请求。
    const pending = deferred<OrderReviewGiftResult>();
    sendMock.mockReturnValueOnce(pending.promise);
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染订单 order-1 的补发状态。 */ () => useOrderReviewGift('order-1'));
    // first、second 是连续两次点击。
    let first!: Promise<void>;
    act(/* 连续触发两次补发。 */ () => { first = hook.result.current.send(); void hook.result.current.send(); });
    expect(sendMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.busy).toBe(true);
    await act(/* 完成挂起请求。 */ async () => { pending.resolve({ status: 'sent', startedRules: 1 }); await first; });
    expect(hook.result.current.result?.status).toBe('sent');
  });

  test('卸载后到达的结果被丢弃', /* 验证切换订单后旧结果不写入。 */ async () => {
    // pending 是卸载后才完成的补发请求。
    const pending = deferred<OrderReviewGiftResult>();
    sendMock.mockReturnValueOnce(pending.promise);
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染订单 order-1 的补发状态。 */ () => useOrderReviewGift('order-1'));
    // inFlight 是卸载前发起的补发。
    let inFlight!: Promise<void>;
    act(/* 发起补发。 */ () => { inFlight = hook.result.current.send(); });
    hook.unmount();
    pending.resolve({ status: 'sent', startedRules: 1 });
    await inFlight;
    expect(hook.result.current.result).toBeNull();
  });
});

describe('ReviewGiftSection', /* 验证补发区块的二次确认与结果展示。 */ () => {
  beforeEach(/* 重置替身。 */ () => vi.clearAllMocks());
  afterEach(/* 卸载渲染树并还原浏览器替身。 */ () => { cleanup(); vi.restoreAllMocks(); });

  test('取消确认不发请求，确认后展示结果并禁用按钮', /* 验证确认流程。 */ async () => {
    // confirmSpy 第一次取消、第二次确认。
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
    sendMock.mockResolvedValueOnce({ status: 'sent', startedRules: 1 });
    render(<ReviewGiftSection orderId="order-9" />);
    fireEvent.click(screen.getByRole('button', { name: '补发评价赠品' }));
    expect(sendMock).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '补发评价赠品' }));
    expect(confirmSpy.mock.calls[1][0]).toContain('同一订单只会发送一次');
    expect(await screen.findByText('已补发评价赠品。')).toBeTruthy();
    expect(sendMock).toHaveBeenCalledWith('order-9');
    expect((screen.getByRole('button', { name: '补发评价赠品' }) as HTMLButtonElement).disabled).toBe(true);
  });

  test('延迟入队与失败分别展示对应提示', /* 验证 queued 文案与错误提示。 */ async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    sendMock.mockRejectedValueOnce(new Error('未匹配到启用的评价后发送赠品规则')).mockResolvedValueOnce({ status: 'queued', startedRules: 1 });
    render(<ReviewGiftSection orderId="order-9" />);
    fireEvent.click(screen.getByRole('button', { name: '补发评价赠品' }));
    expect((await screen.findByRole('alert')).textContent).toContain('未匹配到启用的评价后发送赠品规则');
    fireEvent.click(screen.getByRole('button', { name: '补发评价赠品' }));
    await waitFor(/* 等待入队提示。 */ () => expect(screen.getByRole('status').textContent).toContain('延迟队列'));
  });
});

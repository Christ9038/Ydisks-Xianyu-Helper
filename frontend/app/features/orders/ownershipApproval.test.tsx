// @vitest-environment jsdom
import { act,cleanup,fireEvent,render,renderHook,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { approveOrderOwnership,getOrderOwnershipApproval,revokeOrderOwnership } from './api';
import { OwnershipReviewSection } from './components/OwnershipReviewSection';
import type { AccountDetail,OrderOwnershipApproval } from './models';
import { useOrderOwnershipApproval } from './ownershipApproval';

vi.mock('./api', /* ownershipApiMockFactory 提供改挂确认的确定性 API 替身。 */ () => ({
  getOrderOwnershipApproval: vi.fn(),
  approveOrderOwnership: vi.fn(),
  revokeOrderOwnership: vi.fn(),
}));

// getMock 是读取确认接口替身。
const getMock = vi.mocked(getOrderOwnershipApproval);
// approveMock 是确认接口替身。
const approveMock = vi.mocked(approveOrderOwnership);
// revokeMock 是撤销接口替身。
const revokeMock = vi.mocked(revokeOrderOwnership);

// approvalFixture 是一条指向卖家账号的确认。
const approvalFixture: OrderOwnershipApproval = { orderId: 'order-1', targetCookieId: 'acc-seller', approvedAtMs: 1_700_000_000_000 };

// deferred 创建可由测试手动完成的 Promise，用于构造卸载后才完成的请求。
const deferred = <T,>() => {
  // resolve 在测试中手动触发。
  let resolve!: (value: T) => void;
  // promise 是挂起的请求。
  const promise = new Promise<T>(/* settle 捕获 Promise 的完成函数。 */ res => { resolve = res; });
  return { promise, resolve };
};

describe('useOrderOwnershipApproval', /* 验证改挂确认的读取、确认、撤销、失败与卸载丢弃。 */ () => {
  beforeEach(/* 重置替身。 */ () => vi.clearAllMocks());
  afterEach(/* 卸载渲染树。 */ () => cleanup());

  test('读取后确认与撤销更新状态', /* 验证读取、确认与撤销的成功路径。 */ async () => {
    getMock.mockResolvedValue(null);
    approveMock.mockResolvedValue(approvalFixture);
    revokeMock.mockResolvedValue(undefined);
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染订单 order-1 的确认状态。 */ () => useOrderOwnershipApproval('order-1'));
    await waitFor(/* 等待读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    expect(hook.result.current.approval).toBeNull();
    expect(getMock.mock.calls[0][0]).toBe('order-1');

    await act(/* 提交确认。 */ async () => hook.result.current.approve('acc-seller'));
    expect(approveMock).toHaveBeenCalledWith('order-1', 'acc-seller');
    expect(hook.result.current.approval).toEqual(approvalFixture);
    expect(hook.result.current.busy).toBe(false);

    await act(/* 撤销确认。 */ async () => hook.result.current.revoke());
    expect(revokeMock).toHaveBeenCalledWith('order-1');
    expect(hook.result.current.approval).toBeNull();
  });

  test('读取与提交失败展示错误，重新读取后恢复', /* 验证失败提示与重新读取。 */ async () => {
    getMock.mockRejectedValueOnce(new Error('订单不存在')).mockResolvedValueOnce(approvalFixture);
    approveMock.mockRejectedValueOnce(new Error('目标账号不存在或无权操作')).mockRejectedValueOnce('boom');
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染订单 order-1 的确认状态。 */ () => useOrderOwnershipApproval('order-1'));
    await waitFor(/* 等待读取失败。 */ () => expect(hook.result.current.error).toBe('订单不存在'));
    await act(/* 重新读取。 */ async () => hook.result.current.reload());
    await waitFor(/* 等待重新读取成功。 */ () => expect(hook.result.current.approval).toEqual(approvalFixture));
    expect(hook.result.current.error).toBeNull();

    await act(/* 提交失败的确认。 */ async () => hook.result.current.approve('x'));
    expect(hook.result.current.error).toBe('目标账号不存在或无权操作');
    expect(hook.result.current.approval).toEqual(approvalFixture);
    await act(/* 提交无信息的失败。 */ async () => hook.result.current.approve('x'));
    expect(hook.result.current.error).toBe('保存改挂确认失败');
  });

  test('重复点击只提交一次，卸载后丢弃在途结果并取消读取', /* 验证提交闸门、卸载丢弃与读取取消。 */ async () => {
    getMock.mockResolvedValue(null);
    // pending 是卸载时仍在进行的确认请求。
    const pending = deferred<OrderOwnershipApproval>();
    approveMock.mockReturnValue(pending.promise);
    // hook 是被测 Hook 的渲染结果。
    const hook = renderHook(/* 渲染订单 order-1 的确认状态。 */ () => useOrderOwnershipApproval('order-1'));
    await waitFor(/* 等待读取完成。 */ () => expect(hook.result.current.loading).toBe(false));
    act(/* 连续点击两次确认。 */ () => {
      void hook.result.current.approve('acc-seller');
      void hook.result.current.approve('acc-seller');
    });
    expect(approveMock).toHaveBeenCalledTimes(1);
    hook.unmount();
    await act(/* 请求在卸载后才完成，必须被忽略而不抛出。 */ async () => { pending.resolve(approvalFixture); });

    // slow 是卸载时仍在进行的读取。
    const slow = deferred<OrderOwnershipApproval | null>();
    getMock.mockReturnValueOnce(slow.promise);
    // second 是另一个订单的 Hook 实例。
    const second = renderHook(/* 渲染订单 order-2 的确认状态。 */ () => useOrderOwnershipApproval('order-2'));
    // signal 是该读取的取消信号。
    const signal = getMock.mock.calls.at(-1)?.[1]?.signal;
    second.unmount();
    expect(signal?.aborted).toBe(true);
    await act(/* 读取在卸载后完成。 */ async () => { slow.resolve(approvalFixture); });
  });
});

describe('OwnershipReviewSection', /* 验证归属复核区块的二次确认与展示。 */ () => {
  // accounts 是当前用户的两个账号。
  const accounts = [{ id: 'acc-a' }, { id: 'acc-seller' }] as AccountDetail[];
  // label 是账号展示名替身。
  const label = (id: string) => `昵称-${id}`;

  beforeEach(/* 重置替身。 */ () => vi.clearAllMocks());
  afterEach(/* 恢复浏览器替身并卸载。 */ () => { vi.restoreAllMocks(); cleanup(); });

  test('取消二次确认不提交，确认后提交并展示待同步状态', /* 验证二次确认与待同步展示。 */ async () => {
    getMock.mockResolvedValue(null);
    approveMock.mockResolvedValue(approvalFixture);
    // confirmSpy 第一次取消、第二次确认。
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
    render(<OwnershipReviewSection orderId="order-1" currentCookieId="acc-a" accounts={accounts} accountLabel={label} />);
    await waitFor(/* 等待下拉框出现。 */ () => expect(screen.getByLabelText('真实卖家账号')).toBeTruthy());
    expect(screen.queryByRole('option', { name: '昵称-acc-a' })).toBeNull();
    fireEvent.change(screen.getByLabelText('真实卖家账号'), { target: { value: 'acc-seller' } });
    fireEvent.click(screen.getByText('确认改挂到该账号'));
    expect(confirmSpy.mock.calls[0][0]).toContain('昵称-acc-seller');
    expect(approveMock).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText('确认改挂到该账号'));
    await waitFor(/* 等待待同步提示。 */ () => expect(screen.getByText(/在该账号执行“一键同步订单”后生效/)).toBeTruthy());
    expect(approveMock).toHaveBeenCalledWith('order-1', 'acc-seller');
  });

  test('只有一个账号且没有确认时不渲染', /* 验证没有可选目标时隐藏区块。 */ async () => {
    getMock.mockResolvedValue(null);
    // container 是渲染容器。
    const { container } = render(<OwnershipReviewSection orderId="order-1" currentCookieId="acc-a" accounts={[accounts[0]]} accountLabel={label} />);
    expect(container.textContent).toBe('');
  });
});

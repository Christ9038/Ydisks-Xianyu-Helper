// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { AccountOption, SecurityViolationList } from '../api';

// securityMocks 保存安全中心页面测试使用的 API 替身。
const securityMocks = vi.hoisted(/* securityMockFactory 创建页面测试共享替身。 */ () => ({
  accounts: [
    { id: 'account-1', nickname: 'Alpha' },
    { id: 'account-2', nickname: 'Beta' },
  ] as AccountOption[],
  fetchAccounts: vi.fn(),
  fetchSecurityViolations: vi.fn(),
}));

vi.mock('../api', /* securityApiMockFactory 提供账号与违规列表读取替身。 */ () => ({
  fetchAccounts: securityMocks.fetchAccounts,
  fetchSecurityViolations: securityMocks.fetchSecurityViolations,
  isAccountBlockedError: /* error 是待判断的查询错误。 */ (error: { /* code 是服务端错误码。 */ code?: string }) => error.code === 'platform_risk_verification',
  VIOLATION_STATUS_TABS: [
    { value: '', label: '全部' },
    { value: '10', label: '待处罚' },
    { value: '0', label: '处罚中' },
  ],
}));

import SecurityCenter from './SecurityCenter';

/** emptyViolations 构造一条空违规列表响应。 */
const emptyViolations = (score: number | null): SecurityViolationList => ({
  success: true,
  score,
  data: [],
  total: 0,
  page: 1,
  page_size: 20,
  has_next: false,
});

describe('SecurityCenter', () => {
  beforeEach(/* 重置 API 替身默认行为。 */ () => {
    securityMocks.fetchAccounts.mockResolvedValue(securityMocks.accounts);
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(100));
  });
  afterEach(/* 清理渲染与替身。 */ () => {
    cleanup();
    vi.clearAllMocks();
  });

  test('闲气值读取失败时展示“读取失败”而不是 0 分', /* 断言读取失败文案且不显示 0 分。 */ async () => {
    // score 为 null 表示平台闲气值读取失败。
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(null));
    render(<SecurityCenter />);
    await waitFor(/* 等待违规查询完成。 */ () => {
      expect(screen.getByText('闲气值读取失败')).toBeTruthy();
    });
    expect(screen.queryByText('0')).toBeNull();
  });

  test('切换账号后新结果返回前清空上一账号结果', /* 断言切换账号后旧结果被清空。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(95));
    render(<SecurityCenter />);
    // 等待首个账号加载完成，出现闲气值。
    await waitFor(/* 等待闲气值卡片渲染。 */ () => {
      expect(screen.getByText('95')).toBeTruthy();
    });
    // 切换账号：新查询挂起，上一账号结果应被清空。
    securityMocks.fetchSecurityViolations.mockReturnValue(new Promise(/* 挂起新查询保持加载态，观察旧结果是否被清空。 */ () => {}));
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await waitFor(/* 等待旧结果被清空。 */ () => {
      expect(screen.queryByText('95')).toBeNull();
    });
  });

  test('切换账号时忽略被取消的旧请求', /* 断言旧请求的取消错误和过期结果都不影响新结果。 */ async () => {
    // rejectOld 用于在新请求完成后让旧请求按共享请求层的真实行为失败。
    let rejectOld: (reason: Error) => void = () => {};
    securityMocks.fetchSecurityViolations.mockReturnValueOnce(new Promise(/* reject 是旧请求的失败回调。 */ (_resolve, reject) => { rejectOld = reject; }));
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(88));
    render(<SecurityCenter />);
    await waitFor(/* 等待首个账号的请求发出。 */ () => expect(securityMocks.fetchSecurityViolations).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await screen.findByText('88');
    await act(/* 触发旧请求的取消错误。 */ async () => rejectOld(new Error('请求已取消')));
    expect(screen.queryByText('请求已取消')).toBeNull();
    expect(screen.getByText('88')).toBeTruthy();
  });

  test('切换账号后忽略迟到的旧结果', /* 断言旧账号的过期响应不覆盖新账号。 */ async () => {
    // resolveOld 用于在新请求完成后返回旧账号结果。
    let resolveOld: (value: SecurityViolationList) => void = () => {};
    securityMocks.fetchSecurityViolations.mockReturnValueOnce(new Promise(/* resolve 是旧请求的成功回调。 */ resolve => { resolveOld = resolve; }));
    securityMocks.fetchSecurityViolations.mockResolvedValue(emptyViolations(88));
    render(<SecurityCenter />);
    await waitFor(/* 等待首个账号的请求发出。 */ () => expect(securityMocks.fetchSecurityViolations).toHaveBeenCalledTimes(1));
    fireEvent.change(screen.getByLabelText('账号'), { target: { value: 'account-2' } });
    await screen.findByText('88');
    await act(/* 返回旧账号的过期结果。 */ async () => resolveOld(emptyViolations(11)));
    expect(screen.queryByText('11')).toBeNull();
    expect(screen.getByText('88')).toBeTruthy();
  });

  test('翻页失败时清空旧结果并可重试', /* 断言失败后不保留上一页内容，重试沿用当前页码。 */ async () => {
    securityMocks.fetchSecurityViolations.mockResolvedValueOnce({ ...emptyViolations(95), has_next: true });
    securityMocks.fetchSecurityViolations.mockRejectedValueOnce(new Error('安全中心平台请求失败'));
    securityMocks.fetchSecurityViolations.mockResolvedValue({ ...emptyViolations(77), page: 2 });
    render(<SecurityCenter />);
    await screen.findByText('95');
    fireEvent.click(screen.getByRole('button', { name: '下一页' }));
    await screen.findByText('安全中心平台请求失败');
    expect(screen.queryByText('95')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '重试' }));
    await screen.findByText('77');
    expect(screen.queryByText('安全中心平台请求失败')).toBeNull();
    expect(securityMocks.fetchSecurityViolations.mock.lastCall?.[0]).toMatchObject({ page: 2 });
  });

  test('账号列表加载失败时提示错误', /* 断言账号读取失败不发起违规查询。 */ async () => {
    securityMocks.fetchAccounts.mockRejectedValue(new Error('network'));
    render(<SecurityCenter />);
    await screen.findByText('账号列表加载失败');
    expect(securityMocks.fetchSecurityViolations).not.toHaveBeenCalled();
  });

  test('账号被风控时提示处理方式且不提供重试', /* 断言停止类错误不引导用户继续请求。 */ async () => {
    securityMocks.fetchSecurityViolations.mockRejectedValue(Object.assign(new Error('闲鱼要求安全验证'), { code: 'platform_risk_verification' }));
    render(<SecurityCenter />);
    await screen.findByText(/闲鱼要求安全验证.*已暂停/);
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull();
  });
});

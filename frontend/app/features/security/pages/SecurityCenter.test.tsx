// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import React from 'react';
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
});

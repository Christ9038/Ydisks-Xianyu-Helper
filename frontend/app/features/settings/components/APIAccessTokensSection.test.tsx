// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { createAPIAccessToken, listAPIAccessTokens, type APIAccessTokenSummary } from '../api';
import APIAccessTokensSection from './APIAccessTokensSection';

vi.mock(
  '../api',
  // 用可控响应替代签发和列表请求，避免访问真实服务。
  () => ({ createAPIAccessToken: vi.fn(), listAPIAccessTokens: vi.fn() }),
);

afterEach(cleanup);

// verifyWriteLimit 使用 writeLimit 选择固定或不限预算，并验证签发后的列表展示。
async function verifyWriteLimit(writeLimit: number) {
  // token 是签发后刷新列表得到的非敏感摘要，0 表示不限。
  const token: APIAccessTokenSummary = {
    id: 'fixture', name: '运营令牌', prefix: 'ydk_live_fixture', scopes: ['accounts:read'],
    created_at: 1, expires_at: 4_100_000_000, last_used_at: 0, revoked_at: 0, write_limit_per_hour: writeLimit,
  };
  vi.mocked(listAPIAccessTokens)
    .mockResolvedValueOnce({ success: true, data: [] })
    .mockResolvedValueOnce({ success: true, data: [token] });
  vi.mocked(createAPIAccessToken).mockResolvedValueOnce({ success: true, data: token, token: 'fixture-only' });

  render(<APIAccessTokensSection />);
  // limitSelect 是令牌签发时的预算选择框，默认值为每小时 60 次。
  const limitSelect = screen.getByRole<HTMLSelectElement>('combobox', { name: '每小时写操作上限' });
  expect(limitSelect.value).toBe('60');
  if (writeLimit === 0) {
    fireEvent.change(limitSelect, { target: { value: '0' } });
  }
  fireEvent.change(screen.getByRole('textbox', { name: '令牌名称' }), { target: { value: '运营令牌' } });
  fireEvent.click(screen.getByRole('checkbox', { name: /账号列表读取/ }));
  fireEvent.click(screen.getByRole('button', { name: '创建 API 访问令牌' }));

  expect(createAPIAccessToken).toHaveBeenLastCalledWith({
    name: '运营令牌', scopes: ['accounts:read'], expires_in_days: 90,
    ...(writeLimit === 0 ? { unlimited_writes: true } : { write_limit_per_hour: 60 }),
  });
  expect(await screen.findByText(writeLimit === 0 ? '写操作上限：不限' : '写操作上限：每小时 60 次')).toBeTruthy();
}

test.each([60, 0])('签发令牌并显示每小时写操作上限 %i', verifyWriteLimit);

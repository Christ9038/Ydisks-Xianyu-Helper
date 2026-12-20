// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen,waitFor } from '@testing-library/react';
import { afterEach,describe,expect,test,vi } from 'vitest';
import Notifications from './pages/Notifications';

vi.mock('./api', /* 页面只需空列表与空配置。 */ () => ({
  createNotificationChannel: vi.fn(), deleteNotificationChannel: vi.fn(), setChannelAccounts: vi.fn(), getNotificationChannel: vi.fn(),
  testNotificationChannel: vi.fn(), updateNotificationChannel: vi.fn(), updateSystemSettings: vi.fn(),
  getMessageNotifications: vi.fn().mockResolvedValue({ success: true, data: [] }),
  getNotificationAccountOptions: vi.fn().mockResolvedValue([]),
  getNotificationChannels: vi.fn().mockResolvedValue({ success: true, data: [] }),
  getSystemSettings: vi.fn().mockResolvedValue({}),
}));

describe('通知设置缺少条件的提示', /* 验证用户看得见提示。 */ () => {
  afterEach(cleanup);

  test('弹窗内联提示缺项，提示条挂在 body 上', /* 渠道弹窗路径。 */ async () => {
    // view 是渲染结果。
    const view = render(<Notifications isAdmin />);
    fireEvent.click(screen.getByRole('button', { name: /新建渠道/ }));
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect((await screen.findByRole('alert')).textContent).toBe('请填写 Device Key');
    // toast 是页面提示条，不能留在页面容器内。
    const toast = screen.getByRole('status');
    expect(view.container.contains(toast)).toBe(false);
    expect(toast.parentElement).toBe(document.body);
  });

  test('SMTP 只填服务器时在配置区提示', /* 系统 SMTP 路径。 */ async () => {
    render(<Notifications isAdmin />);
    await waitFor(/* 等待配置区出现。 */ () => expect(screen.getByRole('button', { name: /保存 SMTP 配置/ })).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText('smtp.qq.com'), { target: { value: 'smtp.example.com' } });
    fireEvent.click(screen.getByRole('button', { name: /保存 SMTP 配置/ }));
    expect((await screen.findByRole('alert')).textContent).toBe('请填写 发件邮箱、邮箱密码 / 授权码');
  });
});

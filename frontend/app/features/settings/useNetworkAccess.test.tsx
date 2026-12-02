// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

// getMock 与 updateMock 替换局域网访问适配器。
const { getMock, updateMock } = vi.hoisted(/* createMocks 创建读写替身。 */ () => ({ getMock: vi.fn(), updateMock: vi.fn() }));
vi.mock('./api', /* apiModuleFactory 只提供局域网访问读写。 */ () => ({ getNetworkAccess: getMock, updateNetworkAccess: updateMock }));

import { NetworkAccessSection } from './components/NetworkAccessSection';

// desktop 是桌面安装版默认状态。
const desktop = { configurable: true, allowLanAccess: false, listenAddr: '127.0.0.1:59188', restartRequired: false };

// mount 渲染开关并等待首次读取结束。
const mount = async () => {
  // view 是渲染结果。
  let view!: ReturnType<typeof render>;
  await act(/* renderSection 挂载组件。 */ async () => { view = render(<NetworkAccessSection />); });
  return view;
};

describe('NetworkAccessSection', /* 覆盖显示隐藏、保存、失败和取消。 */ () => {
  beforeEach(/* 重置替身。 */ () => { getMock.mockReset(); updateMock.mockReset(); });
  afterEach(/* 卸载组件。 */ () => cleanup());

  test('Docker 等不可配置部署不展示开关', /* 验证隐藏。 */ async () => {
    getMock.mockResolvedValue({ ...desktop, configurable: false, listenAddr: ':59188' });
    // view 是渲染结果。
    const view = await mount();
    expect(view.container.innerHTML).toBe('');
  });

  test('读取失败保持隐藏', /* 验证读取错误。 */ async () => {
    getMock.mockRejectedValue(new Error('x'));
    // view 是渲染结果。
    const view = await mount();
    expect(view.container.innerHTML).toBe('');
  });

  test('开启后提示重启生效', /* 验证保存成功。 */ async () => {
    getMock.mockResolvedValue(desktop);
    updateMock.mockResolvedValue({ ...desktop, allowLanAccess: true, restartRequired: true });
    await mount();
    await act(/* enable 勾选开关。 */ async () => { fireEvent.click(screen.getByRole('checkbox')); });
    expect(updateMock.mock.calls[0][0]).toBe(true);
    expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole('status').textContent).toContain('重启');
  });

  test('保存失败保留原值并提示', /* 验证保存错误。 */ async () => {
    getMock.mockResolvedValue(desktop);
    updateMock.mockRejectedValue(new Error('x'));
    await mount();
    await act(/* enable 勾选开关。 */ async () => { fireEvent.click(screen.getByRole('checkbox')); });
    expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
    expect(screen.getByRole('alert').textContent).toContain('失败');
  });

  test('卸载时取消在途读取，晚到结果不再生效', /* 验证取消。 */ async () => {
    // resolveRead 控制读取返回时机。
    let resolveRead: (value: unknown) => void = /* noop 占位。 */ () => {};
    getMock.mockReturnValue(new Promise(/* hold 保存 resolve。 */ resolve => { resolveRead = resolve; }));
    // view 是渲染结果。
    const view = await mount();
    view.unmount();
    expect(getMock.mock.calls[0][0].signal.aborted).toBe(true);
    await act(/* finish 让读取返回。 */ async () => { resolveRead(desktop); });
    expect(screen.queryByRole('checkbox')).toBeNull();
  });
});

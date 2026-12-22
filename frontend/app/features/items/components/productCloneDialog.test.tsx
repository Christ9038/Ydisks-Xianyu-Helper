// @vitest-environment jsdom
import { fireEvent, render, screen } from '@testing-library/react';
import { expect, test, vi } from 'vitest';
import type { Item } from '../api';
import { ProductCloneDialog } from './productCloneDialog';

/** source 是对话框展示的源商品。 */
const source = { cookie_id: 'account', item_id: 'source', item_title: '模板草稿' } as Item;
/** makeClone 构造对话框所需的最小控制器替身；busy 控制是否提交中。 */
const makeClone = (busy: boolean) => ({ target: source, name: '模板草稿', setName: vi.fn(), busy, error: '', createdId: null, open: vi.fn(), close: vi.fn(), submit: vi.fn(), dismissCreated: vi.fn() });

test('Esc 和点击遮罩关闭对话框，提交中不可关闭', /* 验证键盘与遮罩关闭，以及提交保护。 */ () => {
  /** idle 是空闲状态的控制器。 */
  const idle = makeClone(false);
  /** view 是空闲对话框的渲染句柄，用于结束后卸载。 */
  const view = render(<ProductCloneDialog clone={idle} />);
  fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
  expect(idle.close).toHaveBeenCalledTimes(1);
  fireEvent.mouseDown(document.querySelector('.modal-overlay-centered') as Element);
  expect(idle.close).toHaveBeenCalledTimes(2);
  fireEvent.mouseDown(screen.getByRole('dialog'));
  expect(idle.close).toHaveBeenCalledTimes(2);
  view.unmount();
  /** busy 是提交中的控制器，此时不得关闭以免丢失请求结果。 */
  const busy = makeClone(true);
  /** busyView 是提交中对话框的渲染句柄。 */
  const busyView = render(<ProductCloneDialog clone={busy} />);
  fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
  fireEvent.mouseDown(document.querySelector('.modal-overlay-centered') as Element);
  expect(busy.close).not.toHaveBeenCalled();
  busyView.unmount();
});

test('Tab 在对话框内循环，关闭后焦点回到触发按钮', /* 验证焦点陷阱与焦点恢复。 */ () => {
  /** trigger 是打开对话框前持有焦点的按钮。 */
  const trigger = document.createElement('button');
  document.body.appendChild(trigger);
  trigger.focus();
  /** clone 是空闲控制器。 */
  const clone = makeClone(false);
  /** view 是该用例的渲染句柄，用于重新渲染为关闭态。 */
  const view = render(<ProductCloneDialog clone={clone} />);
  /** save 是最后一个可聚焦控件，Tab 应回到第一个输入框。 */
  const save = screen.getByRole('button', { name: '保存模板' });
  save.focus();
  fireEvent.keyDown(save, { key: 'Tab' });
  expect(document.activeElement).toBe(screen.getByLabelText('模板名称'));
  view.rerender(<ProductCloneDialog clone={{ ...clone, target: null }} />);
  expect(document.activeElement).toBe(trigger);
  trigger.remove();
});

test('焦点落在对话框外（如点击标题后）时 Esc 仍可关闭，Tab 把焦点拉回对话框', /* 验证文档级键盘处理不依赖焦点位于表单内。 */ () => {
  /** clone 是空闲控制器。 */
  const clone = makeClone(false);
  /** view 是渲染句柄，用于结束后卸载监听。 */
  const view = render(<ProductCloneDialog clone={clone} />);
  (document.activeElement as HTMLElement).blur();
  expect(document.activeElement).toBe(document.body);
  fireEvent.keyDown(document.body, { key: 'Tab' });
  expect(document.activeElement).toBe(screen.getByLabelText('模板名称'));
  (document.activeElement as HTMLElement).blur();
  fireEvent.keyDown(document.body, { key: 'Escape' });
  expect(clone.close).toHaveBeenCalledTimes(1);
  view.unmount();
  fireEvent.keyDown(document.body, { key: 'Escape' });
  expect(clone.close).toHaveBeenCalledTimes(1);
});

test('输入法组词期间按 Esc 不关闭对话框', /* 验证取消候选词不会丢失模板名称草稿，组词结束后 Esc 恢复关闭。 */ () => {
  /** clone 是空闲控制器。 */
  const clone = makeClone(false);
  render(<ProductCloneDialog clone={clone} />);
  /** input 是正在组词的模板名称输入框。 */
  const input = screen.getByLabelText('模板名称');
  fireEvent.keyDown(input, { key: 'Escape', isComposing: true });
  fireEvent.keyDown(input, { key: 'Escape', keyCode: 229 });
  expect(clone.close).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: 'Escape' });
  expect(clone.close).toHaveBeenCalledTimes(1);
});

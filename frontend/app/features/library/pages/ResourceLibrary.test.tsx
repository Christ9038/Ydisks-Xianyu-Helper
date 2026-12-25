// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen } from '@testing-library/react';
import { afterEach,expect,test,vi } from 'vitest';
import ResourceLibrary from './ResourceLibrary';

vi.mock('../hooks', /* 用空数据替换资源库读取，避免发起请求。 */ () => ({
  useProductTemplates: /* 返回空模板列表。 */ () => ({ templates: [], loading: false, busy: false, error: '' }),
  useLibraryImages: /* 返回空图片列表。 */ () => ({ images: [], loading: false, busy: false, error: '' }),
  useAutomationOptions: /* 返回空自动化选项。 */ () => ({ accounts: [], cards: [], deliveryTemplates: [], error: '' }),
}));

afterEach(cleanup);

test('网盘助手入口紧跟 Excel 导入，点击打开教程且可关闭', /* 验证入口位置与弹窗开关。 */ () => {
  render(<ResourceLibrary />);
  // entry 是网盘助手导入入口。
  const entry = screen.getByRole('button', { name: '用网盘助手导入' });
  expect(entry.previousElementSibling?.textContent).toBe('从 Excel 导入');
  fireEvent.click(entry);
  expect(screen.getByRole('dialog', { name: 'Ydisks 网盘助手' })).toBeTruthy();
  fireEvent.click(screen.getByLabelText('关闭网盘助手教程'));
  expect(screen.queryByRole('dialog')).toBeNull();
});

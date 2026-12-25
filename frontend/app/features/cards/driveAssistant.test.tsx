// @vitest-environment jsdom
import { act,cleanup,fireEvent,render,renderHook,screen } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { CardCreateDialog } from './components/CardCreateDialog';
import { driveAssistantURL,driveAssistantVideoURL } from '../../../shared/driveAssistant/links';
import { containsDriveLink,useDriveAssistant } from './driveAssistant';

describe('网盘助手引导', /* 链接识别、收起状态与教程弹窗。 */ () => {
  // stored 是内存中的浏览器存储，避免依赖运行环境是否提供 localStorage。
  let stored: Map<string, string>;
  beforeEach(/* 每个用例使用空存储。 */ () => {
    stored = new Map();
    vi.stubGlobal('localStorage', { getItem: /* key 是存储键。 */ (key: string) => stored.get(key) ?? null, setItem: /* key、value 是写入的键值。 */ (key: string, value: string) => { stored.set(key, value); } });
  });
  afterEach(/* 清理渲染与存储替身。 */ () => { cleanup(); vi.unstubAllGlobals(); });

  test('只识别受支持的网盘域名', /* 正反例。 */ () => {
    for (const /* text 是应识别的内容。 */ text of ['https://pan.quark.cn/s/abc', '链接：https://pan.baidu.com/s/1x 提取码 1234', 'yun.baidu.com/s/1', 'HTTPS://PAN.XUNLEI.COM/s/V']) expect(containsDriveLink(text)).toBe(true);
    for (const /* text 是不应识别的内容。 */ text of ['', 'CODE-1', 'https://www.baidu.com/', 'https://pan.quark.cn.evil.com/s/1', 'https://xpan.quark.cn/s/1']) expect(containsDriveLink(text)).toBe(false);
  });

  test('收起状态在下次打开时保留', /* 持久化。 */ () => {
    // first 是首次打开页面的状态。
    const first = renderHook(/* 渲染引导状态。 */ () => useDriveAssistant());
    expect(first.result.current.dismissed).toBe(false);
    act(/* 收起横幅。 */ () => first.result.current.dismiss());
    expect(first.result.current.dismissed).toBe(true);
    first.unmount();
    expect(renderHook(/* 再次打开页面。 */ () => useDriveAssistant()).result.current.dismissed).toBe(true);
  });

  test('浏览器禁用存储时仍可在本次访问内收起', /* 存储异常。 */ () => {
    // denied 模拟浏览器拒绝访问存储。
    const denied = () => { throw new Error('denied'); };
    vi.stubGlobal('localStorage', { getItem: denied, setItem: denied });
    // view 是引导状态。
    const view = renderHook(/* 渲染引导状态。 */ () => useDriveAssistant());
    expect(view.result.current.dismissed).toBe(false);
    act(/* 收起横幅。 */ () => view.result.current.dismiss());
    expect(view.result.current.dismissed).toBe(true);
  });

  test('新增弹窗仅在含网盘链接时提示，关闭教程后草稿仍在', /* 情境提示。 */ () => {
    render(<CardCreateDialog onClose={vi.fn()} onCreated={vi.fn()} />);
    fireEvent.click(screen.getByRole('button', { name: '文本' }));
    // input 是固定文字输入框。
    const input = screen.getByPlaceholderText('请输入每次发货时发送的固定文字') as HTMLTextAreaElement;
    fireEvent.change(input, { target: { value: '感谢购买' } });
    expect(screen.queryByText('查看教程')).toBeNull();
    fireEvent.change(input, { target: { value: 'https://pan.quark.cn/s/abc' } });
    fireEvent.click(screen.getByText('查看教程'));
    // product 是产品页外链。
    const product = screen.getByText('前往网盘助手').closest('a') as HTMLAnchorElement;
    // video 是视频教程外链。
    const video = screen.getByLabelText('在哔哩哔哩观看视频教程') as HTMLAnchorElement;
    expect([product.href, product.target, product.rel]).toEqual([driveAssistantURL, '_blank', 'noopener noreferrer']);
    expect([video.href, video.target, video.rel]).toEqual([driveAssistantVideoURL, '_blank', 'noopener noreferrer']);
    expect(screen.getAllByRole('heading', { level: 4 }).map(/* heading 是一个步骤标题。 */ heading => heading.textContent)).toEqual(['整理分享链接', '配置商品', '自动发货', '发布上架']);
    expect(screen.getByText(/本项目是可与它配合使用的开源第三方组件/)).toBeTruthy();
    fireEvent.click(screen.getByLabelText('关闭网盘助手教程'));
    expect(screen.queryByText('前往网盘助手')).toBeNull();
    expect(input.value).toBe('https://pan.quark.cn/s/abc');
  });
});

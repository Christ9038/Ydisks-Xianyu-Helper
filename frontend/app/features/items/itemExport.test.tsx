// @vitest-environment jsdom
import { act,cleanup,fireEvent,render,renderHook,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { downloadBlob } from '../../../shared/browser/download';
import { exportItems,type ItemExportFile } from './api';
import { ItemExportButton } from './components/ItemExportButton';
import { useItemExport } from './itemExport';

vi.mock('./api', /* itemExportApiMockFactory 提供商品导出的确定性 API 替身。 */ () => ({ exportItems: vi.fn() }));
vi.mock('../../../shared/browser/download', /* downloadMockFactory 拦截浏览器下载。 */ () => ({ downloadBlob: vi.fn() }));

// exportMock 是导出接口替身。
const exportMock = vi.mocked(exportItems);
// downloadMock 是浏览器下载替身。
const downloadMock = vi.mocked(downloadBlob);
// fileFixture 是一份导出文件。
const fileFixture: ItemExportFile = { blob: new Blob(['csv']), filename: '商品列表.csv' };

// deferred 创建可由测试手动完成的 Promise。
const deferred = <T,>() => {
  // resolve 在测试中手动触发。
  let resolve!: (value: T) => void;
  // promise 是挂起的请求。
  const promise = new Promise<T>(/* settle 捕获 Promise 的完成函数。 */ res => { resolve = res; });
  return { promise, resolve };
};

describe('useItemExport', /* 验证导出的成功、失败、重复点击与卸载取消。 */ () => {
  beforeEach(/* 重置替身。 */ () => vi.clearAllMocks());
  afterEach(/* 卸载渲染树。 */ () => cleanup());

  test('成功后触发下载，失败展示原因', /* 验证成功与失败路径。 */ async () => {
    exportMock.mockResolvedValueOnce(fileFixture).mockRejectedValueOnce(new Error('无权限操作该账号')).mockRejectedValueOnce('boom');
    // hook 是被测 Hook。
    const hook = renderHook(/* 渲染导出 Hook。 */ () => useItemExport());
    await act(/* 导出全部账号。 */ async () => hook.result.current.runExport(''));
    expect(exportMock.mock.calls[0][0]).toBe('');
    expect(downloadMock).toHaveBeenCalledWith(fileFixture.blob, '商品列表.csv');
    expect(hook.result.current.exporting).toBe(false);
    await act(/* 导出越权账号。 */ async () => hook.result.current.runExport('other'));
    expect(hook.result.current.error).toBe('无权限操作该账号');
    await act(/* 非 Error 失败使用兜底文案。 */ async () => hook.result.current.runExport('acc'));
    expect(hook.result.current.error).toBe('导出商品失败');
    expect(downloadMock).toHaveBeenCalledTimes(1);
  });

  test('导出中重复点击只请求一次，卸载后不再下载', /* 验证闸门与卸载取消。 */ async () => {
    // pending 是挂起的导出请求。
    const pending = deferred<ItemExportFile>();
    exportMock.mockReturnValueOnce(pending.promise);
    // hook 是被测 Hook。
    const hook = renderHook(/* 渲染导出 Hook。 */ () => useItemExport());
    // inFlight 是卸载前发起的导出。
    let inFlight!: Promise<void>;
    act(/* 连续点击两次。 */ () => { inFlight = hook.result.current.runExport('acc'); void hook.result.current.runExport('acc'); });
    expect(exportMock).toHaveBeenCalledTimes(1);
    expect(hook.result.current.exporting).toBe(true);
    // signal 是传给导出请求的取消信号。
    const signal = exportMock.mock.calls[0][1]?.signal;
    hook.unmount();
    expect(signal?.aborted).toBe(true);
    pending.resolve(fileFixture);
    await inFlight;
    expect(downloadMock).not.toHaveBeenCalled();
  });
});

describe('ItemExportButton', /* 验证按钮透传账号筛选与错误展示。 */ () => {
  beforeEach(/* 重置替身。 */ () => vi.clearAllMocks());
  afterEach(/* 卸载渲染树。 */ () => cleanup());

  test('按当前账号筛选导出并展示失败原因', /* 验证按钮行为。 */ async () => {
    exportMock.mockRejectedValueOnce(new Error('导出商品失败：服务异常'));
    render(<ItemExportButton cookieId="acc-1" />);
    fireEvent.click(screen.getByRole('button', { name: '导出商品' }));
    await waitFor(/* 等待错误提示。 */ () => expect(screen.getByRole('alert').textContent).toContain('服务异常'));
    expect(exportMock.mock.calls[0][0]).toBe('acc-1');
  });
});

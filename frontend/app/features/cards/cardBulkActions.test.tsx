// @vitest-environment jsdom
import { act,cleanup,renderHook } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';

// apiMocks 保存删除与更新接口替身。
const apiMocks = vi.hoisted(/* 创建接口替身。 */ () => ({ deleteCard: vi.fn(), updateCard: vi.fn() }));
vi.mock('./api', /* 提供卡密 API 替身。 */ () => apiMocks);

import type { Card } from './api';
import { summarizeCardBulk,useCardBulkActions } from './cardBulkActions';

// cards 是四个卡密组：两组库存、一组文本、一组已停用。
const cards: Card[] = [
  { id: 1, name: '甲', type: 'data', enabled: true, data_content: 'A\nB' },
  { id: 2, name: '乙', type: 'data', enabled: true, data_content: 'C' },
  { id: 3, name: '丙', type: 'text', enabled: true, text_content: 'T' },
  { id: 4, name: '丁', type: 'text', enabled: false, text_content: 'T' },
];

describe('useCardBulkActions', /* 卡密组多选与批量操作。 */ () => {
  // loadCards 是列表刷新替身。
  const loadCards = vi.fn();
  // confirmMock 控制确认框结果并记录文案。
  let confirmMock: ReturnType<typeof vi.spyOn>;
  beforeEach(/* 重置替身并默认确认。 */ () => {
    vi.clearAllMocks();
    loadCards.mockResolvedValue(undefined);
    apiMocks.deleteCard.mockResolvedValue({ success: true });
    apiMocks.updateCard.mockResolvedValue({ success: true });
    confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true);
  });
  afterEach(/* 清理渲染与替身。 */ () => { cleanup(); vi.restoreAllMocks(); });

  // setup 渲染 Hook；visible 是筛选后可见的卡密组。
  const setup = (visible: Card[] = cards) => renderHook(/* props 是最新列表与可见项。 */ props => useCardBulkActions({ ...props, loadCards }), { initialProps: { cards, filteredCards: visible } });

  test('全选只作用于筛选结果，并统计被隐藏与已消失的选择', /* 选择范围。 */ () => {
    // view 初始只显示前两组。
    const view = setup(cards.slice(0, 2));
    act(/* 勾选被隐藏的第三组后全选可见项。 */ () => { view.result.current.toggle(3); view.result.current.toggleAll(); });
    expect(view.result.current.selectedIds).toEqual([1, 2, 3]);
    expect(view.result.current).toMatchObject({ hiddenCount: 1, allState: 'all' });
    act(/* 取消一项。 */ () => view.result.current.toggle(1));
    expect(view.result.current.allState).toBe('some');
    view.rerender({ cards: cards.slice(0, 2), filteredCards: cards.slice(0, 2) });
    expect(view.result.current.selectedIds).toEqual([2]);
    act(/* 清空选择。 */ () => view.result.current.clear());
    expect(view.result.current.selectedIds).toEqual([]);
  });

  test('批量删除部分失败时保留失败项并只刷新一次', /* 部分失败分支。 */ async () => {
    apiMocks.deleteCard.mockImplementation(/* id 为 2 时模拟被规则引用。 */ async (id: number) => { if (id === 2) throw new Error('仍被 1 条自动化规则引用'); });
    // view 是待操作的 Hook。
    const view = setup();
    act(/* 选择全部。 */ () => view.result.current.toggleAll());
    await act(/* 执行删除。 */ () => view.result.current.removeSelected());
    expect(confirmMock.mock.calls[0][0]).toContain('4 个卡密组');
    expect(confirmMock.mock.calls[0][0]).toContain('3 条未售卡密');
    expect(apiMocks.deleteCard.mock.calls.map(/* call 取卡密组标识。 */ call => call[0])).toEqual([1, 2, 3, 4]);
    expect(view.result.current.selectedIds).toEqual([2]);
    expect(view.result.current.notice).toMatchObject({ tone: 'warn', text: expect.stringContaining('乙：仍被 1 条自动化规则引用') });
    expect(view.result.current.busy).toBe(false);
    expect(loadCards).toHaveBeenCalledTimes(1);
    act(/* 关闭提示。 */ () => view.result.current.dismissNotice());
    expect(view.result.current.notice).toBeNull();
  });

  test('取消确认或没有选择时不发请求', /* 取消分支。 */ async () => {
    confirmMock.mockReturnValue(false);
    // view 是待操作的 Hook。
    const view = setup();
    await act(/* 未选择时删除与启用。 */ async () => { await view.result.current.removeSelected(); await view.result.current.setSelectedEnabled(true); });
    expect(confirmMock).not.toHaveBeenCalled();
    act(/* 选择文本组。 */ () => view.result.current.toggle(3));
    await act(/* 取消确认。 */ () => view.result.current.removeSelected());
    expect(confirmMock.mock.calls[0][0]).not.toContain('未售');
    expect(apiMocks.deleteCard).not.toHaveBeenCalled();
  });

  test('批量停用跳过已停用的组且不提交库存正文', /* 启停分支。 */ async () => {
    // view 是待操作的 Hook。
    const view = setup();
    act(/* 选择甲与丁。 */ () => { view.result.current.toggle(1); view.result.current.toggle(4); });
    await act(/* 停用。 */ () => view.result.current.setSelectedEnabled(false));
    expect(apiMocks.updateCard).toHaveBeenCalledTimes(1);
    expect(apiMocks.updateCard).toHaveBeenCalledWith(1, expect.objectContaining({ enabled: false, data_content: undefined }));
    expect(view.result.current.notice).toEqual({ text: '已停用 1 组。', tone: 'ok' });
    act(/* 只选已停用的组。 */ () => view.result.current.toggle(4));
    expect(view.result.current.notice).toBeNull();
    await act(/* 再次停用。 */ () => view.result.current.setSelectedEnabled(false));
    expect(view.result.current.notice?.text).toBe('所选卡密组均已停用。');
  });

  test('执行中忽略重复提交，卸载后停止剩余请求', /* 重入与卸载。 */ async () => {
    // finish 用于放行第一个删除请求。
    let finish!: () => void;
    apiMocks.deleteCard.mockImplementationOnce(/* 返回未完成的请求。 */ () => new Promise<void>(/* resolve 保留完成回调。 */ resolve => { finish = resolve; }));
    // view 是待操作的 Hook。
    const view = setup();
    act(/* 选择全部。 */ () => view.result.current.toggleAll());
    // pending 是进行中的批次。
    let pending!: Promise<void>;
    act(/* 启动删除。 */ () => { pending = view.result.current.removeSelected(); });
    expect(view.result.current.busy).toBe(true);
    await act(/* 重复提交。 */ async () => { await view.result.current.removeSelected(); });
    expect(confirmMock).toHaveBeenCalledTimes(1);
    view.unmount();
    finish();
    await pending;
    expect(apiMocks.deleteCard).toHaveBeenCalledTimes(1);
    expect(loadCards).not.toHaveBeenCalled();
  });

  test('失败原因最多展示五项', /* 文案截断。 */ () => {
    // failures 是六个失败项。
    const failures = [1, 2, 3, 4, 5, 6].map(/* id 构造失败项。 */ id => ({ id, message: '错' }));
    // notice 是汇总提示。
    const notice = summarizeCardBulk({ succeeded: [], failures }, '删除', /* id 转为名称。 */ id => `组${id}`);
    expect(notice.text).toContain('组5：错…');
    expect(notice.text).not.toContain('组6');
  });
});

// @vitest-environment jsdom
import { act,cleanup,renderHook } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';

// apiMocks 保存批量删除接口替身。
const apiMocks = vi.hoisted(/* 创建接口替身。 */ () => ({ removeCardData: vi.fn() }));
vi.mock('./api', /* 提供卡密 API 替身。 */ () => apiMocks);

import { chunkLines,matchPasted,unsoldRows,useUnsoldSelection } from './unsoldSelection';

describe('未售卡密选择规则', /* 纯函数规则。 */ () => {
  test('重复行标识互不相同，粘贴按次数匹配', /* 多重集匹配。 */ () => {
    // rows 含两条相同卡密。
    const rows = unsoldRows('A\r\nB\n\n A ');
    expect(rows.map(/* row 取标识。 */ row => row.key)).toEqual(['0:A', '0:B', '1:A']);
    expect(matchPasted(rows, 'A\nX\nb')).toEqual({ keys: ['0:A'], missing: 2 });
    expect(matchPasted(rows, 'A\nA\nA')).toEqual({ keys: ['0:A', '1:A'], missing: 1 });
  });

  test('按编码后的字节数分批，超长单条独占一批', /* 分批边界。 */ () => {
    expect(chunkLines([])).toEqual([]);
    expect(chunkLines(['aa', 'bb', 'cc'], 10)).toEqual([['aa', 'bb'], ['cc']]);
    expect(chunkLines(['卡密卡密卡密', 'a'], 10)).toEqual([['卡密卡密卡密'], ['a']]);
  });
});

describe('useUnsoldSelection', /* 多选与删除流程。 */ () => {
  // onBusy、onRemoved、onFailed 是弹窗回调替身。
  const onBusy = vi.fn();
  // onRemoved 接收删除成功提示。
  const onRemoved = vi.fn();
  // onFailed 接收删除失败通知。
  const onFailed = vi.fn();
  // confirmMock 控制确认框结果。
  let confirmMock: ReturnType<typeof vi.spyOn>;
  beforeEach(/* 重置替身并默认确认。 */ () => {
    vi.clearAllMocks();
    apiMocks.removeCardData.mockResolvedValue({ removed: 1, missing: 0 });
    confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true);
  });
  afterEach(/* 清理渲染与替身。 */ () => { cleanup(); vi.restoreAllMocks(); });

  // setup 以指定库存渲染 Hook。
  const setup = (stock: string) => renderHook(/* props 是最新库存。 */ props => useUnsoldSelection({ cardId: 5, dataContent: props.stock, onBusy, onRemoved, onFailed }), { initialProps: { stock } });

  test('全选覆盖超过预览上限的全部搜索结果', /* 205 条全选。 */ async () => {
    // stock 是 205 条错误卡密和一条正常卡密。
    const stock = [...Array.from({ length: 205 }, /* index 是序号。 */ (_, index) => `BAD-${index}`), 'GOOD'].join('\n');
    apiMocks.removeCardData.mockResolvedValue({ removed: 203, missing: 2 });
    // view 是待操作的 Hook。
    const view = setup(stock);
    act(/* 搜索错误卡密。 */ () => view.result.current.setSearch('bad-'));
    act(/* 全选结果。 */ () => view.result.current.toggleAll());
    expect(view.result.current.selected.size).toBe(205);
    await act(/* 删除。 */ () => view.result.current.removeSelected());
    expect(apiMocks.removeCardData.mock.calls[0][0]).toBe(5);
    expect(apiMocks.removeCardData.mock.calls[0][1]).toHaveLength(205);
    expect(apiMocks.removeCardData.mock.calls[0][1]).not.toContain('GOOD');
    expect(onRemoved).toHaveBeenCalledWith('已删除 203 条未售卡密；2 条已不在库存（可能刚被发出）');
    expect(onBusy.mock.calls).toEqual([[true], [false]]);
  });

  test('粘贴匹配后只看已选，库存刷新会剔除已发出的选择', /* 粘贴与刷新。 */ () => {
    // view 是待操作的 Hook。
    const view = setup('A\nB\nC');
    act(/* 粘贴全部不匹配。 */ () => { expect(view.result.current.selectPasted('X')).toEqual({ keys: [], missing: 1 }); });
    expect(view.result.current.onlySelected).toBe(false);
    act(/* 粘贴两条命中。 */ () => { view.result.current.selectPasted('B\nC\nX'); });
    expect(view.result.current.visibleRows.map(/* row 取内容。 */ row => row.content)).toEqual(['B', 'C']);
    view.rerender({ stock: 'A\nC' });
    expect([...view.result.current.selected]).toEqual(['0:C']);
    act(/* 搜索隐藏已选项。 */ () => { view.result.current.setOnlySelected(false); view.result.current.setSearch('a'); });
    expect(view.result.current.hiddenCount).toBe(1);
    act(/* 切换单行。 */ () => view.result.current.toggle('0:A'));
    act(/* 再次切换取消。 */ () => view.result.current.toggle('0:A'));
    expect(view.result.current.selected.size).toBe(1);
    act(/* 清空。 */ () => view.result.current.clear());
    expect(view.result.current.selected.size).toBe(0);
  });

  test('未选择或取消确认不删除，失败时清空选择并要求刷新', /* 取消与失败分支。 */ async () => {
    // view 是待操作的 Hook。
    const view = setup('A\nB');
    await act(/* 未选择时删除。 */ () => view.result.current.removeSelected());
    expect(confirmMock).not.toHaveBeenCalled();
    act(/* 选择一条。 */ () => view.result.current.toggle('0:A'));
    confirmMock.mockReturnValueOnce(false);
    await act(/* 取消确认。 */ () => view.result.current.removeSelected());
    expect(apiMocks.removeCardData).not.toHaveBeenCalled();
    expect(view.result.current.selected.size).toBe(1);
    apiMocks.removeCardData.mockRejectedValueOnce(new Error('网络异常'));
    await act(/* 请求失败。 */ () => view.result.current.removeSelected());
    expect(view.result.current.error).toBe('网络异常');
    expect(view.result.current.selected.size).toBe(0);
    expect(onFailed).toHaveBeenCalledTimes(1);
    expect(onRemoved).not.toHaveBeenCalled();
  });
});

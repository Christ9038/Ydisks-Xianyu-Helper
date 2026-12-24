// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import { ApiError } from '../../../../shared/http/client';
import { applySaleCosts,getCardSaleRecords,previewSaleCosts,recordManualSale,updateSaleCost } from '../api';
import type { Card,SaleCostPreview } from '../models';
import { localDateTimeSeconds,localDaySeconds } from '../saleCorrections';
import { CardStockDialog } from './CardStockDialog';

vi.mock('../api', /* correctionApiMockFactory 提供台账修正的确定性 API 替身，错误识别沿用真实实现。 */ async importOriginal => ({
  isCardNotInStockError: (await importOriginal<typeof import('../api')>()).isCardNotInStockError,
  getCardSaleRecords: vi.fn(), exportCard: vi.fn(), recordManualSale: vi.fn(), updateSaleCost: vi.fn(), previewSaleCosts: vi.fn(), applySaleCosts: vi.fn(),
}));

// listMock 是售出记录查询替身。
const listMock = vi.mocked(getCardSaleRecords);
// recordMock 是补录请求替身。
const recordMock = vi.mocked(recordManualSale);
// costMock 是单条成本修改替身。
const costMock = vi.mocked(updateSaleCost);
// previewMock 是批量预览替身。
const previewMock = vi.mocked(previewSaleCosts);
// applyMock 是批量提交替身。
const applyMock = vi.mocked(applySaleCosts);

// dataCard 是成本为 2.50、有两条库存的卡密组。
const dataCard: Card = { id: 5, name: '批量组', type: 'data', enabled: true, data_content: 'K1\nK2', sold_count: 1, unit_cost: '2.50' };
// previewResult 是命中两条记录的预览。
const previewResult: SaleCostPreview = { records: 2, orders: 1, unitCost: '2.50', oldCost: '0.00', newCost: '5.00', token: 'T' };

// renderDialog 渲染弹窗并返回刷新回调替身。
const renderDialog = (card: Card = dataCard) => {
  // onChanged 是页面刷新回调替身。
  const onChanged = vi.fn();
  render(<CardStockDialog card={card} onChanged={onChanged} onClose={vi.fn()} />);
  return onChanged;
};
// fill 修改指定标签的输入框。
const fill = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
// openBackfill 切到已售页签并打开批量修正表单。
const openBackfill = async () => {
  fireEvent.click(screen.getByRole('tab', { name: /已售/ }));
  fireEvent.click(await screen.findByText('批量修正成本'));
};

describe('售出台账修正', /* 当前回调验证补录、单条改成本与批量修正流程。 */ () => {
  beforeEach(/* 重置替身并提供一条手动补录记录。 */ () => {
    vi.clearAllMocks();
    listMock.mockResolvedValue({ total: 1, totalPages: 1, records: [
      { id: 3, content: 'SOLD', status: 'sold', cardName: '批量组', cookieId: 'a', orderId: 'o1', itemId: '', buyerId: '', soldAtMs: 1000, cost: '1.00', source: 'manual' },
    ] });
  });
  afterEach(/* 卸载弹窗。 */ () => cleanup());

  test('从未售列表标记已售，默认带出卡密与成本，成功后刷新', /* 用例回调：从未售列表标记已售，默认带出卡密与成本，成功后刷新。 */ async () => {
    recordMock.mockResolvedValue(true);
    // onChanged 是刷新回调。
    const onChanged = renderDialog();
    fireEvent.click(screen.getByLabelText('标记已售 K2'));
    expect((screen.getByLabelText('卡密') as HTMLInputElement).value).toBe('K2');
    expect((screen.getByLabelText('卡密') as HTMLInputElement).readOnly).toBe(true);
    fill('订单号', ' o9 ');
    fill('售出时间', '2026-01-02T03:04');
    fireEvent.submit(screen.getByRole('form', { name: '补录已售' }));
    await waitFor(/* 等待成功提示。 */ () => expect(screen.getByText('已标记为已售，并从未售库存移除')).toBeTruthy());
    expect(recordMock).toHaveBeenCalledWith(5, { content: 'K2', orderId: 'o9', soldAt: localDateTimeSeconds('2026-01-02T03:04'), unitCost: '2.50', allowMissingStock: false });
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('form')).toBeNull();
  });

  test('不在库存时要求确认，修改卡密后确认失效，其他失败保留表单', /* 用例回调：不在库存时要求确认，修改卡密后确认失效，其他失败保留表单。 */ async () => {
    recordMock.mockRejectedValue(new ApiError(409, { success: false, code: 'card_not_in_stock', message: '不在当前库存' }));
    // onChanged 在失败期间不得触发。
    const onChanged = renderDialog();
    fireEvent.click(screen.getByRole('tab', { name: /已售/ }));
    fireEvent.click(await screen.findByText('补录已售'));
    fill('卡密', 'OLD');
    fireEvent.submit(screen.getByRole('form'));
    await screen.findByText('确认只补录记录');
    fill('卡密', 'OLD2');
    expect(screen.queryByText('确认只补录记录')).toBeNull();
    fireEvent.submit(screen.getByRole('form'));
    await screen.findByText('确认只补录记录');
    expect(recordMock.mock.calls[1][1].allowMissingStock).toBe(false);
    recordMock.mockRejectedValueOnce(new Error('网络异常'));
    fireEvent.submit(screen.getByRole('form'));
    await screen.findByText('网络异常');
    expect(recordMock.mock.calls[2][1]).toMatchObject({ content: 'OLD2', allowMissingStock: true });
    expect(onChanged).not.toHaveBeenCalled();
    recordMock.mockResolvedValueOnce(false);
    fireEvent.submit(screen.getByRole('form'));
    await screen.findByText('已补录售出记录，库存未变化');
  });

  test('提交期间忽略重复提交，取消关闭表单', /* 用例回调：提交期间忽略重复提交，取消关闭表单。 */ async () => {
    // finish 手动完成挂起的补录。
    let finish!: (removed: boolean) => void;
    recordMock.mockReturnValue(new Promise(/* resolve 是完成函数。 */ resolve => { finish = resolve; }));
    renderDialog();
    fireEvent.click(screen.getByLabelText('标记已售 K1'));
    fireEvent.submit(screen.getByRole('form'));
    fireEvent.submit(screen.getByRole('form'));
    expect(recordMock).toHaveBeenCalledTimes(1);
    finish(true);
    await screen.findByText('已标记为已售，并从未售库存移除');
    fireEvent.click(screen.getByLabelText('标记已售 K1'));
    fireEvent.click(screen.getByText('取消'));
    expect(screen.queryByRole('form')).toBeNull();
  });

  test('单条成本可修改，失败保留输入，取消恢复显示', /* 用例回调：单条成本可修改，失败保留输入，取消恢复显示。 */ async () => {
    // onChanged 是刷新回调。
    const onChanged = renderDialog();
    fireEvent.click(screen.getByRole('tab', { name: /已售/ }));
    fireEvent.click(await screen.findByLabelText('修改订单 o1 记录 3 的成本'));
    expect(screen.getByText('手动补录')).toBeTruthy();
    fill('成本（元）', '9');
    costMock.mockRejectedValueOnce(new Error('成本无效'));
    fireEvent.click(screen.getByText('保存'));
    await screen.findByText('成本无效');
    expect((screen.getByLabelText('成本（元）') as HTMLInputElement).value).toBe('9');
    fireEvent.click(screen.getByText('取消'));
    fireEvent.click(screen.getByLabelText('修改订单 o1 记录 3 的成本'));
    expect(screen.queryByText('成本无效')).toBeNull();
    fill('成本（元）', ' 3 ');
    costMock.mockResolvedValueOnce(undefined);
    fireEvent.click(screen.getByText('保存'));
    await screen.findByText('成本已更新');
    expect(costMock).toHaveBeenLastCalledWith(5, 3, '3');
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(listMock.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  test('写入期间锁定弹窗，失败提示不会丢失', /* 用例回调：保存未完成时不能离开，失败后解锁并展示原因。 */ async () => {
    // fail 手动让挂起的成本保存失败。
    let fail!: (reason: Error) => void;
    costMock.mockReturnValue(new Promise(/* reject 是失败函数。 */ (_, reject) => { fail = reject; }));
    renderDialog();
    fireEvent.click(screen.getByRole('tab', { name: /已售/ }));
    fireEvent.click(await screen.findByLabelText('修改订单 o1 记录 3 的成本'));
    // controls 是写入期间会让成本单元格卸载的操作入口。
    const controls = [screen.getByLabelText('关闭库存记录'), screen.getByRole('tab', { name: /未售/ }), screen.getByText('补录已售'), screen.getByText('批量修正成本')];
    // locked 返回每个入口当前是否处于被禁用的字段集中。
    const locked = () => controls.map(/* control 是一个操作入口。 */ control => control.closest<HTMLFieldSetElement>('fieldset')?.disabled);
    expect(locked()).toEqual([false, false, false, false]);
    fireEvent.click(screen.getByText('保存'));
    expect(locked()).toEqual([true, true, true, true]);
    fail(new Error('保存超时'));
    await screen.findByText('保存超时');
    expect(locked()).toEqual([false, false, false, false]);
  });

  test('单独回车与 BOM 的库存按服务端口径拆行', /* 用例回调：每条卡密各自成行且不含 BOM。 */ () => {
    renderDialog({ ...dataCard, data_content: '\uFEFFB1\rB2\r\nB3\n' });
    expect(screen.getByRole('tab', { name: '未售 3' })).toBeTruthy();
    fireEvent.click(screen.getByLabelText('标记已售 B1'));
    expect((screen.getByLabelText('卡密') as HTMLInputElement).value).toBe('B1');
  });

  test('打开表单后点击页签会关闭表单并显示对应列表', /* 用例回调：两个页签都不会被表单挡住。 */ async () => {
    renderDialog();
    fireEvent.click(screen.getByLabelText('标记已售 K2'));
    fireEvent.click(screen.getByRole('tab', { name: /已售/ }));
    expect(screen.queryByRole('form', { name: '补录已售' })).toBeNull();
    await screen.findByText('SOLD');
    fireEvent.click(screen.getByText('批量修正成本'));
    fireEvent.click(screen.getByRole('tab', { name: /未售/ }));
    expect(screen.queryByRole('form', { name: '批量修正成本' })).toBeNull();
    expect(screen.getByLabelText('标记已售 K2')).toBeTruthy();
  });

  test('批量修正先预览再提交，条件变化后必须重新预览', /* 用例回调：批量修正先预览再提交，条件变化后必须重新预览。 */ async () => {
    previewMock.mockResolvedValue(previewResult);
    applyMock.mockResolvedValue(2);
    renderDialog();
    await openBackfill();
    fill('售出开始日期', '2026-01-01');
    fill('售出结束日期', '2026-01-31');
    fireEvent.click(screen.getByText('预览'));
    await screen.findByText(/将把 2 条记录（1 个订单）的成本设为 ¥2.50/);
    fireEvent.click(screen.getByRole('checkbox'));
    expect(screen.queryByText('确认修正')).toBeNull();
    fireEvent.click(screen.getByText('预览'));
    fireEvent.click(await screen.findByText('确认修正'));
    await screen.findByText('已修正 2 条售出记录的成本');
    expect(applyMock).toHaveBeenCalledWith(5, { soldFrom: localDaySeconds('2026-01-01'), soldBefore: localDaySeconds('2026-02-01'), includeCosted: true, unitCost: '2.50' }, previewResult);
  });

  test('预览失败、空范围与提交冲突都不会留下可提交的旧预览', /* 用例回调：预览失败、空范围与提交冲突都不会留下可提交的旧预览。 */ async () => {
    previewMock.mockRejectedValueOnce(new Error('成本单价无效')).mockResolvedValueOnce({ ...previewResult, records: 0, orders: 0 }).mockResolvedValueOnce(previewResult);
    applyMock.mockRejectedValue(new ApiError(409, { success: false, code: 'sale_cost_changed', message: '请重新预览' }));
    // onChanged 不得触发。
    const onChanged = renderDialog({ ...dataCard, type: 'api' });
    fireEvent.click(await screen.findByText('批量修正成本'));
    expect(screen.queryByText('补录已售')).toBeNull();
    fireEvent.click(screen.getByText('预览'));
    await screen.findByText('成本单价无效');
    fireEvent.click(screen.getByText('预览'));
    await screen.findByText('没有符合条件的售出记录。');
    expect(screen.queryByText('确认修正')).toBeNull();
    fireEvent.click(screen.getByText('预览'));
    fireEvent.click(await screen.findByText('确认修正'));
    await screen.findByText('请重新预览');
    expect(screen.queryByText('确认修正')).toBeNull();
    expect(onChanged).not.toHaveBeenCalled();
  });

  test('过期预览响应不覆盖新条件，卸载时取消预览', /* 用例回调：过期预览响应不覆盖新条件，卸载时取消预览。 */ async () => {
    // finishers 依次保存每次预览的完成函数。
    const finishers: ((value: SaleCostPreview) => void)[] = [];
    previewMock.mockImplementation(/* 每次返回一个挂起的预览。 */ () => new Promise(/* resolve 是完成函数。 */ resolve => { finishers.push(resolve); }));
    renderDialog();
    await openBackfill();
    fireEvent.click(screen.getByText('预览'));
    fill('成本单价', '9');
    fireEvent.click(screen.getByText('预览'));
    finishers[1]({ ...previewResult, records: 7 });
    await screen.findByText(/将把 7 条记录/);
    finishers[0](previewResult);
    await Promise.resolve();
    expect(screen.getByText(/将把 7 条记录/)).toBeTruthy();
    expect(previewMock.mock.calls[0][2]?.signal?.aborted).toBe(true);
    fill('成本单价', '8');
    fireEvent.click(screen.getByText('预览'));
    cleanup();
    expect(previewMock.mock.calls[2][2]?.signal?.aborted).toBe(true);
  });

  test('时间换算按本地时区，空值与非法值表示不限', /* 用例回调：时间换算按本地时区，空值与非法值表示不限。 */ () => {
    expect(localDaySeconds('')).toBe(0);
    expect(localDaySeconds('bad')).toBe(0);
    expect(localDaySeconds('2026-01-31', 1)).toBe(new Date(2026, 1, 1).getTime() / 1000);
    expect(localDateTimeSeconds('')).toBe(0);
    expect(localDateTimeSeconds('bad')).toBe(0);
  });
});

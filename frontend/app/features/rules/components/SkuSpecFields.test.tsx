// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach,describe,expect,test,vi } from 'vitest';
import type { ItemSkuSpec } from '../models';
import { MAX_PREFILL_SKUS,unorderedSpecKey } from '../skuPrefill';
import { emptyVariant } from '../utils';
import { SkuPrefillBar,VariantSpecFields } from './SkuSpecFields';

// skus 是两个平台规格。
const skus: ItemSkuSpec[] = [{ specName: '颜色；尺码', specValue: '红；M', label: '红 / M', priceCents: 990 }, { specName: '颜色；尺码', specValue: '蓝；M', label: '蓝 / M', priceCents: 1200 }];

afterEach(/* 清理渲染树。 */ () => cleanup());

describe('VariantSpecFields', /* 覆盖下拉选择、手动填写和未知规格。 */ () => {
  test('未读取规格时直接手动填写', /* 与原有输入方式一致。 */ () => {
    // update 记录字段更新。
    const update = vi.fn();
    render(<VariantSpecFields index={2} variant={emptyVariant()} skus={[]} updateVariant={update} />);
    expect(screen.queryByLabelText('商品规格')).toBeNull();
    fireEvent.change(screen.getByLabelText('规格名称'), { target: { value: '颜色' } });
    fireEvent.change(screen.getByLabelText('规格值'), { target: { value: '红' } });
    expect(update.mock.calls).toEqual([[2, { spec_name: '颜色' }], [2, { spec_value: '红' }]]);
  });

  test('选择规格同时写入名称和值，并可切换到手动填写', /* 选项含价格。 */ () => {
    // update 记录字段更新。
    const update = vi.fn();
    render(<VariantSpecFields index={0} variant={emptyVariant()} skus={skus} updateVariant={update} />);
    expect(screen.queryByLabelText('规格名称')).toBeNull();
    expect(screen.getByRole('option', { name: '红 / M（¥9.90）' })).toBeTruthy();
    fireEvent.change(screen.getByLabelText('商品规格'), { target: { value: unorderedSpecKey('颜色；尺码', '蓝；M') } });
    expect(update).toHaveBeenCalledWith(0, { spec_name: '颜色；尺码', spec_value: '蓝；M' });
    fireEvent.change(screen.getByLabelText('商品规格'), { target: { value: 'manual' } });
    expect(screen.getByLabelText('规格名称')).toBeTruthy();
    expect(update).toHaveBeenCalledTimes(1);
  });

  test('已知规格正常选中，未知规格保留输入并提示核对', /* 不自动删除。 */ () => {
    // view 用于切换当前行规格。
    const view = render(<VariantSpecFields index={0} variant={{ ...emptyVariant(), spec_name: '颜色;尺码', spec_value: '红;M' }} skus={skus} updateVariant={vi.fn()} />);
    expect((screen.getByLabelText('商品规格') as HTMLSelectElement).value).toBe(unorderedSpecKey('颜色；尺码', '红；M'));
    expect(screen.queryByText(/未找到此规格/)).toBeNull();
    view.rerender(<VariantSpecFields index={0} variant={{ ...emptyVariant(), spec_name: '颜色', spec_value: '绿' }} skus={skus} updateVariant={vi.fn()} />);
    expect(screen.getByText(/未找到此规格/)).toBeTruthy();
    expect((screen.getByLabelText('规格值') as HTMLInputElement).value).toBe('绿');
    view.rerender(<VariantSpecFields index={0} variant={{ ...emptyVariant(), spec_name: '尺码；颜色', spec_value: 'M；红' }} skus={skus} updateVariant={vi.fn()} />);
    expect(screen.queryByText(/未找到此规格/)).toBeNull();
    expect((screen.getByLabelText('商品规格') as HTMLSelectElement).value).toBe(unorderedSpecKey('颜色；尺码', '红；M'));
  });

  test('改选规格时沿用本行已有的维度顺序', /* 避免同一规则混用两种顺序而无法保存。 */ () => {
    // update 记录字段更新。
    const update = vi.fn();
    render(<VariantSpecFields index={0} variant={{ ...emptyVariant(), spec_name: '尺码；颜色', spec_value: 'M；红' }} skus={skus} updateVariant={update} />);
    fireEvent.change(screen.getByLabelText('商品规格'), { target: { value: unorderedSpecKey('颜色；尺码', '蓝；M') } });
    expect(update).toHaveBeenCalledWith(0, { spec_name: '尺码；颜色', spec_value: 'M；蓝' });
  });
});

describe('VariantSpecFields 连续输入', /* 使用真实状态承载当前行。 */ () => {
  // Row 是可编辑的一行规格，初始值不在平台结果里。
  const Row = () => {
    // [variant, setVariant] 是当前行草稿。
    const [variant, setVariant] = useState({ ...emptyVariant(), spec_name: '颜色；尺码', spec_value: '红' });
    return <VariantSpecFields index={0} variant={variant} skus={skus} updateVariant={/* patch 合并到当前行。 */ (_, patch) => setVariant(/* current 是最新行。 */ current => ({ ...current, ...patch }))} />;
  };

  test('输入途中命中已知规格或清空时输入框保留，选中平台规格后收起', /* 防止丢失后续输入。 */ () => {
    render(<Row />);
    // input 是规格值输入框；同一 DOM 节点保留才不会丢失焦点。
    const input = screen.getByLabelText('规格值') as HTMLInputElement;
    fireEvent.change(input, { target: { value: '红；M' } });
    expect(screen.getByLabelText('规格值')).toBe(input);
    fireEvent.change(input, { target: { value: '红；MAX' } });
    expect(input.value).toBe('红；MAX');
    fireEvent.change(input, { target: { value: '' } });
    fireEvent.change(screen.getByLabelText('规格名称'), { target: { value: '' } });
    expect(screen.getByLabelText('规格值')).toBe(input);
    fireEvent.change(screen.getByLabelText('商品规格'), { target: { value: unorderedSpecKey('颜色；尺码', '蓝；M') } });
    expect(screen.queryByLabelText('规格值')).toBeNull();
  });
});

describe('SkuPrefillBar', /* 覆盖四种状态。 */ () => {
  test('按状态显示说明，读取中禁止重复点击', /* 按钮与文案。 */ () => {
    // load 记录点击。
    const load = vi.fn();
    // view 用于切换状态。
    const view = render(<SkuPrefillBar prefill={{ status: 'idle', skus: [], message: '' }} onLoad={load} />);
    fireEvent.click(screen.getByRole('button'));
    expect(load).toHaveBeenCalledTimes(1);
    view.rerender(<SkuPrefillBar prefill={{ status: 'loading', skus: [], message: '' }} onLoad={load} />);
    expect((screen.getByRole('button') as HTMLButtonElement).disabled).toBe(true);
    view.rerender(<SkuPrefillBar prefill={{ status: 'failed', skus: [], message: '登录已失效' }} onLoad={load} />);
    expect(screen.getByRole('status').textContent).toContain('登录已失效');
    view.rerender(<SkuPrefillBar prefill={{ status: 'ready', skus: [...skus, { specName: '', specValue: '', label: '坏', priceCents: 0 }], message: '' }} onLoad={load} />);
    expect(screen.getByRole('status').textContent).toContain('已读取 2 个规格');
    expect(screen.getByRole('status').textContent).toContain('另有 1 个规格无法识别');
    // many 是超过自动展开上限的规格。
    const many = Array.from({ length: MAX_PREFILL_SKUS + 1 }, /* index 生成唯一规格。 */ (_, index) => ({ specName: '颜色', specValue: `v${index}`, label: `v${index}`, priceCents: 1 }));
    view.rerender(<SkuPrefillBar prefill={{ status: 'ready', skus: many, message: '' }} onLoad={load} />);
    expect(screen.getByRole('status').textContent).toContain('未自动添加');
  });
});

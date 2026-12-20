// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { AutomationOptions } from '../hooks';
import type { ProductTemplate } from '../types';
import { TemplateEditorDialog } from './TemplateEditorDialog';

// options 是含两个分组的编辑器可选项，分组不标注账号。
const options: AutomationOptions = {
  cards: [], deliveryTemplates: [], accounts: [{ id: 'a1', label: '店铺1' }, { id: 'a2', label: '店铺2' }],
  itemGroups: [
    { id: 'g1', name: '数码组', enabled: true },
    { id: 'g2', name: '服饰组', enabled: false },
  ],
  itemGroupsLoaded: true,
  error: '',
};

// template 是已绑定数码组的最小有效模板。
const template: ProductTemplate = {
  id: 1, name: '模板', title: '商品', description: '', price: '9.90', originalPrice: '', quantity: 1,
  postageMode: 'free', postage: '', category: { catId: '1', catName: '电子资料', channelCatId: '2', tbCatId: '' },
  imageIds: [1], specs: [], skus: [],
  automation: { paidDelivery: { enabled: false, actions: [] }, reviewGift: { enabled: false, actions: [] }, reviewRequest: { enabled: false, afterShippedHours: 24, message: '', maxAttempts: 1, delaySeconds: 0 } },
  itemGroupId: 'g1', updatedAt: '',
};

describe('TemplateEditorDialog 商品分组', /* 分组下拉只显示全局组名，保存时透传 item_group_id。 */ () => {
  afterEach(cleanup);

  test('显示已绑定分组且不带账号标注，改选后保存透传', /* 初始值、选项文案与保存请求体。 */ async () => {
    // onSave 记录保存请求体。
    const onSave = vi.fn().mockResolvedValue(undefined);
    render(<TemplateEditorDialog template={template} busy={false} options={options} onSave={onSave} onClose={vi.fn()} />);
    // select 是发布后商品分组下拉，当前值应为已绑定的数码组。
    const select = screen.getByLabelText('发布后商品分组') as HTMLSelectElement;
    expect(select.value).toBe('g1');
    expect(screen.getByText('数码组')).toBeTruthy();
    expect(screen.getByText('服饰组')).toBeTruthy();
    expect([...select.options].map(/* option 是分组下拉的一个选项。 */ option => option.textContent)).toEqual(['不分组', '数码组', '服饰组']);
    fireEvent.change(select, { target: { value: 'g2' } });
    fireEvent.click(screen.getByText('保存模板'));
    expect(onSave).toHaveBeenCalledWith(expect.objectContaining({ item_group_id: 'g2' }));
  });

  test('已绑定分组不在可选列表时保留并提示发布会报错', /* 分组被删时不静默清空绑定。 */ () => {
    render(<TemplateEditorDialog template={{ ...template, itemGroupId: 'gone' }} busy={false} options={options} onSave={vi.fn()} onClose={vi.fn()} />);
    // select 是发布后商品分组下拉，应保留失效绑定供用户改选或清除。
    const select = screen.getByLabelText('发布后商品分组') as HTMLSelectElement;
    expect(select.value).toBe('gone');
    expect(screen.getByText(/已绑定的分组（不存在，发布时该行会报错）/)).toBeTruthy();
  });

  test('分组列表未读取到时保留绑定且不判定为不存在', /* 加载中或读取失败的空列表不能当作分组已删除。 */ () => {
    render(<TemplateEditorDialog template={template} busy={false} options={{ ...options, itemGroups: [], itemGroupsLoaded: false }} onSave={vi.fn()} onClose={vi.fn()} />);
    // select 是发布后商品分组下拉，应保留原绑定。
    const select = screen.getByLabelText('发布后商品分组') as HTMLSelectElement;
    expect(select.value).toBe('g1');
    expect(screen.getByText('已绑定的分组（分组列表未读取到）')).toBeTruthy();
    expect(screen.queryByText(/不存在/)).toBeNull();
  });
});

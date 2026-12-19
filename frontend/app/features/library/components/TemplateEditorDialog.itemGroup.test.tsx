// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import type { AutomationOptions } from '../hooks';
import type { ProductTemplate } from '../types';
import { TemplateEditorDialog } from './TemplateEditorDialog';

// options 是含两个账号及其分组的编辑器可选项。
const options: AutomationOptions = {
  cards: [], deliveryTemplates: [], accounts: [{ id: 'a1', label: '店铺1' }, { id: 'a2', label: '店铺2' }],
  itemGroups: [
    { id: 'g1', name: '领克组', cookieId: 'a1', accountLabel: '店铺1', enabled: true },
    { id: 'g2', name: '代部署组', cookieId: 'a2', accountLabel: '店铺2', enabled: false },
  ],
  error: '',
};

// template 是已绑定领克组的最小有效模板。
const template: ProductTemplate = {
  id: 1, name: '模板', title: '商品', description: '', price: '9.90', originalPrice: '', quantity: 1,
  postageMode: 'free', postage: '', category: { catId: '1', catName: '电子资料', channelCatId: '2', tbCatId: '' },
  imageIds: [1], specs: [], skus: [],
  automation: { paidDelivery: { enabled: false, actions: [] }, reviewGift: { enabled: false, actions: [] }, reviewRequest: { enabled: false, afterShippedHours: 24, message: '', maxAttempts: 1, delaySeconds: 0 } },
  itemGroupId: 'g1', updatedAt: '',
};

describe('TemplateEditorDialog 商品分组', /* 分组下拉标注账号，保存时透传 item_group_id。 */ () => {
  afterEach(cleanup);

  test('显示已绑定分组与账号标注，改选后保存透传', /* 初始值、选项标注与保存请求体。 */ async () => {
    // onSave 记录保存请求体。
    const onSave = vi.fn().mockResolvedValue(undefined);
    render(<TemplateEditorDialog template={template} busy={false} options={options} onSave={onSave} onClose={vi.fn()} />);
    // select 是发布后商品分组下拉，当前值应为已绑定的领克组。
    const select = screen.getByLabelText('发布后商品分组') as HTMLSelectElement;
    expect(select.value).toBe('g1');
    expect(screen.getByText('领克组（店铺1）')).toBeTruthy();
    expect(screen.getByText('代部署组（店铺2，已停用）')).toBeTruthy();
    fireEvent.change(select, { target: { value: 'g2' } });
    fireEvent.click(screen.getByText('保存模板'));
    expect(onSave).toHaveBeenCalledWith(expect.objectContaining({ item_group_id: 'g2' }));
  });

  test('已绑定分组不在可选列表时保留并提示发布会报错', /* 分组被删或账号不可用时不静默清空绑定。 */ () => {
    render(<TemplateEditorDialog template={{ ...template, itemGroupId: 'gone' }} busy={false} options={options} onSave={vi.fn()} onClose={vi.fn()} />);
    // select 是发布后商品分组下拉，应保留失效绑定供用户改选或清除。
    const select = screen.getByLabelText('发布后商品分组') as HTMLSelectElement;
    expect(select.value).toBe('gone');
    expect(screen.getByText(/已绑定的分组（不存在或账号不可用/)).toBeTruthy();
  });
});

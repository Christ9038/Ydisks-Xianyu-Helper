// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { listDeliveryTemplates, updateDeliveryTemplate } from '../api';
import type { DeliveryTemplate } from '../types';
import DeliveryTemplates from './DeliveryTemplates';

vi.mock('../api', /* deliveryTemplatesApiMockFactory 提供发货模板页面的列表请求替身。 */ () => ({
  createDeliveryTemplate: vi.fn(),
  deleteDeliveryTemplate: vi.fn(),
  listDeliveryTemplates: vi.fn(),
  updateDeliveryTemplate: vi.fn(),
}));

// listDeliveryTemplatesMock 是模板列表读取接口的可控替身。
const listDeliveryTemplatesMock = vi.mocked(listDeliveryTemplates);

// emptyTemplateFixture 是空模板列表请求返回的稳定测试数据。
const emptyTemplateFixture: DeliveryTemplate[] = [];

describe('DeliveryTemplates 页面组合行为', /* 当前回调验证模板编辑器的打开状态和空白新建流程。 */ () => {
  beforeEach(/* 当前回调重置模板接口替身。 */ () => {
    listDeliveryTemplatesMock.mockResolvedValue(emptyTemplateFixture);
  });

  afterEach(/* 当前回调清理模板页面 DOM 和接口替身。 */ () => {
    cleanup();
    vi.clearAllMocks();
  });

  test('点击新建模板会显示空白编辑器', /* 当前回调验证空白新建草稿不会因为名称为空而被条件渲染隐藏。 */ async () => {
    render(<DeliveryTemplates />);
    await waitFor(/* loadAssertion 等待初始模板列表请求完成后再触发用户操作。 */ () => expect(listDeliveryTemplatesMock).toHaveBeenCalledTimes(1));

    // createButton 是页面标题区域触发新建模板的用户操作入口。
    const createButton = screen.getByRole('button', { name: '新建模板' });
    expect(screen.queryByText('新建发货模板')).toBeNull();
    fireEvent.click(createButton);

    expect(screen.getByRole('dialog')).toBeTruthy();
    expect(screen.getByText('新建发货模板')).toBeTruthy();
    expect(screen.getByPlaceholderText('例如：数字产品发货')).toBeTruthy();
    expect(screen.getByText('内置、卡密、自定义变量均用双大括号')).toBeTruthy();
    expect(screen.getByText('{{buyer_nickname}}')).toBeTruthy();
    expect(screen.getByText('{{custom.<变量名>}}')).toBeTruthy();
    expect(screen.getByText('如何声明和使用')).toBeTruthy();

    // cancelButton 是浮窗底部放弃当前未保存模板草稿的操作入口。
    const cancelButton = screen.getByRole('button', { name: '取消' });
    fireEvent.click(cancelButton);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('列表与编辑器展示批量铺货可引用的模板编号', /* 当前回调验证模板编号在列表卡片和编辑器标题上可见。 */ async () => {
    // templateFixture 是带编号的发货模板，用于核对页面展示的编号与主键一致。
    const templateFixture: DeliveryTemplate[] = [{
      id: 12,
      name: '数字产品发货',
      enabled: true,
      messages: [{ id: 1, sort_order: 1, content: '链接：{{custom.link}}' }],
      keys: [],
      custom_keys: ['link'],
      created_at: '2026-11-30T00:00:00Z',
      updated_at: '2026-11-30T00:00:00Z',
    }];
    listDeliveryTemplatesMock.mockResolvedValue(templateFixture);
    render(<DeliveryTemplates />);
    await waitFor(/* listAssertion 等待模板列表渲染出卡片名称。 */ () => expect(screen.getByText('数字产品发货')).toBeTruthy());

    expect(screen.getByText('T12')).toBeTruthy();

    // editButton 是模板卡片上打开该模板编辑器的用户操作入口。
    const editButton = screen.getByRole('button', { name: '编辑' });
    fireEvent.click(editButton);

    expect(screen.getByText('编辑发货模板 · T12')).toBeTruthy();
  });

  test('保存期间改为编辑另一份模板时，旧保存结果不关闭新编辑器', /* 当前回调验证保存绑定编辑会话。 */ async () => {
    // first、second 是列表中的两份模板。
    const first: DeliveryTemplate = { id: 1, name: '模板一', enabled: true, messages: [{ id: 1, content: 'a' }], keys: [], custom_keys: [] } as never, second: DeliveryTemplate = { ...first, id: 2, name: '模板二' };
    listDeliveryTemplatesMock.mockResolvedValue([first, second]);
    // release 放行第一份模板的保存。
    let release!: () => void;
    vi.mocked(updateDeliveryTemplate).mockReturnValueOnce(new Promise(/* resolve 完成保存。 */ resolve => { release = /* 完成第一份模板保存。 */ () => resolve(first as never); }));
    render(<DeliveryTemplates />);
    await screen.findByText('模板二');
    fireEvent.click(screen.getAllByText('编辑')[0]);
    fireEvent.click(screen.getByRole('button', { name: /保存/ }));
    fireEvent.click(screen.getByLabelText('关闭编辑器'));
    fireEvent.click(screen.getAllByText('编辑')[1]);
    await act(/* 放行旧保存。 */ async () => release());
    expect(screen.getByDisplayValue('模板二')).toBeTruthy();
  });
});

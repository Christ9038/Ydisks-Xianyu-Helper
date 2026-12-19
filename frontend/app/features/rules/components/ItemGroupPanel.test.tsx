// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { ItemGroup } from '../api';
import { createItemGroup, deleteItemGroup, getItemGroups, getItems, updateItemGroup } from '../api';
import ItemGroupPanel from './ItemGroupPanel';

vi.mock('../api', /* itemGroupPanelApiMockFactory 提供商品分组面板的确定性 API 替身，并补齐 agentReply 依赖的全局配置接口。 */ () => ({
  createItemGroup: vi.fn(),
  deleteItemGroup: vi.fn(),
  getItemGroups: vi.fn(),
  getItems: vi.fn(),
  updateItemGroup: vi.fn(),
  getAgentReplySettings: vi.fn(),
  saveAgentReplySettings: vi.fn(),
  testAgentReplyConnection: vi.fn(),
}));

// groupsMock 是分组列表读取的可控替身。
const groupsMock = vi.mocked(getItemGroups);
// itemsMock 是商品候选读取替身，Agent 页不应再调用它。
const itemsMock = vi.mocked(getItems);
// createMock 是新建分组替身，Agent 页不应再调用。
const createMock = vi.mocked(createItemGroup);
// deleteMock 是分组删除接口的可控替身。
const deleteMock = vi.mocked(deleteItemGroup);
// updateMock 是分组 Agent 配置更新接口的可控替身。
const updateMock = vi.mocked(updateItemGroup);

// groupFixture 是已启用、组内有 item-1 的 FastGPT 分组。
const groupFixture: ItemGroup = {
  id: 'g1', name: '数码组', enabled: true, endpoint_url: 'https://agent.example.com/api',
  token_configured: true, request_timeout_seconds: 15, max_session_seconds: 120,
  order_context_enabled: false, protocol: 'fastgpt', model: '', system_prompt: '', items: [{ cookie_id: 'a1', item_id: 'item-1' }],
};

afterEach(/* 当前回调清理商品分组面板测试 DOM。 */ () => cleanup());

describe('ItemGroupPanel', /* 当前回调验证 Agent 页只配置分组调用，不管理分组与成员。 */ () => {
  beforeEach(/* 当前回调重置替身为成功默认值。 */ () => {
    vi.clearAllMocks();
    groupsMock.mockResolvedValue([groupFixture]);
    itemsMock.mockResolvedValue([]);
    createMock.mockResolvedValue(groupFixture);
    updateMock.mockResolvedValue(groupFixture);
    deleteMock.mockResolvedValue(undefined);
  });

  test('列表展示名称、协议、启用状态与商品数，并说明分组与成员在商品页管理', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel />);
    expect(await screen.findByText('数码组')).toBeTruthy();
    expect(groupsMock).toHaveBeenCalledWith(expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(screen.getByText('FastGPT')).toBeTruthy();
    expect(screen.getByText('已启用')).toBeTruthy();
    expect(screen.getByText('1 件商品')).toBeTruthy();
    expect(screen.getByText(/分组与成员在商品页管理，这里只配置每个分组调用的 Agent/)).toBeTruthy();
    expect(screen.getByText(/未分组商品走上方按账号配置的全局 Agent/)).toBeTruthy();
    expect(screen.getByText(/分组禁用或未填地址时，该组商品按未分组处理/)).toBeTruthy();
    // Agent 页不再提供新建分组入口，也不读取商品候选。
    expect(screen.queryByRole('button', { name: /新建分组/ })).toBeNull();
    expect(itemsMock).not.toHaveBeenCalled();
  });

  test('配置 Agent 不渲染商品勾选，保存只更新配置不调用成员接口', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel />);
    await screen.findByText('数码组');
    fireEvent.click(screen.getByRole('button', { name: /配置 Agent/ }));
    expect(screen.getByText('配置分组 Agent')).toBeTruthy();
    expect((screen.getByLabelText('分组名称') as HTMLInputElement).placeholder).toBe('输入分组名称');
    // 编辑器里没有组内商品勾选区与搜索框。
    expect(screen.queryByLabelText('搜索组内商品')).toBeNull();
    expect(screen.queryByText(/组内商品（已选/)).toBeNull();
    expect(screen.queryAllByRole('checkbox').every(/* checkbox 是编辑器中的开关类复选框，不应是商品勾选。 */ checkbox => !(checkbox.getAttribute('aria-label') || '').includes('商品'))).toBe(true);
    fireEvent.change(screen.getByDisplayValue('https://agent.example.com/api'), { target: { value: 'https://new.example.com/v1' } });
    fireEvent.click(screen.getByRole('button', { name: '保存 Agent 配置' }));
    await waitFor(/* 当前回调轮询等待配置保存完成。 */ () => expect(updateMock).toHaveBeenCalledWith('g1', expect.objectContaining({ name: '数码组', endpoint_url: 'https://new.example.com/v1' })));
    expect(createMock).not.toHaveBeenCalled();
    await waitFor(/* 当前回调轮询等待编辑器关闭。 */ () => expect(screen.queryByLabelText('分组名称')).toBeNull());
  });

  test('空状态提示去商品页新建分组并勾选商品', /* 当前回调执行该行为用例。 */ async () => {
    groupsMock.mockResolvedValue([]);
    render(<ItemGroupPanel />);
    expect(await screen.findByText(/请先到商品页新建分组并勾选商品加入，再回来配置该分组的 Agent/)).toBeTruthy();
  });

  test('删除分组先确认，确认后调用删除接口', /* 当前回调执行该行为用例。 */ async () => {
    // confirmMock 是删除确认框的可控替身，默认确认删除。
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true);
    render(<ItemGroupPanel />);
    await screen.findByText('数码组');
    fireEvent.click(screen.getByRole('button', { name: '删除分组 数码组' }));
    await waitFor(/* 当前回调轮询等待删除完成。 */ () => expect(deleteMock).toHaveBeenCalledWith('g1'));
    expect(confirmMock).toHaveBeenCalledWith(expect.stringContaining('组内商品将回到未分组状态'));
    expect(confirmMock).toHaveBeenCalledWith(expect.stringContaining('Agent 配置也会一并删除'));
    confirmMock.mockRestore();
  });

  test('不选账号也直接展示全部分组配置', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel />);
    expect(await screen.findByText('数码组')).toBeTruthy();
    expect(screen.getByText('商品分组 Agent')).toBeTruthy();
    expect(groupsMock).toHaveBeenCalledTimes(1);
  });
});

// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { ItemGroup } from '../api';
import { createItemGroup, deleteItemGroup, getItemGroups, getItems, updateItemGroup, updateItemGroupItems } from '../api';
import ItemGroupPanel from './ItemGroupPanel';

vi.mock('../api', /* itemGroupPanelApiMockFactory 提供商品分组面板的确定性 API 替身，并补齐 agentReply 依赖的全局配置接口。 */ () => ({
  createItemGroup: vi.fn(),
  deleteItemGroup: vi.fn(),
  getItemGroups: vi.fn(),
  getItems: vi.fn(),
  updateItemGroup: vi.fn(),
  updateItemGroupItems: vi.fn(),
  getAgentReplySettings: vi.fn(),
  saveAgentReplySettings: vi.fn(),
  testAgentReplyConnection: vi.fn(),
}));

// groupsMock 是分组列表读取的可控替身。
const groupsMock = vi.mocked(getItemGroups);
// itemsMock 是商品候选读取替身，Agent 页不应再调用它。
const itemsMock = vi.mocked(getItems);
// createMock、updateItemsMock 是新建与成员保存替身，Agent 页不应再调用。
const createMock = vi.mocked(createItemGroup);
// updateItemsMock 是分组商品集合保存接口替身，保存 Agent 配置时不应调用。
const updateItemsMock = vi.mocked(updateItemGroupItems);
// deleteMock 是分组删除接口的可控替身。
const deleteMock = vi.mocked(deleteItemGroup);
// updateMock 是分组 Agent 配置更新接口的可控替身。
const updateMock = vi.mocked(updateItemGroup);

// groupFixture 是已启用、组内有 item-1 的 FastGPT 分组。
const groupFixture: ItemGroup = {
  id: 'g1', name: '领克签到', enabled: true, endpoint_url: 'https://agent.example.com/api',
  token_configured: true, request_timeout_seconds: 15, max_session_seconds: 120,
  order_context_enabled: false, protocol: 'fastgpt', model: '', system_prompt: '', item_ids: ['item-1'],
};

afterEach(/* 当前回调清理商品分组面板测试 DOM。 */ () => cleanup());

describe('ItemGroupPanel', /* 当前回调验证 Agent 页只配置分组调用，不管理分组与成员。 */ () => {
  beforeEach(/* 当前回调重置替身为成功默认值。 */ () => {
    vi.clearAllMocks();
    groupsMock.mockResolvedValue([groupFixture]);
    itemsMock.mockResolvedValue([]);
    createMock.mockResolvedValue(groupFixture);
    updateMock.mockResolvedValue(groupFixture);
    updateItemsMock.mockResolvedValue(undefined);
    deleteMock.mockResolvedValue(undefined);
  });

  test('列表展示名称、协议、启用状态与商品数，并说明分组与成员在商品页管理', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel accountID="a1" />);
    expect(await screen.findByText('领克签到')).toBeTruthy();
    expect(screen.getByText('FastGPT')).toBeTruthy();
    expect(screen.getByText('已启用')).toBeTruthy();
    expect(screen.getByText('1 件商品')).toBeTruthy();
    expect(screen.getByText(/分组与成员在商品页管理，这里只配置每个分组调用的 Agent/)).toBeTruthy();
    expect(screen.getByText(/未分组商品走上方的全局 Agent/)).toBeTruthy();
    expect(screen.getByText(/分组禁用时，该组商品不走 Agent/)).toBeTruthy();
    // Agent 页不再提供新建分组入口，也不读取商品候选。
    expect(screen.queryByRole('button', { name: /新建分组/ })).toBeNull();
    expect(itemsMock).not.toHaveBeenCalled();
  });

  test('配置 Agent 不渲染商品勾选，保存只更新配置不调用成员接口', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel accountID="a1" />);
    await screen.findByText('领克签到');
    fireEvent.click(screen.getByRole('button', { name: /配置 Agent/ }));
    expect(screen.getByText('配置分组 Agent')).toBeTruthy();
    // 编辑器里没有组内商品勾选区与搜索框。
    expect(screen.queryByLabelText('搜索组内商品')).toBeNull();
    expect(screen.queryByText(/组内商品（已选/)).toBeNull();
    expect(screen.queryAllByRole('checkbox').every(/* checkbox 是编辑器中的开关类复选框，不应是商品勾选。 */ checkbox => !(checkbox.getAttribute('aria-label') || '').includes('商品'))).toBe(true);
    fireEvent.change(screen.getByDisplayValue('https://agent.example.com/api'), { target: { value: 'https://new.example.com/v1' } });
    fireEvent.click(screen.getByRole('button', { name: '保存 Agent 配置' }));
    await waitFor(/* 当前回调轮询等待配置保存完成。 */ () => expect(updateMock).toHaveBeenCalledWith('a1', 'g1', expect.objectContaining({ name: '领克签到', endpoint_url: 'https://new.example.com/v1', item_ids: [] })));
    expect(updateItemsMock).not.toHaveBeenCalled();
    expect(createMock).not.toHaveBeenCalled();
    await waitFor(/* 当前回调轮询等待编辑器关闭。 */ () => expect(screen.queryByLabelText('分组名称')).toBeNull());
  });

  test('空状态提示去商品页新建分组并勾选商品', /* 当前回调执行该行为用例。 */ async () => {
    groupsMock.mockResolvedValue([]);
    render(<ItemGroupPanel accountID="a1" />);
    expect(await screen.findByText(/请先到商品页新建分组并勾选商品加入，再回来配置该分组的 Agent/)).toBeTruthy();
  });

  test('删除分组先确认，确认后调用删除接口', /* 当前回调执行该行为用例。 */ async () => {
    // confirmMock 是删除确认框的可控替身，默认确认删除。
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true);
    render(<ItemGroupPanel accountID="a1" />);
    await screen.findByText('领克签到');
    fireEvent.click(screen.getByRole('button', { name: '删除分组 领克签到' }));
    await waitFor(/* 当前回调轮询等待删除完成。 */ () => expect(deleteMock).toHaveBeenCalledWith('a1', 'g1'));
    expect(confirmMock).toHaveBeenCalledWith(expect.stringContaining('组内商品将回到未分组状态'));
    expect(confirmMock).toHaveBeenCalledWith(expect.stringContaining('Agent 配置也会一并删除'));
    confirmMock.mockRestore();
  });

  test('未选择账号时不渲染分组区块', /* 当前回调执行该行为用例。 */ () => {
    // container 是面板渲染根节点，未选择账号时应为空。
    const { container } = render(<ItemGroupPanel accountID="" />);
    expect(container.firstChild).toBeNull();
    expect(groupsMock).not.toHaveBeenCalled();
  });
});

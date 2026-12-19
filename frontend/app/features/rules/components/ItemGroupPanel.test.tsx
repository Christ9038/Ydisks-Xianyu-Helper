// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type { Item, ItemGroup } from '../api';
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

// groupsMock、itemsMock 是分组列表与商品候选读取的可控替身。
const groupsMock = vi.mocked(getItemGroups);
// itemsMock 是商品候选读取接口的可控替身。
const itemsMock = vi.mocked(getItems);
// createMock、updateItemsMock、deleteMock 是面板写操作的可控替身。
const createMock = vi.mocked(createItemGroup);
// updateItemsMock 是分组商品集合保存接口的可控替身。
const updateItemsMock = vi.mocked(updateItemGroupItems);
// deleteMock 是分组删除接口的可控替身。
const deleteMock = vi.mocked(deleteItemGroup);
// updateMock 是分组配置更新接口的可控替身，本文件只重置不直接断言。
const updateMock = vi.mocked(updateItemGroup);

// groupFixture 是已启用、占用 item-1 的 FastGPT 分组。
const groupFixture: ItemGroup = {
  id: 'g1', name: '领克签到', enabled: true, endpoint_url: 'https://agent.example.com/api',
  token_configured: true, request_timeout_seconds: 15, max_session_seconds: 120,
  order_context_enabled: false, protocol: 'fastgpt', model: '', system_prompt: '', item_ids: ['item-1'],
};
// itemsFixture 是账号 a1 的本地商品候选。
const itemsFixture: Item[] = [
  { id: 1, cookie_id: 'a1', item_id: 'item-1', item_title: '月卡' },
  { id: 2, cookie_id: 'a1', item_id: 'item-2', item_title: '年卡' },
];

afterEach(/* 当前回调清理商品分组面板测试 DOM。 */ () => cleanup());

describe('ItemGroupPanel', /* 当前回调验证商品分组面板的列表、编辑、移动提示与删除。 */ () => {
  beforeEach(/* 当前回调重置替身为成功默认值。 */ () => {
    vi.clearAllMocks();
    groupsMock.mockResolvedValue([groupFixture]);
    itemsMock.mockResolvedValue(itemsFixture);
    createMock.mockResolvedValue({ ...groupFixture, id: 'g2', name: '新组' });
    updateMock.mockResolvedValue(groupFixture);
    updateItemsMock.mockResolvedValue(undefined);
    deleteMock.mockResolvedValue(undefined);
  });

  test('列表展示名称、协议、启用状态与商品数，并说明未分组与禁用规则', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel accountID="a1" />);
    expect(await screen.findByText('领克签到')).toBeTruthy();
    expect(screen.getByText('FastGPT')).toBeTruthy();
    expect(screen.getByText('已启用')).toBeTruthy();
    expect(screen.getByText('1 件商品')).toBeTruthy();
    expect(screen.getByText(/未分组商品走上方的全局 Agent/)).toBeTruthy();
    expect(screen.getByText(/分组禁用时，该组商品不走 Agent/)).toBeTruthy();
  });

  test('新建分组勾选已被占用商品时提示移动，保存依次调用配置与商品集合接口', /* 当前回调执行该行为用例。 */ async () => {
    render(<ItemGroupPanel accountID="a1" />);
    await screen.findByText('领克签到');
    fireEvent.click(screen.getByRole('button', { name: /新建分组/ }));
    fireEvent.change(screen.getByLabelText('分组名称'), { target: { value: '新组' } });
    fireEvent.change(screen.getByLabelText('Agent 地址'), { target: { value: 'https://new.example.com/v1' } });
    // itemCheckbox 是已被领克签到组占用的月卡商品勾选框。
    const itemCheckbox = screen.getByRole('checkbox', { name: /月卡/ });
    expect(screen.getByText(/当前在「领克签到」组，保存后将移动到本组/)).toBeTruthy();
    fireEvent.click(itemCheckbox);
    expect(screen.getByText(/以下商品当前属于其他分组，保存后将移动到本组/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '保存分组' }));
    await waitFor(/* 当前回调轮询等待保存完成。 */ () => expect(updateItemsMock).toHaveBeenCalledWith('a1', 'g2', ['item-1']));
    expect(createMock).toHaveBeenCalledWith('a1', expect.objectContaining({ name: '新组', endpoint_url: 'https://new.example.com/v1', item_ids: ['item-1'] }));
    await waitFor(/* 当前回调轮询等待编辑器关闭。 */ () => expect(screen.queryByLabelText('分组名称')).toBeNull());
  });

  test('删除分组先确认，确认后调用删除接口', /* 当前回调执行该行为用例。 */ async () => {
    // confirmMock 是删除确认框的可控替身，默认确认删除。
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true);
    render(<ItemGroupPanel accountID="a1" />);
    await screen.findByText('领克签到');
    fireEvent.click(screen.getByRole('button', { name: '删除分组 领克签到' }));
    await waitFor(/* 当前回调轮询等待删除完成。 */ () => expect(deleteMock).toHaveBeenCalledWith('a1', 'g1'));
    expect(confirmMock).toHaveBeenCalledWith(expect.stringContaining('组内商品将回到未分组状态'));
    confirmMock.mockRestore();
  });

  test('未选择账号时不渲染分组区块', /* 当前回调执行该行为用例。 */ () => {
    // container 是面板渲染根节点，未选择账号时应为空。
    const { container } = render(<ItemGroupPanel accountID="" />);
    expect(container.firstChild).toBeNull();
    expect(groupsMock).not.toHaveBeenCalled();
  });
});

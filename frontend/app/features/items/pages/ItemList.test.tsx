// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen,waitFor } from '@testing-library/react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import type { Item } from '../api';

// itemListMocks 保存商品列表页面使用的 API 和 Hook 替身。
const itemListMocks = vi.hoisted(/* itemListMockFactory 创建列表加载与 AI 配置替身。 */ () => ({
  getAccountDetails: vi.fn(),
  getItemPublishBatches: vi.fn(),
  getItems: vi.fn(),
  getShippingRules: vi.fn(),
  getItemAISettings: vi.fn(),
  updateItemAISettings: vi.fn(),
  getItemGroups: vi.fn(),
  assignItemGroup: vi.fn(),
  createItemGroup: vi.fn(),
  renameItemGroup: vi.fn(),
  deleteItemGroup: vi.fn(),
  assignItemsGroupBatch: vi.fn(),
}));

vi.mock('../api', /* itemListAPIMockFactory 提供页面和真实 AI 弹窗共享的 API 替身。 */ () => ({
  getAccountDetails: itemListMocks.getAccountDetails,
  getItemPublishBatches: itemListMocks.getItemPublishBatches,
  getItems: itemListMocks.getItems,
  getShippingRules: itemListMocks.getShippingRules,
  getItemAISettings: itemListMocks.getItemAISettings,
  updateItemAISettings: itemListMocks.updateItemAISettings,
  getItemGroups: itemListMocks.getItemGroups,
  assignItemGroup: itemListMocks.assignItemGroup,
  createItemGroup: itemListMocks.createItemGroup,
  renameItemGroup: itemListMocks.renameItemGroup,
  deleteItemGroup: itemListMocks.deleteItemGroup,
  assignItemsGroupBatch: itemListMocks.assignItemsGroupBatch,
  itemErrorMessage: /* itemErrorMessageMock 将 Error 转换为用户可见文本。 */ (/* error 是 API 替身抛出的失败原因。 */ error: unknown, fallback: string) => error instanceof Error ? error.message : fallback,
}));

vi.mock('../hooks', /* itemPublishBatchHookMockFactory 提供关闭状态的批量发布流程。 */ () => ({
  useItemPublishBatch: /* itemPublishBatchHookMock 返回页面解构所需的稳定批量状态。 */ () => ({
    showBatchModal: false, batchLoading: false, batchPhase: 'upload', batchFile: null, setBatchFile: vi.fn(), batchImagesZip: null, setBatchImagesZip: vi.fn(),
    batchCategoryKeyword: '', setBatchCategoryKeyword: vi.fn(), batchCategoryLoading: false,
    batchFallbackCategory: { catId: '', catName: '', channelCatId: '', tbCatId: '' }, setBatchFallbackCategory: vi.fn(),
    batchPreview: null, batchDetail: null, recentBatch: null, setRecentBatch: vi.fn(), batchLocations: [], batchLocation: null,
    batchPublishIntervalSeconds: 5, setBatchPublishIntervalSeconds: vi.fn(), setBatchLocations: vi.fn(), setBatchLocation: vi.fn(),
    openBatchModal: vi.fn(), handleRecommendBatchCategory: vi.fn(), openRecentBatchResult: vi.fn(), handlePreviewBatch: vi.fn(), handleStartBatch: vi.fn(),
    handleCancelBatch: vi.fn(), abandonBatchPreview: vi.fn(), closeBatchModal: vi.fn(), handleRetryBatchFailed: vi.fn(),
  }),
}));

vi.mock('../itemActions', /* itemActionsMockFactory 提供关闭状态的商品编辑与发布动作。 */ () => ({
  useItemActions: /* itemActionsHookMock 返回页面解构所需的稳定普通商品状态。 */ () => ({
    loading: false, publishing: false, showEditModal: false, setShowEditModal: vi.fn(), showAddModal: false, setShowAddModal: vi.fn(),
    showPublishModal: false, setShowPublishModal: vi.fn(), locationLoading: false, publishLocations: [], setPublishLocations: vi.fn(),
    publishLocation: null, setPublishLocation: vi.fn(), publishCategoryKeyword: '', setPublishCategoryKeyword: vi.fn(), publishCategoryLoading: false,
    publishCategory: null, setPublishCategory: vi.fn(), selectedItem: null, editForm: {}, setEditForm: vi.fn(), addForm: {}, setAddForm: vi.fn(),
    publishForm: { cookie_id: '', title: '', description: '', price: '', original_price: '', quantity: '1', postage_mode: 'free', postage: '', images: [], specs: [], skuRows: [] },
    setPublishForm: vi.fn(), publishImagePreviews: [], handleSync: vi.fn(), handleEdit: vi.fn(), handleSaveEdit: vi.fn(), handleDelete: vi.fn(),
    handleAddItem: vi.fn(), handlePublishItem: vi.fn(), handleRecommendPublishCategory: vi.fn(), downloadPublishTemplate: vi.fn(), openAddModal: vi.fn(),
    openPublishModal: vi.fn(), locateForPublish: vi.fn(),
  }),
}));

vi.mock('../components/BatchPhaseIndicator', /* batchIndicatorMockFactory 隐藏本用例无关的批量阶段组件。 */ () => ({ BatchPhaseIndicator: /* BatchPhaseIndicatorMock 不渲染批量阶段。 */ () => null }));
vi.mock('../components/ManualLocationPicker', /* locationPickerMockFactory 隐藏本用例无关的地点弹窗。 */ () => ({ ManualLocationPicker: /* ManualLocationPickerMock 不渲染地点弹窗。 */ () => null }));

import ItemList from './ItemList';
import AddToGroupDialog from '../components/AddToGroupDialog';
import ItemGroupToolbar from '../components/ItemGroupToolbar';
import ItemTable from '../components/ItemTable';
import { ItemAISettingsModal } from '../components/ItemAISettingsModal';

// injected 是应用壳按需注入的列表表格与分组界面，测试中直接使用真实组件。
const injected = { itemTable: ItemTable, itemGroupToolbar: ItemGroupToolbar, addToGroupDialog: AddToGroupDialog };

// itemFixture 是列表 DTO 直接提供 AI 摘要状态的商品样本。
const itemFixture: Item = { id: 'item-1', cookie_id: 'account-1', item_id: 'item-1', item_title: '测试商品', item_price: '99', ai_override: 'enabled' };

describe('ItemList 商品级 AI 入口', /* itemListAISuite 验证列表摘要、按需读取和保存后局部更新。 */ () => {
  beforeEach(/* itemListMockReset 恢复商品列表和 AI 配置默认响应。 */ () => {
    vi.clearAllMocks();
    itemListMocks.getAccountDetails.mockResolvedValue([{ id: 'account-1', enabled: true, auto_confirm: false, remark: '测试账号' }]);
    itemListMocks.getItems.mockResolvedValue([itemFixture]);
    itemListMocks.getShippingRules.mockResolvedValue([]);
    itemListMocks.getItemPublishBatches.mockResolvedValue([]);
    itemListMocks.getItemAISettings.mockResolvedValue({ ai_override: 'enabled', item_context: '材质：全新' });
    itemListMocks.updateItemAISettings.mockResolvedValue({ ai_override: 'disabled', item_context: '材质：全新' });
    itemListMocks.getItemGroups.mockResolvedValue([{ id: 'g1', name: '数码组', enabled: true, members: [] }, { id: 'g2', name: '服饰组', enabled: true, members: [{ cookieId: 'account-1', itemId: 'item-1' }] }]);
    itemListMocks.assignItemGroup.mockResolvedValue('g1');
    itemListMocks.createItemGroup.mockResolvedValue({ id: 'g3', name: '新组', enabled: false, members: [] });
    itemListMocks.renameItemGroup.mockResolvedValue(undefined);
    itemListMocks.deleteItemGroup.mockResolvedValue(undefined);
    itemListMocks.assignItemsGroupBatch.mockResolvedValue({ groupId: 'g1', itemCount: 1 });
  });

  afterEach(/* itemListCleanup 清理页面 DOM。 */ () => cleanup());

  test('列表不逐商品读取，点击 Bot 入口后才加载并更新卡片状态', /* lazyItemAISettingsCase 验证按需请求边界。 */ async () => {
    render(<ItemList {...injected} onConfigureDelivery={vi.fn()} itemAISettingsModal={ItemAISettingsModal} />);
    await waitFor(/* listLoadedAssertion 等待列表 DTO 状态展示。 */ () => expect(screen.getByText('已启用')).toBeTruthy());
    expect(itemListMocks.getItemAISettings).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: '配置商品 AI 客服：测试商品' }));
    await waitFor(/* detailRequestAssertion 等待用户点击后发起单商品配置读取。 */ () => expect(itemListMocks.getItemAISettings).toHaveBeenCalledWith('account-1', 'item-1', expect.objectContaining({ signal: expect.any(AbortSignal) })));
    await waitFor(/* contextLoadedAssertion 等待商品专属资料写入弹窗。 */ () => expect(screen.getByDisplayValue('材质：全新')).toBeTruthy());
    fireEvent.click(screen.getByRole('radio', { name: /强制停用/ }));
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(/* cardStateAssertion 等待保存后的列表摘要局部更新。 */ () => expect(screen.getByText('已停用')).toBeTruthy());
    expect(itemListMocks.getItems).toHaveBeenCalledTimes(1);
  });

  test('卡片显示所属分组，改选后按账号调用改组并同步展示', /* itemGroupCase 验证分组加载、改组请求与本地成员同步。 */ async () => {
    render(<ItemList {...injected} onConfigureDelivery={vi.fn()} itemAISettingsModal={ItemAISettingsModal} />);
    // select 是商品卡片的分组下拉，加载后应显示所属的服饰组。
    const select = await screen.findByLabelText('商品分组：测试商品') as HTMLSelectElement;
    await waitFor(/* groupLoadedAssertion 等待分组加载后回填当前值。 */ () => expect(select.value).toBe('g2'));
    expect(itemListMocks.getItemGroups).toHaveBeenCalledWith(expect.objectContaining({ signal: expect.any(AbortSignal) }));
    fireEvent.change(select, { target: { value: 'g1' } });
    await waitFor(/* assignAssertion 等待改组请求发出。 */ () => expect(itemListMocks.assignItemGroup).toHaveBeenCalledWith('account-1', 'item-1', 'g1'));
    await waitFor(/* assignedAssertion 等待本地展示同步为数码组。 */ () => expect(select.value).toBe('g1'));
  });
  test('分组标签筛选商品，勾选后批量加入分组并清空选择', /* groupTabBatchCase 验证标签栏件数、未分组筛选与批量改组。 */ async () => {
    itemListMocks.getItems.mockResolvedValue([
      itemFixture,
      { ...itemFixture, id: 'item-2', item_id: 'item-2', item_title: '未分组商品' },
    ]);
    render(<ItemList {...injected} onConfigureDelivery={vi.fn()} itemAISettingsModal={ItemAISettingsModal} />);
    // ungroupedTab 是未分组标签，件数只算未加入任何分组的商品。
    const ungroupedTab = await screen.findByRole('button', { name: '未分组（1）' });
    expect(screen.getByRole('button', { name: /服饰组（1）/ })).toBeTruthy();
    fireEvent.click(ungroupedTab);
    expect(screen.getByText('未分组商品')).toBeTruthy();
    expect(screen.queryByText('测试商品')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '全部商品（2）' }));
    fireEvent.click(screen.getByLabelText('选择商品：未分组商品'));
    expect(screen.getByText('已选 1 件')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('批量目标分组'), { target: { value: 'g1' } });
    fireEvent.click(screen.getByRole('button', { name: '加入分组' }));
    await waitFor(/* batchAssignAssertion 等待批量改组请求发出。 */ () => expect(itemListMocks.assignItemsGroupBatch).toHaveBeenCalledWith([{ cookieId: 'account-1', itemId: 'item-2' }], 'g1'));
    await waitFor(/* selectionClearedAssertion 等待成功后清空选择。 */ () => expect(screen.queryByText('已选 1 件')).toBeNull());
    // 本地成员同步后数码组标签件数变为 1。
    expect(screen.getByRole('button', { name: /数码组（1）/ })).toBeTruthy();
  });

  test('跨账号勾选可直接批量加入分组，标签通用、不带账号名', /* crossAccountBatchCase 验证批量改组可跨账号。 */ async () => {
    itemListMocks.getAccountDetails.mockResolvedValue([
      { id: 'account-1', enabled: true, auto_confirm: false, remark: '账号一' },
      { id: 'account-2', enabled: true, auto_confirm: false, remark: '账号二' },
    ]);
    itemListMocks.getItems.mockResolvedValue([
      itemFixture,
      { ...itemFixture, id: 'item-9', cookie_id: 'account-2', item_id: 'item-9', item_title: '二号商品' },
    ]);
    itemListMocks.getItemGroups.mockResolvedValue([{ id: 'g1', name: '数码组', enabled: true, members: [] }]);
    render(<ItemList {...injected} onConfigureDelivery={vi.fn()} itemAISettingsModal={ItemAISettingsModal} />);
    await screen.findByText('二号商品');
    // 分组只读一份，标签只显示组名，不带账号昵称。
    expect(itemListMocks.getItemGroups).toHaveBeenCalledTimes(1);
    expect(await screen.findByRole('button', { name: /数码组（0）/ })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /账号二 ·/ })).toBeNull();
    fireEvent.click(screen.getByLabelText('全选当前筛选商品'));
    expect(screen.getByText('已选 2 件')).toBeTruthy();
    // 跨账号不再禁用：目标下拉照常出现，加入分组可点。
    expect(screen.queryByText(/跨多个账号/)).toBeNull();
    fireEvent.change(screen.getByLabelText('批量目标分组'), { target: { value: 'g1' } });
    fireEvent.click(screen.getByRole('button', { name: '加入分组' }));
    await waitFor(/* crossAccountAssignAssertion 等待跨账号批量改组请求发出。 */ () => expect(itemListMocks.assignItemsGroupBatch).toHaveBeenCalledWith(
      [{ cookieId: 'account-1', itemId: 'item-1' }, { cookieId: 'account-2', itemId: 'item-9' }], 'g1',
    ));
    await waitFor(/* crossAccountCountAssertion 等待标签件数更新为跨账号两件。 */ () => expect(screen.getByRole('button', { name: /数码组（2）/ })).toBeTruthy());
  });

  test('新建、重命名、删除分组都在商品页完成并刷新标签', /* groupManageCase 验证标签式分组管理入口。 */ async () => {
    // confirmMock 是删除确认框替身，默认确认。
    const confirmMock = vi.spyOn(window, 'confirm').mockReturnValue(true);
    // baseGroups 是操作前的分组列表。
    const baseGroups = [{ id: 'g1', name: '数码组', enabled: true, members: [] }, { id: 'g2', name: '服饰组', enabled: true, members: [{ cookieId: 'account-1', itemId: 'item-1' }] }];
    itemListMocks.getItemGroups
      .mockResolvedValueOnce(baseGroups)
      .mockResolvedValueOnce([...baseGroups, { id: 'g3', name: '新组', enabled: false, members: [] }])
      .mockResolvedValueOnce([...baseGroups, { id: 'g3', name: '改名组', enabled: false, members: [] }])
      .mockResolvedValueOnce(baseGroups);
    render(<ItemList {...injected} onConfigureDelivery={vi.fn()} itemAISettingsModal={ItemAISettingsModal} />);
    await screen.findByRole('button', { name: /数码组（0）/ });
    fireEvent.click(screen.getByRole('button', { name: /新建分组/ }));
    // 新建只填组名不选账号，占位文案通用，回车直接创建。
    expect(screen.queryByLabelText('新建分组所属账号')).toBeNull();
    expect((screen.getByLabelText('新建分组名称') as HTMLInputElement).placeholder).toBe('输入分组名称');
    fireEvent.change(screen.getByLabelText('新建分组名称'), { target: { value: '新组' } });
    fireEvent.keyDown(screen.getByLabelText('新建分组名称'), { key: 'Enter' });
    await waitFor(/* createGroupAssertion 等待新建分组请求发出。 */ () => expect(itemListMocks.createItemGroup).toHaveBeenCalledWith('新组'));
    // 新建后切到新标签，只显示组名不标注状态，空状态提示添加商品。
    expect(await screen.findByRole('button', { name: /新组（0）/ })).toBeTruthy();
    expect(screen.queryByText(/已停用/)).toBeNull();
    expect(screen.getByText('这个分组还没有商品')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '分组菜单：新组' }));
    fireEvent.click(screen.getByRole('menuitem', { name: /重命名/ }));
    fireEvent.change(screen.getByLabelText('重命名分组名称'), { target: { value: '改名组' } });
    fireEvent.click(screen.getByRole('button', { name: '保存名称' }));
    await waitFor(/* renameGroupAssertion 等待重命名请求发出。 */ () => expect(itemListMocks.renameItemGroup).toHaveBeenCalledWith('g3', '改名组'));
    expect(await screen.findByRole('button', { name: /改名组（0）/ })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '分组菜单：改名组' }));
    fireEvent.click(screen.getByRole('menuitem', { name: /删除分组/ }));
    await waitFor(/* deleteGroupAssertion 等待删除请求发出。 */ () => expect(itemListMocks.deleteItemGroup).toHaveBeenCalledWith('g3'));
    expect(confirmMock).toHaveBeenCalledWith(expect.stringContaining('组内商品将回到未分组状态'));
    await waitFor(/* groupDeletedAssertion 等待删除后标签消失。 */ () => expect(screen.queryByRole('button', { name: /改名组/ })).toBeNull());
    confirmMock.mockRestore();
  });

  test('分组标签下添加商品弹窗搜索勾选后批量加入', /* addToGroupCase 验证添加商品弹窗的搜索、勾选与确定加入。 */ async () => {
    itemListMocks.getAccountDetails.mockResolvedValue([
      { id: 'account-1', enabled: true, auto_confirm: false, remark: '账号一' },
      { id: 'account-2', enabled: true, auto_confirm: false, remark: '账号二' },
    ]);
    itemListMocks.getItems.mockResolvedValue([
      itemFixture,
      { ...itemFixture, id: 'item-2', cookie_id: 'account-2', item_id: 'item-2', item_title: '数码配件', item_image: 'https://example.com/a.jpg' },
      { ...itemFixture, id: 'item-3', item_id: 'item-3', item_title: '其他商品' },
    ]);
    render(<ItemList {...injected} onConfigureDelivery={vi.fn()} itemAISettingsModal={ItemAISettingsModal} />);
    // 切到数码组标签后点添加商品，弹窗列出全部账号尚未在本组的商品。
    fireEvent.click(await screen.findByRole('button', { name: /数码组（0）/ }));
    fireEvent.click(screen.getAllByRole('button', { name: /添加商品/ })[1]);
    expect(await screen.findByText('添加商品到「数码组」')).toBeTruthy();
    expect(screen.getByLabelText('加入分组：数码配件')).toBeTruthy();
    // 搜索只留匹配标题。
    fireEvent.change(screen.getByLabelText('搜索商品'), { target: { value: '配件' } });
    expect(screen.queryByLabelText('加入分组：其他商品')).toBeNull();
    fireEvent.click(screen.getByLabelText('加入分组：数码配件'));
    fireEvent.click(screen.getByRole('button', { name: /确定加入/ }));
    await waitFor(/* addToGroupAssertion 等待批量加入请求发出，商品来自账号二。 */ () => expect(itemListMocks.assignItemsGroupBatch).toHaveBeenCalledWith([{ cookieId: 'account-2', itemId: 'item-2' }], 'g1'));
    // 加入后弹窗关闭，标签件数更新。
    await waitFor(/* addToGroupClosedAssertion 等待弹窗关闭。 */ () => expect(screen.queryByText('添加商品到「数码组」')).toBeNull());
    expect(screen.getByRole('button', { name: /数码组（1）/ })).toBeTruthy();
  });
});

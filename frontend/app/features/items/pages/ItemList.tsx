import { ArrowRight,Bot,Box,CheckCircle2,CircleDashed,Edit,Filter,Link2,LocateFixed,MoreHorizontal,PackagePlus,Plus,RefreshCw,Save,Search,ShoppingBag,Trash2,UploadCloud,User,X } from 'lucide-react';
import React,{ Suspense,useCallback,useEffect,useMemo,useRef,useState } from 'react';
import { createPortal } from 'react-dom';
import type { AccountDetail,Item,ItemAIOverride,ItemAISettings,ItemGroupSummary,PublishLocation,ShippingRule } from '../api';
import {
assignItemGroup,
assignItemsGroupBatch,
createItemGroup,
deleteItemGroup,
getAccountDetails,
getItemGroups,
getItemPublishBatches,
getItems,
getShippingRules,
itemErrorMessage,
renameItemGroup,
} from '../api';
import { applyItemGroupAssignment,applyItemGroupBatchAssignment,itemSelectionKey,matchesItemGroupFilter,selectionAccountId,type ItemGroupTabFilter } from '../itemGroups';
import ItemGroupSelect from '../components/ItemGroupSelect';
import { batchStatusClass,batchStatusText,toBatchFallbackCategory } from '../batchState';
import { BatchPhaseIndicator } from '../components/BatchPhaseIndicator';
import { CategoryCandidatePicker } from '../components/CategoryCandidatePicker';
import ItemTable from '../components/ItemTable';
import { ManualLocationPicker } from '../components/ManualLocationPicker';
import { consumeSelectedFile } from '../../../../shared/browser/fileInput';
import { useItemPublishBatch } from '../hooks';
import { useItemActions } from '../itemActions';
import { matchesRuleCoverageFilter,paginateItems,TRADE_AUTOMATION_TRIGGERS,type RuleCoverageFilter } from '../ruleCoverage';
import type { ItemListProps } from '../types';
import { PageHeader } from '../../../../shared/ui/PageHeader';

// formatItemPrice 将商品价格转换为本地化展示文本。
const formatItemPrice = (price?: string) => {
  // value 值。
  const value = String(price || '').trim();
  if (!value) return '-';
  return /^[¥￥]/.test(value) ? value : `¥${value}`;
};

// ITEM_VIEW_MODE_KEY 是浏览器本地保存商品页视图偏好的存储键，只属于当前浏览器，不写入服务端。
const ITEM_VIEW_MODE_KEY = 'ydisks.items.view_mode';

// ItemViewMode 是商品页的两种展示模式：卡片或列表。
type ItemViewMode = 'card' | 'list';

// readItemViewMode 读取上次选择的视图模式；存储不可用或值非法时回到卡片模式。
const readItemViewMode = (): ItemViewMode => {
  try {
    return window.localStorage.getItem(ITEM_VIEW_MODE_KEY) === 'list' ? 'list' : 'card';
  } catch {
    return 'card';
  }
};

// itemAIStatusText 将商品级 AI 三态转换为卡片中的简短状态文本。
const itemAIStatusText: Record<ItemAIOverride, string> = {
  inherit: '继承账号',
  enabled: '已启用',
  disabled: '已停用',
};

// itemAIStatusClass 将商品级 AI 三态转换为卡片入口的颜色样式。
const itemAIStatusClass: Record<ItemAIOverride, string> = {
  inherit: 'bg-gray-100 text-gray-600 hover:bg-gray-200',
  enabled: 'bg-emerald-50 text-emerald-700 hover:bg-emerald-100',
  disabled: 'bg-red-50 text-red-700 hover:bg-red-100',
};

// ItemList 渲染商品列表组件。
const ItemList: React.FC<ItemListProps> = ({ onConfigureDelivery, publishImagesEditor: ImagesEditor, publishSpecsEditor: SpecsEditor, itemAISettingsModal: ItemAISettingsModal, itemStockModal: ItemStockModal, libraryImagePicker: LibraryPicker, itemExportButton: ItemExportButton }) => {
  // libraryPickerOpen 表示单品发布的图片库选择器是否打开，属于瞬时 UI 状态。
  const [libraryPickerOpen, setLibraryPickerOpen] = useState(false);
  // [items, 解构得到当前 Hook 返回的状态和操作函数。
  const [items, setItems] = useState<Item[]>([]);
  // [shippingRules, 解构得到当前 Hook 返回的状态和操作函数。
  const [shippingRules, setShippingRules] = useState<ShippingRule[]>([]);
  // groupsByAccount 按账号保存商品分组（含成员），商品行只展示所属账号的分组；与商品列表分开加载，失败时不阻断列表。
  const [groupsByAccount, setGroupsByAccount] = useState<Record<string, ItemGroupSummary[]>>({});
  // itemGroupError 是分组加载失败提示；非空时分组列可能不准确，改组前应刷新页面。
  const [itemGroupError, setItemGroupError] = useState('');
  // assigningItemKey 是正在改组的商品键（账号-商品），对应行下拉禁用防重复提交。
  const [assigningItemKey, setAssigningItemKey] = useState('');
  // groupTab 是分组标签栏当前筛选：全部商品、未分组或某账号的一个分组；与账号、规则筛选叠加。
  const [groupTab, setGroupTab] = useState<ItemGroupTabFilter>({ kind: 'all' });
  // selectedItemKeys 是批量勾选的商品键集合（账号-商品），跨筛选保留，批量改组成功后清空。
  const [selectedItemKeys, setSelectedItemKeys] = useState<ReadonlySet<string>>(new Set());
  // batchTargetGroupId 是批量操作条选中的目标分组，空串表示尚未选择。
  const [batchTargetGroupId, setBatchTargetGroupId] = useState('');
  // batchAssigning 表示批量改组请求在途，期间禁用批量操作按钮防重复提交。
  const [batchAssigning, setBatchAssigning] = useState(false);
  // groupFormMode 是分组管理表单状态：空串关闭，create 新建标签，rename 重命名当前分组标签。
  const [groupFormMode, setGroupFormMode] = useState<'' | 'create' | 'rename'>('');
  // groupFormName 是新建或重命名表单中的分组名称草稿。
  const [groupFormName, setGroupFormName] = useState('');
  // groupFormAccountId 是新建分组时选择的所属账号，默认取账号筛选或第一个账号。
  const [groupFormAccountId, setGroupFormAccountId] = useState('');
  // groupActionBusy 表示新建、重命名或删除分组请求在途，期间禁用分组管理按钮。
  const [groupActionBusy, setGroupActionBusy] = useState(false);
  // groupMenuKey 是当前展开改名/删除菜单的分组标签键（账号-分组），空串表示菜单关闭。
  const [groupMenuKey, setGroupMenuKey] = useState('');
  // addToGroupOpen 表示当前分组的「添加商品」弹窗是否打开。
  const [addToGroupOpen, setAddToGroupOpen] = useState(false);
  // addToGroupKeyword 是添加商品弹窗的标题搜索词，只过滤弹窗候选列表。
  const [addToGroupKeyword, setAddToGroupKeyword] = useState('');
  // addToGroupKeys 是添加商品弹窗中勾选的商品标识集合，确定后批量加入当前分组。
  const [addToGroupKeys, setAddToGroupKeys] = useState<ReadonlySet<string>>(new Set());
  // addToGroupBusy 表示添加商品批量归组请求在途，期间禁用弹窗按钮防重复提交。
  const [addToGroupBusy, setAddToGroupBusy] = useState(false);
  // [accounts, 解构得到当前 Hook 返回的状态和操作函数。
  const [accounts, setAccounts] = useState<AccountDetail[]>([]);
  // [selectedAccount, 解构得到当前 Hook 返回的状态和操作函数。
  const [selectedAccount, setSelectedAccount] = useState<string>('');
  // [accountFilter, 解构得到当前 Hook 返回的状态和操作函数。
  const [accountFilter, setAccountFilter] = useState<string>('');
  // ruleFilter 保存用户选择的交易自动化覆盖筛选，空串表示不筛选；可见商品由它与规则列表推导，不存副本。
  const [ruleFilter, setRuleFilter] = useState<RuleCoverageFilter>('');
  // viewMode 是用户选择的商品展示模式，初值读取本地偏好。
  const [viewMode, setViewMode] = useState<ItemViewMode>(readItemViewMode);
  // listPage 是列表模式的请求页码，渲染时会修正到合法范围；筛选变化时回到第一页。
  const [listPage, setListPage] = useState(1);
  // [itemAISettingsTarget, setItemAISettingsTarget] 保存当前打开商品级 AI 配置的商品。
  const [itemAISettingsTarget, setItemAISettingsTarget] = useState<Item | null>(null);
  // [itemStockTarget, setItemStockTarget] 保存当前打开库存调整的商品；只有用户点击才会触发库存读取。
  const [itemStockTarget, setItemStockTarget] = useState<Item | null>(null);
  // itemsRequestGeneration 标识商品列表最新一次读取，旧响应不得覆盖较新的同步或刷新结果。
  const itemsRequestGeneration = useRef(0);
  // shippingRulesRequestGeneration 标识发货规则最新一次读取，旧响应不得覆盖较新的规则配置。
  const shippingRulesRequestGeneration = useRef(0);
  // loadItems 刷新商品列表，供普通操作和批量任务完成后复用。
  const loadItems = useCallback(/* 当前回调封装可复用的交互处理逻辑。 */ async () => {
    // requestGeneration 是本次商品刷新请求的单调递增代次。
    const requestGeneration = ++itemsRequestGeneration.current;
    // itemsList 商品列表列表，负责当前功能中的对应处理。
    const itemsList = await getItems();
    if (requestGeneration === itemsRequestGeneration.current) setItems(itemsList);
  }, []);

  // loadShippingRules 刷新商品关联的自动化规则。
  const loadShippingRules = useCallback(/* 当前回调封装可复用的交互处理逻辑。 */ async () => {
    // requestGeneration 是本次规则刷新请求的单调递增代次。
    const requestGeneration = ++shippingRulesRequestGeneration.current;
    // rules 是当前规则读取返回的非敏感自动化规则集合。
    const rules = await getShippingRules();
    if (requestGeneration === shippingRulesRequestGeneration.current) setShippingRules(rules);
  }, []);

  // batchState 是 ItemList feature 提供的批量铺货状态和动作边界。
  const batchState = useItemPublishBatch({ selectedAccount, loadItems, loadShippingRules });
  // 解构数据 解构得到当前 Hook 返回的状态和操作函数。
  const {
    showBatchModal,
    batchLoading,
    batchPhase,
    batchFile,
    setBatchFile,
    batchImagesZip,
    setBatchImagesZip,
    batchCategoryKeyword,
    setBatchCategoryKeyword,
    batchCategoryLoading,
    batchCategoryCandidates,
    batchFallbackCategory,
    setBatchFallbackCategory,
    batchPreview,
    batchDetail,
    recentBatch,
    setRecentBatch,
    batchLocations,
    batchLocation,
    batchPublishIntervalSeconds,
    setBatchPublishIntervalSeconds,
    setBatchLocations,
    setBatchLocation,
    openBatchModal,
    handleRecommendBatchCategory,
    openRecentBatchResult,
    handlePreviewBatch,
    handleStartBatch,
    handleCancelBatch,
    abandonBatchPreview,
    closeBatchModal,
    handleRetryBatchFailed,
  } = batchState;

  // itemActions 商品 feature 提供普通商品操作、发布表单和定位动作。
  const itemActions = useItemActions({
    selectedAccount,
    setSelectedAccount,
    setItems,
    loadItems,
    loadShippingRules,
    onConfigureDelivery,
    setBatchLocations,
    setBatchLocation,
  });
  // 解构商品动作，保持页面 JSX 只负责布局和表单字段组合。
  const {
    loading,
    publishing,
    showEditModal,
    setShowEditModal,
    showAddModal,
    setShowAddModal,
    showPublishModal,
    setShowPublishModal,
    locationLoading,
    publishLocations,
    setPublishLocations,
    publishLocation,
    setPublishLocation,
    publishCategoryKeyword,
    setPublishCategoryKeyword,
    publishCategoryLoading,
    publishCategoryCandidates,
    publishCategory,
    setPublishCategory,
    selectedItem,
    editForm,
    setEditForm,
    addForm,
    setAddForm,
    publishForm,
    setPublishForm,
    publishImagePreviews,
    handleSync,
    handleEdit,
    handleSaveEdit,
    handleDelete,
    handleAddItem,
    handlePublishItem,
    handleRecommendPublishCategory,
    downloadPublishTemplate,
    openAddModal,
    openPublishModal,
    locateForPublish,
  } = itemActions;

  // ManualLocationTarget 表示手动地点选择完成后要回填的发布流程。
  type ManualLocationTarget = 'publish' | 'batch';
  // manualLocationTarget 保存当前手动地点弹窗服务的发布场景。
  const [manualLocationTarget, setManualLocationTarget] = useState<ManualLocationTarget | null>(null);
  // confirmManualLocation 将用户选中的高德 POI 写回对应发布表单。
  const confirmManualLocation = useCallback(/* confirmManualLocationCallback 将已确认的高德 POI 写入对应发布场景。 */ (location: PublishLocation) => {
    if (manualLocationTarget === 'publish') {
      setPublishLocations([location]);
      setPublishLocation(location);
    } else if (manualLocationTarget === 'batch') {
      setBatchLocations([location]);
      setBatchLocation(location);
    }
    setManualLocationTarget(null);
  }, [manualLocationTarget, setBatchLocation, setBatchLocations, setPublishLocation, setPublishLocations]);

  useEffect(/* 当前回调同步 React 副作用和资源生命周期。 */ () => {
    // controller 取消组件卸载前仍在执行的首屏并行请求。
    const controller = new AbortController();
    // initialItemsGeneration、initialRulesGeneration 分别记录首屏请求对应的列表与规则代次。
    const initialItemsGeneration = ++itemsRequestGeneration.current;
    const initialRulesGeneration = ++shippingRulesRequestGeneration.current;
    // active 标识当前组件实例是否仍接受首屏响应。
    let active = true;
    Promise.all([getAccountDetails({ signal: controller.signal }), getItems(undefined, { signal: controller.signal }), getShippingRules({ signal: controller.signal }), getItemPublishBatches(20, { signal: controller.signal })])
      .then(/* 当前回调处理异步操作结果。 */ ([accountList, itemList, ruleList, batches]) => {
        if (!active || controller.signal.aborted || initialItemsGeneration !== itemsRequestGeneration.current || initialRulesGeneration !== shippingRulesRequestGeneration.current) return;
        setAccounts(accountList);
        setItems(itemList);
        setShippingRules(ruleList);
        // recoverable 可恢复任务。
        const recoverable = batches.find(/* 当前回调处理集合中的单个元素。 */ batch => ['running', 'canceling'].includes(batch.status))
          || batches.find(/* 当前回调处理集合中的单个元素。 */ batch => batch.status !== 'preview');
        setRecentBatch(recoverable || null);
      })
      .catch(/* 当前回调处理异步操作结果。 */ (e) => {
        if (!controller.signal.aborted) console.error('加载商品配置失败:', e);
      });
    return /* 首屏请求清理回调在卸载时取消请求并阻止状态回写。 */ () => {
      active = false;
      controller.abort();
    };
  }, []);

  useEffect(/* 账号列表就绪后并行读取各账号商品分组，卸载或账号变化时取消旧请求。 */ () => {
    if (accounts.length === 0) return undefined;
    // controller 取消过期分组读取，避免旧响应覆盖新账号集合的结果。
    const controller = new AbortController();
    void Promise.all(accounts.map(/* account 是要读取分组的账号。 */ async account => [account.id, await getItemGroups(account.id, { signal: controller.signal })] as const))
      .then(/* entries 是各账号的分组列表，合并为按账号索引的状态。 */ entries => {
        if (controller.signal.aborted) return;
        setGroupsByAccount(Object.fromEntries(entries));
        setItemGroupError('');
      })
      .catch(/* failure 是分组读取失败原因；只提示不阻断商品列表。 */ failure => {
        if (!controller.signal.aborted) setItemGroupError(itemErrorMessage(failure, '读取商品分组失败，分组列可能不准确'));
      });
    return /* 清理时取消未完成的分组读取。 */ () => controller.abort();
  }, [accounts]);

  // handleAssignGroup 把商品移入目标分组（空串为移出），成功后本地同步成员展示，失败提示且不改展示。
  const handleAssignGroup = useCallback(/* assignGroupCallback 执行单商品改组并同步本地分组状态。 */ async (item: Item, groupId: string) => {
    // itemKey 标识正在改组的商品行。
    const itemKey = `${item.cookie_id}-${item.item_id}`;
    setAssigningItemKey(itemKey);
    try {
      await assignItemGroup(item.cookie_id, item.item_id, groupId);
      setGroupsByAccount(/* current 是改组前的各账号分组，只更新该商品所属账号。 */ current => ({
        ...current,
        [item.cookie_id]: applyItemGroupAssignment(current[item.cookie_id] ?? [], item.item_id, groupId),
      }));
    } catch (failure /* failure 是改组失败原因。 */) {
      alert(itemErrorMessage(failure, '改组失败，请重试'));
    } finally {
      setAssigningItemKey(/* current 是当前改组键，只清掉自己这一行。 */ current => current === itemKey ? '' : current);
    }
  }, []);


  // refreshAccountGroups 重新读取单个账号的分组并合并进 groupsByAccount；失败时抛出，由调用方提示且不改展示。
  const refreshAccountGroups = useCallback(/* refreshGroupsCallback 读取指定账号分组并合并状态。 */ async (cookieId: string) => {
    // groups 是服务端最新确认的该账号分组列表。
    const groups = await getItemGroups(cookieId);
    setGroupsByAccount(/* current 是刷新前的各账号分组，只替换该账号一份。 */ current => ({ ...current, [cookieId]: groups }));
  }, []);

  // openCreateGroup 打开新建分组表单，账号默认取当前账号筛选，否则取第一个账号。
  const openCreateGroup = () => {
    setGroupFormAccountId(accountFilter || accounts[0]?.id || '');
    setGroupFormName('');
    setGroupFormMode('create');
  };

  // handleCreateGroup 新建分组标签后刷新该账号分组；成功且标签可见时切到新分组，失败提示且不改展示。
  const handleCreateGroup = async () => {
    // name 是裁剪后的新分组名称，空名称不发请求。
    const name = groupFormName.trim();
    if (!groupFormAccountId) { alert('请先选择分组所属账号'); return; }
    if (!name) { alert('请填写分组名称'); return; }
    setGroupActionBusy(true);
    try {
      // created 是服务端确认的新建分组摘要，用于刷新后切到该标签。
      const created = await createItemGroup(groupFormAccountId, name);
      await refreshAccountGroups(groupFormAccountId);
      setGroupFormMode('');
      if (created.id && (!accountFilter || accountFilter === groupFormAccountId)) {
        setGroupTab({ kind: 'group', cookieId: groupFormAccountId, groupId: created.id });
        setListPage(1);
      }
    } catch (failure /* failure 是新建分组或刷新分组失败原因。 */) {
      alert(itemErrorMessage(failure, '新建分组失败，请重试'));
    } finally {
      setGroupActionBusy(false);
    }
  };

  // openRenameGroup 切到指定分组标签并打开重命名表单预填组名；cookieId、groupId、groupName 标识该分组。
  const openRenameGroup = (cookieId: string, groupId: string, groupName: string) => {
    setGroupTab({ kind: 'group', cookieId, groupId });
    setGroupMenuKey('');
    setGroupFormName(groupName);
    setGroupFormMode('rename');
  };

  // handleRenameGroup 重命名当前选中的分组标签后刷新该账号分组，失败提示且不改展示。
  const handleRenameGroup = async () => {
    if (groupTab.kind !== 'group') return;
    // name 是裁剪后的新名称，空名称不发请求。
    const name = groupFormName.trim();
    if (!name) { alert('请填写分组名称'); return; }
    setGroupActionBusy(true);
    try {
      await renameItemGroup(groupTab.cookieId, groupTab.groupId, name);
      await refreshAccountGroups(groupTab.cookieId);
      setGroupFormMode('');
    } catch (failure /* failure 是重命名或刷新分组失败原因。 */) {
      alert(itemErrorMessage(failure, '重命名分组失败，请重试'));
    } finally {
      setGroupActionBusy(false);
    }
  };

  // handleDeleteGroup 删除指定分组标签：组内商品回未分组；成功后刷新并回到全部商品。
  const handleDeleteGroup = async (cookieId: string, groupId: string, groupName: string) => {
    if (!window.confirm(`确定删除分组“${groupName || '未命名分组'}”吗？组内商品将回到未分组状态。`)) return;
    setGroupActionBusy(true);
    setGroupMenuKey('');
    try {
      await deleteItemGroup(cookieId, groupId);
      await refreshAccountGroups(cookieId);
      setGroupTab({ kind: 'all' });
      setGroupFormMode('');
      setBatchTargetGroupId('');
      setListPage(1);
    } catch (failure /* failure 是删除分组或刷新分组失败原因。 */) {
      alert(itemErrorMessage(failure, '删除分组失败，请重试'));
    } finally {
      setGroupActionBusy(false);
    }
  };

  // toggleItemSelection 勾选或取消勾选一件商品，集合按商品键增删且不改动旧集合。
  const toggleItemSelection = useCallback(/* toggleSelectionCallback 增删批量勾选集合中的商品键。 */ (item: Item, checked: boolean) => {
    setSelectedItemKeys(/* current 是勾选前的商品键集合。 */ current => {
      // next 是增删后的新集合，避免直接修改状态引用。
      const next = new Set(current);
      if (checked) next.add(itemSelectionKey(item)); else next.delete(itemSelectionKey(item));
      return next;
    });
  }, []);

  // toggleSelectItems 全选或取消全选给定商品集合，只增删这批商品键，不影响其他已选商品。
  const toggleSelectItems = useCallback(/* toggleSelectItemsCallback 批量增删勾选集合中的商品键。 */ (targetItems: Item[], checked: boolean) => {
    setSelectedItemKeys(/* current 是全选操作前的商品键集合。 */ current => {
      // next 是增删这批商品键后的新集合。
      const next = new Set(current);
      for (const /* item 是本批全选或取消全选的一件商品。 */ item of targetItems) {
        if (checked) next.add(itemSelectionKey(item)); else next.delete(itemSelectionKey(item));
      }
      return next;
    });
  }, []);

  // handleBatchAssign 把已选商品批量加入目标分组（空串为移出）；成功后本地同步成员并清空选择，失败提示且不改展示。
  const handleBatchAssign = async (targetGroupId: string) => {
    // accountId 是已选商品共同所属账号；跨账号或未选时为空串，不发请求。
    const accountId = selectionAccountId(selectedItems);
    if (!accountId || selectedItems.length === 0 || batchAssigning) return;
    setBatchAssigning(true);
    try {
      await assignItemsGroupBatch(accountId, selectedItems.map(/* item 是本批要改组的一件商品。 */ item => item.item_id), targetGroupId);
      setGroupsByAccount(/* current 是批量改组前的各账号分组，只更新已选商品所属账号。 */ current => ({
        ...current,
        [accountId]: applyItemGroupBatchAssignment(current[accountId] ?? [], selectedItems.map(/* item 是本批已改组的一件商品。 */ item => item.item_id), targetGroupId),
      }));
      setSelectedItemKeys(new Set());
      setBatchTargetGroupId('');
    } catch (failure /* failure 是批量改组失败原因。 */) {
      alert(itemErrorMessage(failure, '批量改组失败，请重试'));
    } finally {
      setBatchAssigning(false);
    }
  };

  // openAddToGroup 打开当前分组的添加商品弹窗，清空搜索与勾选重新选。
  const openAddToGroup = () => {
    setAddToGroupKeyword('');
    setAddToGroupKeys(new Set());
    setAddToGroupOpen(true);
  };

  // toggleAddToGroupItem 勾选或取消勾选添加商品弹窗中的一件商品。
  const toggleAddToGroupItem = (itemId: string, checked: boolean) => {
    setAddToGroupKeys(/* current 是勾选前的商品标识集合。 */ current => {
      // next 是增删后的新集合，避免直接修改状态引用。
      const next = new Set(current);
      if (checked) next.add(itemId); else next.delete(itemId);
      return next;
    });
  };

  // handleAddToGroup 把弹窗勾选的商品批量加入当前分组；成功后本地同步成员并关弹窗，失败提示且保留勾选。
  const handleAddToGroup = async () => {
    if (groupTab.kind !== 'group' || addToGroupKeys.size === 0 || addToGroupBusy) return;
    // itemIds 是本批要加入当前分组的商品标识。
    const itemIds = [...addToGroupKeys];
    setAddToGroupBusy(true);
    try {
      await assignItemsGroupBatch(groupTab.cookieId, itemIds, groupTab.groupId);
      setGroupsByAccount(/* current 是归组前的各账号分组，只更新当前分组所属账号。 */ current => ({
        ...current,
        [groupTab.cookieId]: applyItemGroupBatchAssignment(current[groupTab.cookieId] ?? [], itemIds, groupTab.groupId),
      }));
      setAddToGroupOpen(false);
    } catch (failure /* failure 是批量加入分组失败原因。 */) {
      alert(itemErrorMessage(failure, '加入分组失败，请重试'));
    } finally {
      setAddToGroupBusy(false);
    }
  };

  // rulesForItem 规则列表For商品，负责当前功能中的对应处理。
  const rulesForItem = (item: Item) => shippingRules.filter(/* 当前回调处理集合中的单个元素。 */ rule =>
    rule.cookie_id === item.cookie_id && rule.item_id === item.item_id
  ).length > 0
    ? shippingRules.filter(/* 当前回调处理集合中的单个元素。 */ rule => rule.cookie_id === item.cookie_id && rule.item_id === item.item_id)
    : shippingRules.filter(/* 当前回调处理集合中的单个元素。 */ rule => rule.cookie_id === item.cookie_id && !rule.item_id);

  // accountMap 账号索引。
  const accountMap = useMemo(
    /* 当前回调处理集合中的单个元素。 */ () => new Map(accounts.map(/* 当前回调处理集合中的单个元素。 */ account => [account.id, account])),
    [accounts],
  );
  // accountScopedItems 是只按账号筛选后的商品，分组标签件数以它为口径，不受规则筛选影响。
  const accountScopedItems = useMemo(
    /* 按账号筛选商品，空筛选表示全部账号。 */ () => items.filter(/* item 是待判断所属账号的商品。 */ item => !accountFilter || item.cookie_id === accountFilter),
    [accountFilter, items],
  );
  // visibleItems 是账号、分组标签与交易自动化覆盖三层筛选叠加后的可见商品，卡片与列表共用。
  const visibleItems = useMemo(
    /* 在账号范围内再按分组标签与规则覆盖情况筛选商品。 */ () => accountScopedItems.filter(/* item 是待判断分组与规则覆盖的商品。 */ item => matchesItemGroupFilter(item, groupsByAccount, groupTab) && matchesRuleCoverageFilter(item, ruleFilter, shippingRules)),
    [accountScopedItems, groupsByAccount, groupTab, ruleFilter, shippingRules],
  );
  // groupTabs 是标签栏要展示的分组：有账号筛选时只列该账号分组，否则列全部账号分组并带账号昵称。
  const groupTabs = useMemo(
    /* 按账号范围展开分组标签，保留每组所属账号。 */ () => (accountFilter ? [accountFilter] : accounts.map(/* account 是要展开分组的账号。 */ account => account.id))
      .flatMap(/* cookieId 是展开分组的账号标识。 */ cookieId => (groupsByAccount[cookieId] ?? []).map(/* group 是该账号的一个分组标签。 */ group => ({ cookieId, group }))),
    [accountFilter, accounts, groupsByAccount],
  );
  // countForGroupTab 计算某个分组标签筛选下的商品件数，口径与点击标签后的列表一致（不含规则筛选）。
  const countForGroupTab = (filter: ItemGroupTabFilter) => accountScopedItems.filter(/* item 是待计入标签件数的商品。 */ item => matchesItemGroupFilter(item, groupsByAccount, filter)).length;
  // selectedGroupTab 是当前选中分组标签对应的分组，未选具体分组或分组已被删时为空。
  const selectedGroupTab = groupTab.kind === 'group'
    ? groupTabs.find(/* tab 是标签栏中的一个分组标签。 */ tab => tab.cookieId === groupTab.cookieId && tab.group.id === groupTab.groupId) ?? null
    : null;
  // selectedItems 是勾选集合中仍存在于商品列表的商品，列表刷新后失效的键不计入。
  const selectedItems = useMemo(
    /* 按勾选键从商品列表还原已选商品。 */ () => items.filter(/* item 是待判断是否被勾选的商品。 */ item => selectedItemKeys.has(itemSelectionKey(item))),
    [items, selectedItemKeys],
  );
  // batchAccountId 是已选商品共同所属账号，跨账号或未选时为空串，此时禁用批量加入与移出。
  const batchAccountId = selectionAccountId(selectedItems);
  // batchGroups 是批量目标下拉可选分组，只列已选商品所属账号的分组。
  const batchGroups = batchAccountId ? groupsByAccount[batchAccountId] ?? [] : [];
  // effectiveBatchTargetGroupId 是校验仍属于该账号分组的目标分组，失效时回到未选择。
  const effectiveBatchTargetGroupId = batchGroups.some(/* group 是批量目标候选分组。 */ group => group.id === batchTargetGroupId) ? batchTargetGroupId : '';
  // allVisibleSelected 表示当前筛选出的商品已全部勾选，用于全选框状态。
  const allVisibleSelected = visibleItems.length > 0 && visibleItems.every(/* item 是当前筛选出的一件商品。 */ item => selectedItemKeys.has(itemSelectionKey(item)));
  // addToGroupCandidates 是添加商品弹窗的候选：当前分组所属账号下、尚未在本组的商品，再按搜索词过滤标题。
  const addToGroupCandidates = groupTab.kind === 'group'
    ? items.filter(/* item 是待判断是否可加入当前分组的商品。 */ item => item.cookie_id === groupTab.cookieId
      && !(groupsByAccount[groupTab.cookieId] ?? []).some(/* group 是该账号的一个分组，成员含该商品且为当前组时排除。 */ group => group.id === groupTab.groupId && group.itemIds.includes(item.item_id))
      && (!addToGroupKeyword.trim() || (item.item_title || '').includes(addToGroupKeyword.trim())))
    : [];
  // emptyItemsText 是无可见商品时的提示，按当前筛选层级说明原因。
  const emptyItemsText = ruleFilter ? '没有符合该规则筛选条件的商品' : groupTab.kind === 'ungrouped' ? '暂无未分组商品' : groupTab.kind === 'group' ? '这个分组还没有商品' : accountFilter ? '该账号暂无商品数据' : '暂无商品数据，请选择账号进行同步';
  // pagedItems 是列表模式当前页的分页结果，由可见商品与页码推导。
  const pagedItems = useMemo(/* 按请求页码切分可见商品。 */ () => paginateItems(visibleItems, listPage), [visibleItems, listPage]);
  // changeViewMode 切换展示模式并尽力保存偏好；存储失败不影响本次切换。
  const changeViewMode = (mode: ItemViewMode) => {
    setViewMode(mode);
    try {
      window.localStorage.setItem(ITEM_VIEW_MODE_KEY, mode);
    } catch {
      // 隐私模式禁止写入本地存储时，仅本次页面生命周期使用该模式。
    }
  };
  // accountName 账号名称。
  const accountName = (cookieId: string) => {
    // account 账号。
    const account = accountMap.get(cookieId);
    // name 名称。
    const name = account?.remark || account?.nickname;
    return name ? `${name} · ${cookieId.slice(0, 6)}` : `账号 ${cookieId.slice(0, 8)}`;
  };
  // accountNickname 账号昵称。
  const accountNickname = (cookieId: string) => {
    // account 账号。
    const account = accountMap.get(cookieId);
    return account?.remark || account?.nickname || '未命名账号';
  };

  // handleItemAISettingsSaved 将已保存的覆盖状态同步回列表，避免额外刷新或逐商品请求。
  const handleItemAISettingsSaved = useCallback(/* itemAISettingsSavedCallback 更新当前商品卡片的 AI 状态。 */ (settings: ItemAISettings) => {
    if (!itemAISettingsTarget) return;
    setItems(/* currentItems 是保存前的商品列表快照。 */ currentItems => currentItems.map(/* itemMapper 只更新当前配置商品的列表摘要状态。 */ item => (
      item.cookie_id === itemAISettingsTarget.cookie_id && item.item_id === itemAISettingsTarget.item_id
        ? { ...item, ai_override: settings.ai_override }
        : item
    )));
  }, [itemAISettingsTarget]);

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      <PageHeader title="商品管理" description="监控并管理所有账号下的闲鱼商品。">
        <div className="flex flex-wrap items-end gap-3">
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-sync-account" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">
                同步商品账号
              </label>
              <div className="relative">
                <User className="w-4 h-4 absolute left-4 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
                <select
                  id="item-sync-account"
                  aria-label="选择要同步商品的账号"
                  className="ios-input w-full pl-10 pr-9 py-3 rounded-xl text-sm"
                  value={selectedAccount}
                  onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setSelectedAccount(e.target.value)}
                >
                  <option value="">请选择账号</option>
                  {accounts.map(/* 当前回调处理集合中的单个元素。 */ acc => (
                      <option key={acc.id} value={acc.id}>{accountName(acc.id)}</option>
                  ))}
                </select>
              </div>
            </div>
            <button
                onClick={handleSync}
                disabled={loading || !selectedAccount}
                className="ios-btn-primary flex items-center gap-2 px-6 py-3 rounded-2xl font-bold shadow-lg shadow-blue-200 disabled:opacity-50"
            >
                <RefreshCw className={`w-4 h-4 ${loading ? 'animate-spin' : ''}`} />
                同步商品
            </button>
            <button
              onClick={openAddModal}
              className="px-5 py-3 rounded-2xl font-bold bg-contrast text-on-contrast hover:bg-contrast/90 transition-colors flex items-center gap-2 shadow-lg"
            >
              <Plus className="w-4 h-4" />
              添加商品
            </button>
            <button
              onClick={openPublishModal}
              className="px-5 py-3 rounded-2xl font-bold bg-emerald-500 text-white hover:bg-emerald-600 transition-colors flex items-center gap-2 shadow-lg shadow-emerald-100"
            >
              <PackagePlus className="w-4 h-4" />
              发布商品
            </button>
            <button
              onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void openBatchModal()}
              className="px-5 py-3 rounded-2xl font-bold bg-brand text-white hover:bg-brand-highlight transition-colors flex items-center gap-2 shadow-lg shadow-blue-100"
            >
              <UploadCloud className="w-4 h-4" />
              {recentBatch && ['running', 'canceling'].includes(recentBatch.status) ? '继续批量任务' : '批量铺货'}
            </button>
            {recentBatch && !['running', 'canceling'].includes(recentBatch.status) && (
              <button
                onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void openRecentBatchResult()}
                className="px-4 py-3 rounded-2xl font-bold bg-gray-100 text-gray-700 hover:bg-gray-200 transition-colors"
              >
                最近批次结果
              </button>
            )}
        </div>
      </PageHeader>

      <div className="flex flex-wrap items-end gap-3">
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-account-filter" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">
                商品列表筛选
              </label>
              <div className="relative">
                <Filter className="w-4 h-4 absolute left-4 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
                <select
                  id="item-account-filter"
                  aria-label="按账号筛选商品列表"
                  className="ios-input w-full pl-10 pr-9 py-3 rounded-xl text-sm"
                  value={accountFilter}
                  onChange={/* 切换账号筛选后分组标签回到全部商品，并回到列表第一页。 */ event => { setAccountFilter(event.target.value); setGroupTab({ kind: 'all' }); setGroupFormMode(''); setListPage(1); }}
                >
                  <option value="">全部账号</option>
                  {accounts.map(/* 当前回调处理集合中的单个元素。 */ account => (
                    <option key={account.id} value={account.id}>{accountName(account.id)}</option>
                  ))}
                </select>
              </div>
            </div>
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-rule-filter" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">
                自动化规则筛选
              </label>
              <select
                id="item-rule-filter"
                aria-label="按交易自动化规则筛选商品列表"
                className="ios-input w-full px-4 py-3 rounded-xl text-sm"
                value={ruleFilter}
                onChange={/* event 是规则筛选下拉框的选择事件；切换后回到列表第一页。 */ event => { setRuleFilter(event.target.value as RuleCoverageFilter); setListPage(1); }}
              >
                <option value="">全部商品</option>
                <option value="any">未配置任何交易自动化</option>
                {TRADE_AUTOMATION_TRIGGERS.map(/* entry 是一类可筛选的交易自动化触发器。 */ entry => (
                  <option key={entry.trigger} value={entry.trigger}>未配置{entry.label}</option>
                ))}
              </select>
            </div>
            {/* 导出当前账号筛选下的商品列表（CSV），只读本地数据，不请求平台 */}
            {ItemExportButton && <Suspense fallback={null}><ItemExportButton cookieId={accountFilter} /></Suspense>}
            <div className="flex flex-col gap-1.5">
              <span className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">展示方式</span>
              <div role="group" aria-label="商品展示方式" className="flex rounded-xl bg-gray-100 p-1">
                {(['card', 'list'] as const).map(/* mode 是一种展示模式按钮。 */ mode => (
                  <button key={mode} type="button" aria-pressed={viewMode === mode} onClick={/* 点击切换到该展示模式。 */ () => changeViewMode(mode)}
                    className={`rounded-lg px-4 py-2 text-sm font-bold ${viewMode === mode ? 'bg-white text-gray-900 shadow' : 'text-gray-500'}`}>
                    {mode === 'card' ? '卡片' : '列表'}
                  </button>
                ))}
              </div>
            </div>
      </div>

      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-2" role="group" aria-label="商品分组标签">
          <span className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">商品分组</span>
          <button type="button" aria-pressed={groupTab.kind === 'all'} onClick={/* 点击回到全部商品并回到列表第一页。 */ () => { setGroupTab({ kind: 'all' }); setGroupFormMode(''); setListPage(1); }}
            className={`rounded-full px-3.5 py-1.5 text-xs font-extrabold transition-colors ${groupTab.kind === 'all' ? 'bg-brand text-white' : 'bg-gray-100 text-gray-600 hover:bg-gray-200'}`}>
            全部商品（{countForGroupTab({ kind: 'all' })}）
          </button>
          <button type="button" aria-pressed={groupTab.kind === 'ungrouped'} onClick={/* 点击只看未分组商品并回到列表第一页。 */ () => { setGroupTab({ kind: 'ungrouped' }); setGroupFormMode(''); setListPage(1); }}
            className={`rounded-full px-3.5 py-1.5 text-xs font-extrabold transition-colors ${groupTab.kind === 'ungrouped' ? 'bg-brand text-white' : 'bg-gray-100 text-gray-600 hover:bg-gray-200'}`}>
            未分组（{countForGroupTab({ kind: 'ungrouped' })}）
          </button>
          {groupTabs.map(/* tab 是标签栏中的一个分组标签，含所属账号与分组摘要。 */ tab => {
            // tabFilter 是点击该标签后应用的分组筛选。
            const tabFilter: ItemGroupTabFilter = { kind: 'group', cookieId: tab.cookieId, groupId: tab.group.id };
            // tabSelected 表示该标签是否为当前筛选。
            const tabSelected = groupTab.kind === 'group' && groupTab.cookieId === tab.cookieId && groupTab.groupId === tab.group.id;
            // tabKey 标识该标签的改名/删除菜单开关状态。
            const tabKey = `${tab.cookieId}-${tab.group.id}`;
            return (
              <span key={tabKey} className="relative inline-flex items-center">
                <button type="button" aria-pressed={tabSelected}
                  onClick={/* 点击按该分组筛选商品并回到列表第一页。 */ () => { setGroupTab(tabFilter); setGroupFormMode(''); setGroupMenuKey(''); setListPage(1); }}
                  onContextMenu={/* 右键该标签打开改名/删除菜单，不触发浏览器菜单。 */ event => { event.preventDefault(); setGroupMenuKey(tabKey); }}
                  className={`rounded-full py-1.5 pl-3.5 pr-7 text-xs font-extrabold transition-colors ${tabSelected ? 'bg-brand text-white' : 'bg-gray-100 text-gray-600 hover:bg-gray-200'}`}>
                  {tab.group.name || '未命名分组'}（{countForGroupTab(tabFilter)}）
                </button>
                <button type="button" aria-label={`分组菜单：${tab.group.name || '未命名分组'}`} aria-haspopup="menu" aria-expanded={groupMenuKey === tabKey}
                  onClick={/* 点击展开或收起该分组的改名/删除菜单。 */ () => setGroupMenuKey(groupMenuKey === tabKey ? '' : tabKey)}
                  className={`absolute right-1 rounded-full p-0.5 ${tabSelected ? 'text-white/80 hover:text-white' : 'text-gray-400 hover:text-gray-600'}`}>
                  <MoreHorizontal className="h-3.5 w-3.5" />
                </button>
                {groupMenuKey === tabKey && (
                  <span role="menu" className="absolute left-0 top-full z-20 mt-1 w-32 rounded-xl bg-white py-1 shadow-lg ring-1 ring-gray-200">
                    <button type="button" role="menuitem" disabled={groupActionBusy}
                      onClick={/* 点击打开该分组的重命名表单。 */ () => openRenameGroup(tab.cookieId, tab.group.id, tab.group.name)}
                      className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-xs font-bold text-gray-700 hover:bg-gray-50 disabled:opacity-50">
                      <Edit className="h-3.5 w-3.5" />重命名
                    </button>
                    <button type="button" role="menuitem" disabled={groupActionBusy}
                      onClick={/* 点击确认后删除该分组，组内商品回未分组。 */ () => void handleDeleteGroup(tab.cookieId, tab.group.id, tab.group.name)}
                      className="flex w-full items-center gap-1.5 px-3 py-2 text-left text-xs font-bold text-red-600 hover:bg-red-50 disabled:opacity-50">
                      <Trash2 className="h-3.5 w-3.5" />删除分组
                    </button>
                  </span>
                )}
              </span>
            );
          })}
          <button type="button" disabled={accounts.length === 0 || groupActionBusy} onClick={openCreateGroup}
            className="inline-flex items-center gap-1 rounded-full bg-gray-100 px-3.5 py-1.5 text-xs font-extrabold text-gray-700 transition-colors hover:bg-gray-200 disabled:opacity-50">
            <Plus className="h-3.5 w-3.5" />新建分组
          </button>
          {selectedGroupTab && (
            <button type="button" onClick={openAddToGroup}
              className="inline-flex items-center gap-1 rounded-full bg-brand px-3.5 py-1.5 text-xs font-extrabold text-white transition-colors hover:bg-brand-highlight">
              <Plus className="h-3.5 w-3.5" />添加商品
            </button>
          )}
        </div>

        {groupFormMode === 'create' && (
          <div className="flex flex-wrap items-end gap-3 rounded-2xl bg-gray-50 px-4 py-3">
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-group-create-name" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">分组名称</label>
              <input id="item-group-create-name" aria-label="新建分组名称" autoFocus className="ios-input w-full rounded-xl px-4 py-2.5 text-sm" placeholder="例如：领克" maxLength={64} value={groupFormName}
                onChange={/* event 是新建分组名称输入事件。 */ event => setGroupFormName(event.target.value)}
                onKeyDown={/* event 是名称输入框按键事件，回车直接创建分组。 */ event => { if (event.key === 'Enter') { event.preventDefault(); void handleCreateGroup(); } }} />
            </div>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击提交新建分组标签。 */ () => void handleCreateGroup()}
              className="ios-btn-primary rounded-xl px-5 py-2.5 text-sm font-extrabold disabled:opacity-50">{groupActionBusy ? '创建中…' : '创建分组'}</button>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击关闭新建分组表单。 */ () => setGroupFormMode('')}
              className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">取消</button>
          </div>
        )}

        {groupFormMode === 'rename' && selectedGroupTab && (
          <div className="flex flex-wrap items-end gap-3 rounded-2xl bg-gray-50 px-4 py-3">
            <div className="flex min-w-[200px] flex-col gap-1.5">
              <label htmlFor="item-group-rename-name" className="px-1 text-[11px] font-extrabold tracking-wide text-gray-500">分组名称</label>
              <input id="item-group-rename-name" aria-label="重命名分组名称" autoFocus className="ios-input w-full rounded-xl px-4 py-2.5 text-sm" maxLength={64} value={groupFormName}
                onChange={/* event 是重命名分组名称输入事件。 */ event => setGroupFormName(event.target.value)}
                onKeyDown={/* event 是名称输入框按键事件，回车直接保存新名称。 */ event => { if (event.key === 'Enter') { event.preventDefault(); void handleRenameGroup(); } }} />
            </div>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击提交分组新名称。 */ () => void handleRenameGroup()}
              className="ios-btn-primary rounded-xl px-5 py-2.5 text-sm font-extrabold disabled:opacity-50">{groupActionBusy ? '保存中…' : '保存名称'}</button>
            <button type="button" disabled={groupActionBusy} onClick={/* 点击关闭重命名表单。 */ () => setGroupFormMode('')}
              className="rounded-xl bg-gray-100 px-5 py-2.5 text-sm font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">取消</button>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-3">
          <label className="inline-flex cursor-pointer items-center gap-2 text-xs font-extrabold text-gray-600">
            <input type="checkbox" aria-label="全选当前筛选商品" checked={allVisibleSelected} disabled={visibleItems.length === 0}
              onChange={/* event 是全选框变化事件，checked 决定全选或取消当前筛选商品。 */ event => toggleSelectItems(visibleItems, event.target.checked)} className="h-4 w-4" />
            全选当前筛选商品
          </label>
          {selectedItems.length > 0 && (
            <>
              <span className="text-xs font-extrabold text-gray-700">已选 {selectedItems.length} 件</span>
              {batchAccountId ? (
                <select aria-label="批量目标分组" className="ios-input rounded-xl px-3 py-2 text-sm" value={effectiveBatchTargetGroupId} disabled={batchAssigning}
                  onChange={/* event 是批量目标分组下拉的选择事件。 */ event => setBatchTargetGroupId(event.target.value)}>
                  <option value="">选择目标分组</option>
                  {batchGroups.map(/* group 是已选商品所属账号的一个分组。 */ group => (
                    <option key={group.id} value={group.id}>{group.name || '未命名分组'}</option>
                  ))}
                </select>
              ) : (
                <span className="text-xs font-bold text-amber-600">已选商品跨多个账号，请先按账号筛选后再批量分组</span>
              )}
              <button type="button" disabled={!batchAccountId || !effectiveBatchTargetGroupId || batchAssigning}
                onClick={/* 点击把已选商品批量加入目标分组。 */ () => void handleBatchAssign(effectiveBatchTargetGroupId)}
                className="ios-btn-primary rounded-xl px-4 py-2 text-xs font-extrabold disabled:opacity-50">{batchAssigning ? '处理中…' : '加入分组'}</button>
              <button type="button" disabled={!batchAccountId || batchAssigning}
                onClick={/* 点击把已选商品批量移出全部分组。 */ () => void handleBatchAssign('')}
                className="rounded-xl bg-gray-100 px-4 py-2 text-xs font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">移出分组</button>
              <button type="button" disabled={batchAssigning} onClick={/* 点击清空全部勾选与批量目标。 */ () => { setSelectedItemKeys(new Set()); setBatchTargetGroupId(''); }}
                className="rounded-xl bg-gray-100 px-4 py-2 text-xs font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">清空选择</button>
            </>
          )}
        </div>
      </div>

      {itemGroupError && <div role="alert" className="rounded-xl bg-amber-50 px-4 py-3 text-sm text-amber-800">{itemGroupError}</div>}
      {viewMode === 'list' ? (
        <div className="space-y-4">
          <ItemTable
            items={pagedItems.rows}
            rules={shippingRules}
            accountNickname={accountNickname}
            formatPrice={formatItemPrice}
            aiStatusText={itemAIStatusText}
            groupsByAccount={groupsByAccount}
            assigningItemKey={assigningItemKey}
            onAssignGroup={/* 列表行改组，账号取自商品行。 */ (item, groupId) => void handleAssignGroup(item, groupId)}
            onConfigureDelivery={onConfigureDelivery}
            onOpenAISettings={setItemAISettingsTarget}
            onOpenStock={ItemStockModal ? setItemStockTarget : undefined}
            onEdit={handleEdit}
            onDelete={handleDelete}
            emptyText={emptyItemsText}
            selectedItemKeys={selectedItemKeys}
            onToggleItemSelection={toggleItemSelection}
            onToggleSelectAll={/* checked 是表头全选框状态，只增删本页商品行。 */ checked => toggleSelectItems(pagedItems.rows, checked)}
          />
          {pagedItems.totalPages > 1 && (
            <div className="flex items-center justify-center gap-3 text-sm text-gray-600">
              <button type="button" disabled={pagedItems.page <= 1} onClick={/* 跳转到上一页。 */ () => setListPage(pagedItems.page - 1)} className="rounded-lg bg-gray-100 px-3 py-1.5 font-bold disabled:opacity-40">上一页</button>
              <span>第 {pagedItems.page} / {pagedItems.totalPages} 页，共 {visibleItems.length} 件</span>
              <button type="button" disabled={pagedItems.page >= pagedItems.totalPages} onClick={/* 跳转到下一页。 */ () => setListPage(pagedItems.page + 1)} className="rounded-lg bg-gray-100 px-3 py-1.5 font-bold disabled:opacity-40">下一页</button>
            </div>
          )}
        </div>
      ) : (
      <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 gap-4">
          {visibleItems.map(/* 当前回调处理集合中的单个元素。 */ item => {
            // linkedRules 关联规则列表。
            const linkedRules = rulesForItem(item);
            // hasRule 是否存在规则。
            const hasRule = linkedRules.length > 0;
            // deliveryRuleCount 是该商品生效范围内的付款后自动发货规则条数，用于按钮文案。
            const deliveryRuleCount = linkedRules.filter(/* rule 是关联规则。 */ rule => rule.trigger_type === 'order_paid').length;
            // aiOverride 是列表 DTO 提供的商品级 AI 摘要状态，缺省时按继承账号处理。
            const aiOverride = item.ai_override || 'inherit';
            return (
              <div key={`${item.cookie_id}-${item.item_id}`} className={`ios-card p-3 rounded-2xl hover:shadow-lg transition-all group relative flex flex-col ${selectedItemKeys.has(itemSelectionKey(item)) ? 'ring-2 ring-brand' : ''}`}>
                  <label className="mb-2 inline-flex cursor-pointer items-center gap-1.5 self-start text-[11px] font-extrabold text-gray-500">
                    <input type="checkbox" aria-label={`选择商品：${item.item_title || item.item_id}`} checked={selectedItemKeys.has(itemSelectionKey(item))}
                      onChange={/* event 是卡片勾选框变化事件，checked 为该商品勾选后的状态。 */ event => toggleItemSelection(item, event.target.checked)} className="h-4 w-4" />
                    选择
                  </label>
                  <div className="absolute top-2 right-2 flex gap-1 opacity-0 group-hover:opacity-100 transition-opacity z-10">
                      <button
                        onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => handleEdit(item)}
                        className="p-1.5 bg-white/90 backdrop-blur rounded-lg shadow-md text-gray-600 hover:bg-brand hover:text-white transition-colors"
                        title="编辑"
                      >
                        <Edit className="w-3.5 h-3.5" />
                      </button>
                      <button
                        onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => handleDelete(item)}
                        className="p-1.5 bg-white/90 backdrop-blur rounded-lg shadow-md hover:bg-red-100 text-red-500 transition-colors"
                        title="删除"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                  </div>
                  <div className="aspect-square bg-gray-100 rounded-xl mb-2.5 overflow-hidden relative">
                      {item.item_image ? (
                          <img src={item.item_image} alt="" className="w-full h-full object-cover group-hover:scale-105 transition-transform duration-500" />
                      ) : (
                          <div className="w-full h-full flex items-center justify-center text-gray-300">
                              <Box className="w-8 h-8" />
                          </div>
                      )}
                      <div className="absolute top-1.5 left-1.5 bg-black/50 backdrop-blur-md text-white text-[10px] font-bold px-1.5 py-0.5 rounded-md">
                          {formatItemPrice(item.item_price)}
                      </div>
                  </div>
                  <h3 className="font-bold text-gray-900 line-clamp-2 text-xs mb-1.5 h-8 leading-4">{item.item_title}</h3>
                  <div className="mb-2 inline-flex min-w-0 max-w-full items-center gap-1 self-start rounded-md bg-blue-50 px-2 py-1 text-[10px] font-extrabold text-blue-700" title={accountNickname(item.cookie_id)}>
                    <User className="h-3 w-3 shrink-0" />
                    <span className="min-w-0 truncate whitespace-nowrap">{accountNickname(item.cookie_id)}</span>
                  </div>
                  <div className="flex justify-between items-center text-[10px] text-gray-500 mb-2">
                      <span className="bg-gray-100 px-1.5 py-0.5 rounded truncate max-w-[80px]">ID: {item.item_id}</span>
                      <span className={`inline-flex items-center gap-1 font-bold ${hasRule ? 'text-emerald-600' : 'text-amber-600'}`}>
                        {hasRule ? <CheckCircle2 className="w-3 h-3" /> : <CircleDashed className="w-3 h-3" />}
                        {hasRule ? `${linkedRules.length} 规则` : '未配置'}
                      </span>
                  </div>
                  <div className="space-y-2 mt-auto">
                      <ItemGroupSelect item={item} groups={groupsByAccount[item.cookie_id] ?? []} disabled={assigningItemKey === `${item.cookie_id}-${item.item_id}`} onAssign={/* 卡片改组，账号取自商品卡片。 */ (target, groupId) => void handleAssignGroup(target, groupId)} />
                      <button
                        type="button"
                        onClick={/* itemAISettingsOpenHandler 仅在用户点击时打开弹窗并触发详情读取。 */ () => setItemAISettingsTarget(item)}
                        className={`flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-[11px] font-extrabold transition-colors ${itemAIStatusClass[aiOverride]}`}
                        aria-label={`配置商品 AI 客服：${item.item_title || item.item_id}`}
                        title="商品 AI 客服配置"
                      >
                        <span className="flex min-w-0 items-center gap-1.5"><Bot className="h-3.5 w-3.5 shrink-0" /><span className="truncate">AI 客服</span></span>
                        <span className="shrink-0">{itemAIStatusText[aiOverride]}</span>
                      </button>
                      {ItemStockModal && (
                        <button type="button" onClick={/* itemStockOpenHandler 仅在用户点击时打开弹窗并触发库存读取。 */ () => setItemStockTarget(item)} className="flex w-full items-center justify-between gap-2 rounded-lg bg-gray-100 px-2.5 py-2 text-[11px] font-extrabold text-gray-700 transition-colors hover:bg-gray-200" aria-label={`调整库存：${item.item_title || item.item_id}`}>
                          <span>调整库存</span>
                        </button>
                      )}
                      <button
                        onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => onConfigureDelivery(item)}
                        className={`w-full flex items-center justify-between gap-1 px-2.5 py-2 rounded-lg text-[11px] font-extrabold transition-all ${hasRule ? 'bg-contrast text-on-contrast hover:bg-contrast/90' : 'bg-brand text-on-contrast hover:bg-brand-highlight shadow-md shadow-blue-100'}`}
                      >
                        <span className="flex items-center gap-1.5"><Link2 className="w-3.5 h-3.5" />{deliveryRuleCount > 0 ? `${deliveryRuleCount} 条发货规则` : hasRule ? '查看发货规则' : '关联发货规则'}</span>
                        <ArrowRight className="w-3.5 h-3.5" />
                      </button>
                  </div>
              </div>
            );
          })}
          {visibleItems.length === 0 && (
             <div className="col-span-full py-20 text-center text-gray-400">
                 <ShoppingBag className="w-12 h-12 mx-auto mb-4 opacity-30" />
                 <div>{emptyItemsText}</div>
                 {selectedGroupTab && !ruleFilter && (
                   <button type="button" onClick={openAddToGroup} className="ios-btn-primary mt-4 inline-flex items-center gap-1 rounded-xl px-5 py-2.5 text-sm font-extrabold">
                     <Plus className="h-4 w-4" />添加商品
                   </button>
                 )}
             </div>
          )}
      </div>
      )}

      {addToGroupOpen && selectedGroupTab && createPortal(
        <div className="modal-overlay-centered">
          <div className="modal-container" style={{maxWidth: '560px'}}>
            <div className="modal-header flex items-center justify-between">
              <div>
                <h3 className="text-xl font-extrabold text-gray-900">添加商品到「{selectedGroupTab.group.name || '未命名分组'}」</h3>
                <p className="text-xs text-gray-500 mt-1">勾选商品，确定后加入这个分组</p>
              </div>
              <button onClick={/* 点击关闭添加商品弹窗，不改动分组。 */ () => setAddToGroupOpen(false)} className="p-2 rounded-xl hover:bg-gray-100 transition-colors" title="关闭">
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>
            <div className="modal-body space-y-3">
              <div className="relative">
                <Search className="w-4 h-4 absolute left-4 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
                <input aria-label="搜索商品" autoFocus className="ios-input w-full rounded-xl py-3 pl-10 pr-4 text-sm" placeholder="搜索商品标题" value={addToGroupKeyword}
                  onChange={/* event 是添加商品弹窗搜索输入事件。 */ event => setAddToGroupKeyword(event.target.value)} />
              </div>
              <div className="max-h-80 space-y-1 overflow-y-auto">
                {addToGroupCandidates.map(/* item 是可加入当前分组的一件候选商品。 */ item => (
                  <label key={item.item_id} className="flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2 hover:bg-gray-50">
                    <input type="checkbox" aria-label={`加入分组：${item.item_title || item.item_id}`} checked={addToGroupKeys.has(item.item_id)}
                      onChange={/* event 是候选商品勾选框变化事件。 */ event => toggleAddToGroupItem(item.item_id, event.target.checked)} className="h-4 w-4 shrink-0" />
                    {item.item_image ? (
                      <img src={item.item_image} alt="" className="h-10 w-10 shrink-0 rounded-lg object-cover" />
                    ) : (
                      <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg bg-gray-100 text-gray-300"><Box className="h-5 w-5" /></span>
                    )}
                    <span className="min-w-0 flex-1 truncate text-sm font-bold text-gray-800">{item.item_title || item.item_id}</span>
                    <span className="shrink-0 text-xs font-bold text-gray-400">{formatItemPrice(item.item_price)}</span>
                  </label>
                ))}
                {addToGroupCandidates.length === 0 && (
                  <div className="py-10 text-center text-sm text-gray-400">{addToGroupKeyword.trim() ? '没有匹配的商品' : '没有可添加的商品'}</div>
                )}
              </div>
            </div>
            <div className="modal-footer flex gap-3">
              <button type="button" disabled={addToGroupBusy} onClick={/* 点击取消添加商品，不改动分组。 */ () => setAddToGroupOpen(false)}
                className="rounded-xl bg-gray-100 px-5 py-3 font-extrabold text-gray-700 hover:bg-gray-200 disabled:opacity-50">取消</button>
              <button type="button" disabled={addToGroupBusy || addToGroupKeys.size === 0} onClick={/* 点击把勾选商品批量加入当前分组。 */ () => void handleAddToGroup()}
                className="ios-btn-primary flex-1 rounded-xl px-6 py-3 font-extrabold disabled:opacity-50">
                {addToGroupBusy ? '加入中…' : `确定加入${addToGroupKeys.size > 0 ? `（${addToGroupKeys.size} 件）` : ''}`}
              </button>
            </div>
          </div>
        </div>
      , document.body)}

      {showEditModal && selectedItem && createPortal(
        <div className="modal-overlay-centered">
          <div className="modal-container" style={{maxWidth: '560px'}}>
            <div className="modal-header flex items-center justify-between">
              <div>
                <h3 className="text-xl font-extrabold text-gray-900">编辑商品</h3>
                <p className="text-xs text-gray-500 mt-1">ID: {selectedItem.item_id}</p>
              </div>
              <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowEditModal(false)} className="p-2 rounded-xl hover:bg-gray-100 transition-colors">
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>
            <div className="modal-body space-y-4">
              <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="商品标题" value={editForm.item_title || ''} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setEditForm({...editForm, item_title: e.target.value})} />
              <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="价格" value={editForm.item_price || ''} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setEditForm({...editForm, item_price: e.target.value})} />
              <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="分类" value={editForm.item_category || ''} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setEditForm({...editForm, item_category: e.target.value})} />
              <textarea className="w-full ios-input px-4 py-3 rounded-xl h-28 resize-none" placeholder="描述" value={editForm.item_description || ''} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setEditForm({...editForm, item_description: e.target.value})} />
            </div>
            <div className="modal-footer">
              <button onClick={handleSaveEdit} className="w-full ios-btn-primary px-6 py-3 rounded-xl font-bold flex items-center justify-center gap-2">
                <Save className="w-4 h-4" />
                保存
              </button>
            </div>
          </div>
        </div>
      , document.body)}

      {showAddModal && createPortal(
        <div className="modal-overlay-centered">
          <div className="modal-container" style={{maxWidth: '720px'}}>
            <div className="modal-header flex items-center justify-between">
              <div>
                <h3 className="text-xl font-extrabold text-gray-900">添加商品</h3>
                <p className="text-xs text-gray-500 mt-1">手动建立商品与自动发货规则的关联</p>
              </div>
              <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowAddModal(false)} className="p-2 rounded-xl hover:bg-gray-100 transition-colors" title="关闭">
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>
            <div className="modal-body space-y-5">
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-700">所属账号</label>
                <select className="w-full ios-input px-4 py-3 rounded-xl" value={addForm.cookie_id} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setAddForm({...addForm, cookie_id: e.target.value})}>
                  <option value="">选择账号</option>
                  {accounts.map(/* 当前回调处理集合中的单个元素。 */ acc => <option key={acc.id} value={acc.id}>{accountName(acc.id)}</option>)}
                </select>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">商品 ID</label>
                  <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="输入闲鱼商品 ID" value={addForm.item_id} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setAddForm({...addForm, item_id: e.target.value})} />
                </div>
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">商品价格</label>
                  <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="例如 99.00" value={addForm.item_price} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setAddForm({...addForm, item_price: e.target.value})} />
                </div>
              </div>
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-700">商品标题</label>
                <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="输入商品标题" value={addForm.item_title} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setAddForm({...addForm, item_title: e.target.value})} />
              </div>
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-700">图片 URL</label>
                <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="https://..." value={addForm.item_image} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setAddForm({...addForm, item_image: e.target.value})} />
              </div>
            </div>
            <div className="modal-footer">
              <button onClick={handleAddItem} className="w-full ios-btn-primary px-6 py-3.5 rounded-xl font-bold flex items-center justify-center gap-2">
                <Plus className="w-4 h-4" />
                添加商品
              </button>
            </div>
          </div>
        </div>
      , document.body)}

      {showPublishModal && createPortal(
        <div className="modal-overlay-centered">
          <div className="modal-container" style={{maxWidth: '820px'}}>
            <div className="modal-header flex items-center justify-between">
              <div>
                <h3 className="text-xl font-extrabold text-gray-900">发布商品到闲鱼</h3>
                <p className="text-xs text-gray-500 mt-1">支持单规格和多规格；多规格按组合维护价格与库存。</p>
              </div>
              <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setShowPublishModal(false)} className="p-2 rounded-xl hover:bg-gray-100 transition-colors" title="关闭">
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>
            <div className="modal-body space-y-5">
              <div className="rounded-2xl border border-amber-200 bg-amber-50 p-4 text-sm text-amber-800 leading-6">
                单规格填写总库存；多规格在组合表逐行填写价格和库存。库存权限不足时会返回明确提示。
              </div>
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-700">发布账号</label>
                <select className="w-full ios-input px-4 py-3 rounded-xl" value={publishForm.cookie_id} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => {
				  setPublishForm({...publishForm, cookie_id: e.target.value});
				  setPublishCategoryKeyword('');
				  setPublishCategory(null);
				  setPublishLocations([]);
				  setPublishLocation(null);
				}}>
                  <option value="">选择账号</option>
                  {accounts.map(/* 当前回调处理集合中的单个元素。 */ acc => <option key={acc.id} value={acc.id}>{accountName(acc.id)}</option>)}
                </select>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">商品标题</label>
                  <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="例如：会员月卡自动发货" value={publishForm.title} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, title: e.target.value})} />
                </div>
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">库存数量</label>
                  {publishForm.specs.length === 0 ? <input className="w-full ios-input px-4 py-3 rounded-xl" type="number" min="1" placeholder="必须大于 0" value={publishForm.quantity} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, quantity: e.target.value})} /> : <div className="text-sm text-slate-500">库存由下方 SKU 组合汇总</div>}
                </div>
              </div>
              <div className="space-y-2">
                <label className="block text-sm font-bold text-gray-700">商品描述</label>
                <textarea className="w-full ios-input px-4 py-3 rounded-xl h-28 resize-none" placeholder="描述会用于自动识别类目；留空时使用标题" value={publishForm.description} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, description: e.target.value})} />
              </div>
              <div className="rounded-2xl border border-amber-200 bg-amber-50 p-4 space-y-3">
                <div>
                  <div className="text-sm font-extrabold text-gray-900">发布类目（可选）</div>
                  <p className="mt-1 text-xs leading-5 text-amber-800">填写关键词获取准确类目；留空时由闲鱼自动识别，识别不到时默认使用“电子资料”兜底。</p>
                </div>
                <div className="flex flex-col gap-2 sm:flex-row">
                  <input className="w-full ios-input rounded-xl bg-white px-4 py-3" placeholder="例如：课程资料、电子书" value={publishCategoryKeyword} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => { setPublishCategoryKeyword(e.target.value); setPublishCategory(null); }} onKeyDown={/* 当前回调处理用户交互或异步状态变化。 */ e => { if (e.key === 'Enter') { e.preventDefault(); void handleRecommendPublishCategory(); } }} />
                  <button type="button" disabled={publishCategoryLoading || !publishForm.cookie_id || !publishCategoryKeyword.trim()} onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void handleRecommendPublishCategory()} className="shrink-0 rounded-xl bg-amber-500 px-4 py-3 text-sm font-bold text-white hover:bg-amber-600 disabled:opacity-50">
                    {publishCategoryLoading ? '匹配中...' : '获取类目'}
                  </button>
                </div>
                <CategoryCandidatePicker candidates={publishCategoryCandidates} selectedCatId={publishCategory?.cat_id} onSelect={setPublishCategory} />
                {publishCategory ? (
                  <div className="flex items-center justify-between gap-3 rounded-xl bg-white px-3 py-2 text-sm">
                    <div><span className="font-bold text-gray-900">{publishCategory.cat_name}</span><span className="ml-2 font-mono text-xs text-gray-500">{publishCategory.cat_id} · 频道 {publishCategory.channel_cat_id}</span></div>
                    <button type="button" className="text-xs font-bold text-gray-500 hover:text-red-600" onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setPublishCategory(null)}>清除，使用自动识别</button>
                  </div>
                ) : <div className="text-xs text-gray-500">当前未指定类目，最终识别失败时会使用电子资料兜底。</div>}
              </div>
              {SpecsEditor && <SpecsEditor specs={publishForm.specs} skuRows={publishForm.skuRows} onChange={/* publishSpecsChangeAction 将规格编辑器的结构变化写回发布草稿。 */ (next) => setPublishForm(/* previous 保存上一次发布草稿状态。 */ previous => ({ ...previous, specs: next.specs, skuRows: next.skuRows }))} />}
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
                {publishForm.specs.length === 0 && <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">售价</label>
                  <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="99.00" value={publishForm.price} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, price: e.target.value})} />
                </div>}
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">原价（可选）</label>
                  <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="129.00" value={publishForm.original_price} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, original_price: e.target.value})} />
                </div>
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">运费方式</label>
                  <select className="w-full ios-input px-4 py-3 rounded-xl" value={publishForm.postage_mode} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, postage_mode: e.target.value})}>
                    <option value="free">包邮</option>
                    <option value="distance">按距离计费</option>
                    <option value="fixed">一口价邮费</option>
                    <option value="none">无需邮寄</option>
                  </select>
                </div>
              </div>
              {publishForm.postage_mode === 'fixed' && (
                <div className="space-y-2">
                  <label className="block text-sm font-bold text-gray-700">一口价邮费</label>
                  <input className="w-full ios-input px-4 py-3 rounded-xl" placeholder="例如 8.00" value={publishForm.postage} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishForm({...publishForm, postage: e.target.value})} />
                </div>
              )}
			  <div className="rounded-2xl border border-sky-200 bg-sky-50 p-4 space-y-3">
				<div className="flex items-center justify-between gap-3">
				  <div><div className="text-sm font-extrabold text-gray-900">发货地（可选）</div><p className="mt-1 text-xs text-sky-800">虚拟商品无需发货地；发布失败时可再定位并作为补充信息提交。</p></div>
					<div className="flex flex-wrap justify-end gap-2">
					  <button type="button" disabled={locationLoading || !publishForm.cookie_id} onClick={/* currentLocationClickAction 获取设备当前位置附近的高德发货地。 */ () => void locateForPublish(false)} className="ios-btn-primary flex items-center gap-2 rounded-xl px-4 py-2 text-sm font-bold disabled:opacity-50">
					    <LocateFixed className="h-4 w-4" />{locationLoading ? '定位中...' : '获取当前位置'}
					  </button>
					  <button type="button" disabled={locationLoading || !publishForm.cookie_id} onClick={/* manualLocationClickAction 打开普通发布的高德手动选点弹窗。 */ () => setManualLocationTarget('publish')} className="flex items-center gap-2 rounded-xl border border-sky-200 bg-white px-4 py-2 text-sm font-bold text-sky-700 transition-colors hover:bg-sky-50 disabled:opacity-50">
					    <Search className="h-4 w-4" />手动选择
					  </button>
					</div>
				</div>
				{publishLocations.length > 0 && <select className="w-full ios-input rounded-xl bg-white px-4 py-3" value={String(Math.max(0, publishLocations.indexOf(publishLocation!)))} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setPublishLocation(publishLocations[Number(e.target.value)] || null)}>
				  {publishLocations.map(/* 当前回调处理集合中的单个元素。 */ (item, index) => <option key={`${item.division_id}-${item.poi_id}-${index}`} value={String(index)}>{[item.province, item.city, item.area, item.poi_name].filter(Boolean).join(' ')}</option>)}
				</select>}
			  </div>
              {ImagesEditor && <ImagesEditor images={publishForm.images} previews={publishImagePreviews} onPickFromLibrary={LibraryPicker ? /* 打开图片库选择器。 */ () => setLibraryPickerOpen(true) : undefined} onChange={/* publishImagesChangeAction 将图片追加、删除或排序后的列表写回发布草稿。 */ (images) => setPublishForm(/* previous 保存上一次发布草稿状态。 */ previous => ({ ...previous, images }))} />}
              {LibraryPicker && <LibraryPicker open={libraryPickerOpen} maxSelect={Math.max(1, 9 - publishForm.images.length)} onClose={/* 关闭图片库选择器。 */ () => setLibraryPickerOpen(false)} onPick={/* 图片库文件追加到发布草稿，最多 9 张。 */ files => { setPublishForm(/* previous 是追加前的发布草稿。 */ previous => ({ ...previous, images: [...previous.images, ...files].slice(0, 9) })); setLibraryPickerOpen(false); }} />}
            </div>
            <div className="modal-footer">
              <button disabled={publishing} onClick={handlePublishItem} className="w-full bg-emerald-500 hover:bg-emerald-600 disabled:opacity-60 text-white px-6 py-3.5 rounded-xl font-bold flex items-center justify-center gap-2">
                <PackagePlus className="w-4 h-4" />
                {publishing ? '正在发布...' : '发布到闲鱼'}
              </button>
            </div>
          </div>
        </div>
      , document.body)}

      {showBatchModal && createPortal(
        <div className="modal-overlay-centered">
          <div className="modal-container" style={{maxWidth: '980px'}}>
            <div className="modal-header flex items-center justify-between">
              <div>
                <h3 className="text-xl font-extrabold text-gray-900">批量铺货</h3>
                <p className="text-xs text-gray-500 mt-1">上传商品表格和图片 zip，先预检，再逐条发布到闲鱼。</p>
              </div>
              <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void closeBatchModal()} className="p-2 rounded-xl hover:bg-gray-100 transition-colors" title="关闭">
                <X className="w-5 h-5 text-gray-500" />
              </button>
            </div>

            <div className="modal-body space-y-5">
              <BatchPhaseIndicator phase={batchPhase} />

              {batchPhase === 'upload' && (
                <div className="space-y-5">
                  <div className="rounded-2xl border border-blue-100 bg-blue-50 p-4 text-sm text-blue-900 leading-6">
                    <div className="flex flex-col md:flex-row md:items-center md:justify-between gap-3">
                      <div>
                        <div className="font-extrabold">先下载模板，再按字段填写。</div>
                        <div>图片字段写 zip 内相对路径，多个图片用英文分号分隔，例如 <span className="font-mono font-bold">images/a.jpg;images/b.jpg</span>。也支持直接填写图片 URL。</div>
                      </div>
                      <button
                        type="button"
                        onClick={downloadPublishTemplate}
                        className="shrink-0 rounded-xl bg-blue-600 px-4 py-2 text-sm font-extrabold text-white hover:bg-blue-700"
                      >
                        下载CSV模板
                      </button>
                    </div>
                  </div>

                  <div className="space-y-2">
                    <label className="block text-sm font-bold text-gray-700">默认发布账号</label>
                    <select
                      className="w-full ios-input px-4 py-3 rounded-xl"
                      value={selectedAccount}
                      onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => {
						setSelectedAccount(e.target.value);
						setBatchLocations([]);
						setBatchLocation(null);
					  }}
                    >
                      <option value="">选择账号</option>
                      {accounts.map(/* 当前回调处理集合中的单个元素。 */ acc => <option key={acc.id} value={acc.id}>{accountName(acc.id)}</option>)}
                    </select>
                    <p className="text-xs text-gray-500">表格中“账号ID”为空时，会使用这里选择的账号。</p>
                  </div>

                  <div className="rounded-xl border border-amber-200 bg-amber-50/70 p-4 space-y-3">
                    <div>
                      <div className="text-sm font-extrabold text-gray-900">默认类目 <span className="font-medium text-gray-500">（可为空）</span></div>
                      <p className="mt-1 text-xs leading-5 text-amber-800">填写后优先使用该类目；留空时由闲鱼根据每件商品自动识别。仍无法识别时，系统最终使用“电子资料”兜底。</p>
                    </div>
                    <div className="flex flex-col gap-2 sm:flex-row">
                      <label className="relative flex-1">
                        <span className="sr-only">类目关键词</span>
                        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
                        <input
                          className="w-full ios-input rounded-xl bg-white py-2.5 pl-10 pr-3"
                          placeholder="输入关键词，例如：课程资料、设计素材"
                          value={batchCategoryKeyword}
                          onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setBatchCategoryKeyword(e.target.value)}
                          onKeyDown={/* 当前回调处理用户交互或异步状态变化。 */ e => {
                            if (e.key === 'Enter') {
                              e.preventDefault();
                              void handleRecommendBatchCategory();
                            }
                          }}
                        />
                      </label>
                      <button
                        type="button"
                        disabled={!selectedAccount || !batchCategoryKeyword.trim() || batchCategoryLoading}
                        onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void handleRecommendBatchCategory()}
                        className="ios-btn-primary flex min-h-[42px] items-center justify-center gap-2 rounded-xl px-4 text-sm font-bold disabled:opacity-50"
                      >
                        <Search className="h-4 w-4" />
                        {batchCategoryLoading ? '匹配中...' : '获取类目'}
                      </button>
                    </div>
                    <CategoryCandidatePicker
                      candidates={batchCategoryCandidates}
                      selectedCatId={batchFallbackCategory.catId}
                      onSelect={/* 把点选的候选类目写回批量默认类目。 */ candidate => setBatchFallbackCategory(toBatchFallbackCategory(candidate))}
                    />
                    {batchFallbackCategory.catId ? (
                      <div className="flex min-h-[46px] items-center justify-between gap-3 border-t border-amber-200 pt-3">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2 text-sm font-bold text-gray-900">
                            <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-600" />
                            <span className="truncate">{batchFallbackCategory.catName}</span>
                          </div>
                          <div className="mt-1 font-mono text-xs text-gray-500">类目 {batchFallbackCategory.catId} · 频道 {batchFallbackCategory.channelCatId}</div>
                        </div>
                        <button
                          type="button"
                          title="清除默认类目"
                          onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => setBatchFallbackCategory({ catId: '', catName: '', channelCatId: '', tbCatId: '' })}
                          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-white hover:text-gray-900"
                        >
                          <X className="h-4 w-4" />
                        </button>
                      </div>
                    ) : null}
                  </div>

				  <div className="rounded-xl border border-sky-200 bg-sky-50 p-4 space-y-3">
					<div className="flex items-center justify-between gap-3">
					  <div><div className="text-sm font-extrabold text-gray-900">批次发货地（可选）</div><p className="mt-1 text-xs text-sky-800">虚拟商品可留空；填写后整个批次使用同一个发货地，并随任务保存用于恢复和重试。</p></div>
					<div className="flex flex-wrap justify-end gap-2">
					  <button type="button" disabled={locationLoading || !selectedAccount} onClick={/* currentBatchLocationClickAction 获取批量发布使用的设备当前位置。 */ () => void locateForPublish(true)} className="ios-btn-primary flex items-center gap-2 rounded-xl px-4 py-2 text-sm font-bold disabled:opacity-50">
						<LocateFixed className="h-4 w-4" />{locationLoading ? '定位中...' : '获取当前位置'}
					  </button>
					  <button type="button" disabled={locationLoading || !selectedAccount} onClick={/* manualBatchLocationClickAction 打开批量发布的高德手动选点弹窗。 */ () => setManualLocationTarget('batch')} className="flex items-center gap-2 rounded-xl border border-sky-200 bg-white px-4 py-2 text-sm font-bold text-sky-700 transition-colors hover:bg-sky-50 disabled:opacity-50">
						<Search className="h-4 w-4" />手动选择
					  </button>
					</div>
					</div>
					{batchLocations.length > 0 && <select className="w-full ios-input rounded-xl bg-white px-4 py-3" value={String(Math.max(0, batchLocations.indexOf(batchLocation!)))} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setBatchLocation(batchLocations[Number(e.target.value)] || null)}>
					  {batchLocations.map(/* 当前回调处理集合中的单个元素。 */ (item, index) => <option key={`${item.division_id}-${item.poi_id}-${index}`} value={String(index)}>{[item.province, item.city, item.area, item.poi_name].filter(Boolean).join(' ')}</option>)}
					</select>}
					  </div>

					  <div className="rounded-xl border border-violet-200 bg-violet-50 p-4 space-y-2">
						<label className="flex items-center justify-between gap-4" htmlFor="batch-publish-interval">
						  <span className="min-w-0"><span className="block text-sm font-extrabold text-gray-900">商品发布强制间隔</span><span className="mt-1 block text-xs text-violet-800">图片会提前上传，只有最终发布请求之间至少等待该时间。</span></span>
						  <span className="flex shrink-0 items-center gap-2"><input id="batch-publish-interval" type="number" min={1} max={3600} step={1} inputMode="numeric" className="ios-input w-24 rounded-xl bg-white px-3 py-2 text-right" value={batchPublishIntervalSeconds} onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setBatchPublishIntervalSeconds(Math.min(3600, Math.max(1, Number(e.target.value) || 1)))} /><span className="text-sm font-bold text-violet-900">秒</span></span>
						</label>
					  </div>

	                  <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                    <label className="flex min-h-[150px] cursor-pointer flex-col items-center justify-center rounded-2xl border-2 border-dashed border-gray-200 bg-gray-50 px-4 py-6 text-center hover:border-blue-300 hover:bg-blue-50 transition-colors">
                      <UploadCloud className="w-9 h-9 text-blue-600 mb-3" />
                      <span className="text-sm font-extrabold text-gray-900">上传商品表格</span>
                      <span className="text-xs text-gray-500 mt-1">{batchFile ? batchFile.name : '支持 .xlsx / .csv / .tsv'}</span>
                      <input
                        className="hidden"
                        type="file"
                        accept=".xlsx,.csv,.tsv"
                        onChange={/* 当前回调读取本次文件快照并重置原生控件，以便同一路径文件修改后可再次选择。 */ event => setBatchFile(consumeSelectedFile(event.currentTarget))}
                      />
                    </label>
                    <label className="flex min-h-[150px] cursor-pointer flex-col items-center justify-center rounded-2xl border-2 border-dashed border-gray-200 bg-gray-50 px-4 py-6 text-center hover:border-emerald-300 hover:bg-emerald-50 transition-colors">
                      <UploadCloud className="w-9 h-9 text-emerald-600 mb-3" />
                      <span className="text-sm font-extrabold text-gray-900">上传图片 zip（可选）</span>
                      <span className="text-xs text-gray-500 mt-1">{batchImagesZip ? batchImagesZip.name : '表格图片字段使用 zip 内相对路径'}</span>
                      <input
                        className="hidden"
                        type="file"
                        accept=".zip"
                        onChange={/* 当前回调处理用户交互或异步状态变化。 */ e => setBatchImagesZip(e.target.files?.[0] || null)}
                      />
                    </label>
                  </div>

                  <div className="rounded-2xl bg-gray-50 border border-gray-100 p-4 space-y-3">
                    <div>
                      <div className="text-sm font-extrabold text-gray-900">字段说明</div>
                      <p className="text-xs text-gray-500 mt-1">照着下面的“什么时候填写”处理即可。预检发现问题时，会指出具体哪一行需要修改。</p>
                    </div>

                    <div className="rounded-xl border border-blue-100 bg-blue-50 p-4 text-xs text-blue-950">
                      <div className="text-sm font-extrabold">“付款后发送的卡密”怎么填</div>
                      <div className="mt-3 grid grid-cols-1 gap-3 lg:grid-cols-3">
                        <div className="rounded-lg bg-white/80 p-3">
                          <code className="font-bold text-blue-700">101</code>
                          <p className="mt-1 leading-5">从卡密组 101 立即发送 1 份。卡密组 ID 可以在“卡密库存”页面查看。</p>
                        </div>
                        <div className="rounded-lg bg-white/80 p-3">
                          <code className="font-bold text-blue-700">101:2</code>
                          <p className="mt-1 leading-5">每购买 1 件，就从卡密组 101 发送 2 份。买家购买 3 件时会发送 6 份。</p>
                        </div>
                        <div className="rounded-lg bg-white/80 p-3">
                          <code className="font-bold text-blue-700">101:1:0;102:2:3</code>
                          <p className="mt-1 leading-5">先立即发送卡密组 101 的 1 份，再等待 3 秒发送卡密组 102 的 2 份。</p>
                        </div>
                      </div>
                      <p className="mt-3 leading-5 text-blue-800">
                        每一组依次写“卡密组 ID : 每件发送几份 : 等待几秒”。份数不写时按 1 份处理，等待时间不写时立即发送。需要发送多种卡密时，用英文分号 <code className="font-bold">;</code> 隔开。
                      </p>
                    </div>                    <div className="overflow-x-auto rounded-xl border border-gray-100 bg-white">
                      <table className="w-full text-left text-xs">
                        <thead className="bg-gray-50 text-gray-500">
                          <tr>
                            <th className="px-3 py-2">字段</th>
                            <th className="px-3 py-2">什么时候填写</th>
                            <th className="px-3 py-2">填写方法</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-gray-50 text-gray-700">
                          {[
                            ['账号ID', '需要覆盖默认账号时填写', '上方默认发布账号为必选；本列留空时使用默认账号，填写后仅覆盖当前行'],
                            ['标题', '每个商品都要填', '填写买家能看到的商品标题'],
                            ['描述', '可以留空', '留空时会使用商品标题作为描述'],
                            ['价格', '每个商品都要填', '只填数字，例如 19.90'],
                            ['原价', '可以留空', '需要展示划线原价时填写，例如 29.90'],
                            ['库存', '可以留空', '留空按 1 件处理；填写时必须大于 0'],
                            ['邮费模式', '可以留空', '留空表示包邮。包邮填 free（或“包邮”）；网盘、虚拟资源等无需邮寄填 none（或“无需邮寄”）；按距离计费填 distance；固定邮费填 fixed'],
                            ['邮费', '邮费模式填 fixed 时填写', '只填数字，例如 8.00'],
                            ['图片', '每个商品都要填', '填写 zip 内图片路径或图片网址；多张图片用英文分号隔开'],
                            ['类目ID', '需要指定当前行默认类目时填写', '必须和“类目名称、频道类目ID”同时填写；优先于自动识别'],
                            ['类目名称', '填写了“类目ID”时必填', '填写该 ID 对应的准确类目名称'],
                            ['频道类目ID', '覆盖类目时必填', '必须填写闲鱼返回的准确频道类目 ID'],
                            ['淘宝类目ID', '按闲鱼返回填写', '“电子资料”无淘宝类目 ID，保持为空'],
                            ['付款发货启用', '需要付款后自动发货时填写', '填“是”表示开启；不需要时填“否”或留空'],
                            ['付款发货内容', '“付款发货启用”填“是”时填写', '从“卡密库存”页面取得卡密组 ID，按上方示例填写；每个商品发不同链接时，填共用发货模板 T模板ID（如 T1、T1:30），链接写在“变量.xxx”列，导入不会新建卡密或模板'],
                            ['评价赠品启用', '需要评价赠品时填写', '填“是”表示开启；不需要时填“否”或留空'],
                            ['评价赠品内容', '“评价赠品启用”填“是”时填写', '格式和付款发货内容相同，也可以同时发送多个卡密组或使用 T模板ID'],
                            ['变量.xxx', '使用的发货模板含 {{custom.xxx}} 时填写', '表头写“变量.”加变量名，例如 变量.link；每行填本商品的取值，如网盘链接，可包含冒号和分号'],
                            ['模板卡密.xxx', '使用的发货模板含 {{cards.xxx}} 时填写', '表头写“模板卡密.”加变量名；每行填“卡密组ID:每件份数”，例如 101:1'],
                            ['求评价启用', '需要自动求评价时填写', '填“是”表示开启；不需要时填“否”或留空'],
                            ['求评价等待小时', '“求评价启用”填“是”时填写', '填写等待小时数；留空按 72 小时处理'],
                            ['求评价文案', '“求评价启用”填“是”时填写', '填写要发送给买家的求评价消息'],
                            ['求评价最多次数', '可以留空', '留空只提醒 1 次'],
                          ].map(/* 当前回调处理用户交互或异步状态变化。 */ ([name, when, desc]) => (
                            <tr key={name}>
                              <td className="px-3 py-2 font-bold text-gray-900 whitespace-nowrap">{name}</td>
                              <td className={`px-3 py-2 min-w-[210px] font-bold ${when === '每个商品都要填' ? 'text-red-600' : when === '可以留空' ? 'text-gray-500' : 'text-amber-700'}`}>{when}</td>
                              <td className="px-3 py-2 min-w-[260px]">{desc}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </div>
                </div>
              )}

              {batchPhase === 'preview' && batchPreview && (
                <div className="space-y-4">
                  <div className="grid grid-cols-3 gap-3">
                    <div className="rounded-2xl bg-gray-50 p-4 border border-gray-100">
                      <div className="text-xs font-bold text-gray-500">总行数</div>
                      <div className="text-2xl font-extrabold text-gray-900 mt-1">{batchPreview.total}</div>
                    </div>
                    <div className="rounded-2xl bg-emerald-50 p-4 border border-emerald-100">
                      <div className="text-xs font-bold text-emerald-700">可发布</div>
                      <div className="text-2xl font-extrabold text-emerald-700 mt-1">{batchPreview.valid}</div>
                    </div>
                    <div className="rounded-2xl bg-red-50 p-4 border border-red-100">
                      <div className="text-xs font-bold text-red-700">有问题</div>
                      <div className="text-2xl font-extrabold text-red-700 mt-1">{batchPreview.invalid}</div>
                    </div>
                  </div>

                  <div className="max-h-[380px] overflow-y-auto rounded-2xl border border-gray-100">
                    <table className="w-full text-left text-sm">
                      <thead className="sticky top-0 bg-white text-xs text-gray-400 border-b border-gray-100">
                        <tr>
                          <th className="px-4 py-3">行号</th>
                          <th className="px-4 py-3">状态</th>
                          <th className="px-4 py-3">标题</th>
                          <th className="px-4 py-3">价格/库存</th>
                          <th className="px-4 py-3">类目策略</th>
                          <th className="px-4 py-3">图片</th>
                          <th className="px-4 py-3">问题</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-gray-50">
                        {batchPreview.rows.map(/* 当前回调处理集合中的单个元素。 */ row => (
                          <tr key={row.row_no} className="hover:bg-gray-50">
                            <td className="px-4 py-3 font-mono text-xs">{row.row_no}</td>
                            <td className="px-4 py-3">
                              <span className={`inline-flex px-2 py-1 rounded-lg border text-xs font-extrabold ${row.valid ? 'bg-emerald-50 text-emerald-700 border-emerald-100' : 'bg-red-50 text-red-700 border-red-100'}`}>
                                {row.valid ? '可发布' : '需修正'}
                              </span>
                            </td>
                            <td className="px-4 py-3 font-bold text-gray-900 max-w-[240px] truncate">{row.title || '-'}</td>
                            <td className="px-4 py-3 text-gray-600">¥{row.price || '-'} / {row.quantity || 1}</td>
                            <td className="px-4 py-3 text-xs text-gray-600 min-w-[150px]">
                              <div className="font-bold text-gray-800">{row.category?.cat_name || '自动识别'}</div>
                              <div className="font-mono text-gray-400">{row.category?.cat_id || '失败后使用电子资料'}</div>
                            </td>
                            <td className="px-4 py-3 text-gray-600">{row.images?.length || 0} 张</td>
                            <td className="px-4 py-3 text-red-600 text-xs max-w-[280px]">{row.errors?.join('；') || '-'}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}

              {(batchPhase === 'running' || batchPhase === 'done') && batchDetail && (
                <div className="space-y-4">
                  <div className="grid grid-cols-2 md:grid-cols-5 gap-3">
                    <div className={`rounded-2xl p-4 border ${batchStatusClass(batchDetail.status)}`}>
                      <div className="text-xs font-bold opacity-70">任务状态</div>
                      <div className="text-xl font-extrabold mt-1">{batchStatusText(batchDetail.status)}</div>
                    </div>
                    <div className="rounded-2xl bg-gray-50 p-4 border border-gray-100">
                      <div className="text-xs font-bold text-gray-500">总数</div>
                      <div className="text-xl font-extrabold text-gray-900 mt-1">{batchDetail.total}</div>
                    </div>
                    <div className="rounded-2xl bg-emerald-50 p-4 border border-emerald-100">
                      <div className="text-xs font-bold text-emerald-700">成功</div>
                      <div className="text-xl font-extrabold text-emerald-700 mt-1">{batchDetail.success}</div>
                    </div>
                    <div className="rounded-2xl bg-red-50 p-4 border border-red-100">
                      <div className="text-xs font-bold text-red-700">失败</div>
                      <div className="text-xl font-extrabold text-red-700 mt-1">{batchDetail.failed}</div>
                    </div>
                    <div className="rounded-2xl bg-blue-50 p-4 border border-blue-100">
                      <div className="text-xs font-bold text-blue-700">等待</div>
                      <div className="text-xl font-extrabold text-blue-700 mt-1">{batchDetail.pending}</div>
                    </div>
                  </div>

                  <div className="max-h-[420px] overflow-y-auto rounded-2xl border border-gray-100">
                    <table className="w-full text-left text-sm">
                      <thead className="sticky top-0 bg-white text-xs text-gray-400 border-b border-gray-100">
                        <tr>
                          <th className="px-4 py-3">行号</th>
                          <th className="px-4 py-3">状态</th>
                          <th className="px-4 py-3">标题</th>
                          <th className="px-4 py-3">类目策略</th>
                          <th className="px-4 py-3">商品ID</th>
                          <th className="px-4 py-3">错误原因</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-gray-50">
                        {batchDetail.rows.map(/* 当前回调处理集合中的单个元素。 */ row => (
                          <tr key={row.id} className="hover:bg-gray-50">
                            <td className="px-4 py-3 font-mono text-xs">{row.row_no}</td>
                            <td className="px-4 py-3">
                              <span className={`inline-flex px-2 py-1 rounded-lg border text-xs font-extrabold ${batchStatusClass(row.status)}`}>
                                {batchStatusText(row.status)}
                              </span>
                            </td>
                            <td className="px-4 py-3 font-bold text-gray-900 max-w-[260px] truncate">{row.title}</td>
                            <td className="px-4 py-3 text-xs text-gray-600 min-w-[150px]">
                              <div className="font-bold text-gray-800">{row.category?.cat_name || '自动识别'}</div>
                              <div className="font-mono text-gray-400">{row.category?.cat_id || '失败后使用电子资料'}</div>
                            </td>
                            <td className="px-4 py-3 text-xs font-mono">
                              {row.item_url ? <a href={row.item_url} target="_blank" rel="noreferrer" className="text-blue-600 hover:underline">{row.item_id}</a> : (row.item_id || '-')}
                            </td>
                            <td className="px-4 py-3 text-red-600 text-xs max-w-[340px]">{row.error_message || '-'}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}
            </div>

            <div className="modal-footer">
              {batchPhase === 'upload' && (
                <button disabled={batchLoading || !batchFile || !selectedAccount} onClick={handlePreviewBatch} className="w-full ios-btn-primary px-6 py-3.5 rounded-xl font-bold flex items-center justify-center gap-2 disabled:opacity-50">
                  <RefreshCw className={`w-4 h-4 ${batchLoading ? 'animate-spin' : ''}`} />
                  {batchLoading ? '正在预检...' : '开始预检'}
                </button>
              )}
              {batchPhase === 'preview' && batchPreview && (
                <div className="flex gap-3 w-full">
                  <button disabled={batchLoading} onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => void abandonBatchPreview()} className="flex-1 px-6 py-3.5 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-800 font-bold">
                    返回修改
                  </button>
                  <button disabled={batchLoading || batchPreview.valid <= 0} onClick={handleStartBatch} className="flex-1 ios-btn-primary px-6 py-3.5 rounded-xl font-bold flex items-center justify-center gap-2 disabled:opacity-50">
                    <PackagePlus className="w-4 h-4" />
                    {batchLoading ? '启动中...' : `确认发布 ${batchPreview.valid} 个商品`}
                  </button>
                </div>
              )}
              {(batchPhase === 'running' || batchPhase === 'done') && batchDetail && (
                <div className="flex gap-3 w-full">
                  {batchDetail.status === 'running' ? (
                    <button disabled={batchLoading} onClick={handleCancelBatch} className="flex-1 px-6 py-3.5 rounded-xl bg-contrast text-on-contrast hover:bg-contrast/90 font-bold">
                      取消任务
                    </button>
                  ) : batchDetail.status === 'canceling' ? (
                    <button disabled className="flex-1 px-6 py-3.5 rounded-xl bg-amber-100 text-amber-800 font-bold">
                      正在保存远端结果并安全取消…
                    </button>
                  ) : (
                    <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => window.open(`/api/v1/items/publish-batches/${batchDetail.id}/result.csv`, '_blank')} className="flex-1 px-6 py-3.5 rounded-xl bg-contrast text-on-contrast hover:bg-contrast/90 font-bold">
                      下载结果
                    </button>
                  )}
                  {batchDetail.retryable > 0 && !['running', 'canceling'].includes(batchDetail.status) && (
                    <button disabled={batchLoading} onClick={handleRetryBatchFailed} className="flex-1 ios-btn-primary px-6 py-3.5 rounded-xl font-bold flex items-center justify-center gap-2">
                      <RefreshCw className={`w-4 h-4 ${batchLoading ? 'animate-spin' : ''}`} />
                      重试失败项
                    </button>
                  )}
                  {!['running', 'canceling'].includes(batchDetail.status) && (
                    <button onClick={/* 当前回调处理用户交互或异步状态变化。 */ () => { void closeBatchModal(); void loadItems(); void loadShippingRules(); }} className="flex-1 px-6 py-3.5 rounded-xl bg-gray-100 hover:bg-gray-200 text-gray-800 font-bold">
                      完成
                    </button>
                  )}
                </div>
              )}
            </div>
          </div>
        </div>
      , document.body)}

      <ManualLocationPicker
        open={manualLocationTarget !== null}
        onClose={/* manualLocationCloseAction 关闭手动地点弹窗并释放高德查询。 */ () => setManualLocationTarget(null)}
        onConfirm={confirmManualLocation}
      />
      {ItemAISettingsModal && itemAISettingsTarget && (
        <Suspense fallback={null}>
          <ItemAISettingsModal
            item={itemAISettingsTarget}
            open
            onClose={/* itemAISettingsCloseHandler 关闭商品级 AI 配置弹窗。 */ () => setItemAISettingsTarget(null)}
            onSaved={handleItemAISettingsSaved}
          />
        </Suspense>
      )}
      {ItemStockModal && itemStockTarget && (
        <Suspense fallback={null}>
          <ItemStockModal
            item={itemStockTarget}
            open
            onClose={/* itemStockCloseHandler 关闭库存调整弹窗。 */ () => setItemStockTarget(null)}
          />
        </Suspense>
      )}
    </div>
  );
};

export default ItemList;

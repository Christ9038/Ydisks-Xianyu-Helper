import React,{ lazy,Suspense,useEffect,useState } from 'react';
import type { Item } from '../features/items/api';
import Sidebar from '../../shared/ui/Sidebar';
import MobileNav from './MobileNav';
import { useThemePreference } from '../../shared/browser/useThemePreference';
import { requestChatAccount } from '../../shared/browser/chatAccountTarget';
import { useChatTitleNotification } from '../features/chat/titleNotification';
import { getHealth } from '../features/system/api';
import { useLatestRelease } from '../features/system/releaseCheck';
import type { BuildInfo } from '../features/system/types';
import type { ChatDeepLink } from '../router/routes';

// DeliveryRuleTarget 描述商品页跳转到自动化规则页时需要携带的目标信息。
export interface DeliveryRuleTarget {
  // cookieId 表示目标闲鱼账号标识。
  cookieId: string;
  // itemId 表示目标商品标识。
  itemId: string;
  // requestId 用于区分连续发起的跳转请求。
  requestId: number;
}

// AuthenticatedShellProps 描述认证后应用壳需要的导航、权限和联动回调。
export interface AuthenticatedShellProps {
  // activeTab 表示当前正在展示的业务页面标识。
  activeTab: string;
  // isAdmin 表示当前会话是否拥有管理员权限。
  isAdmin: boolean;
  // collapsed 表示侧边栏是否处于折叠状态。
  collapsed: boolean;
  // deliveryRuleTarget 表示待传递给规则页的商品发货目标。
  deliveryRuleTarget?: DeliveryRuleTarget;
  // chatDeepLink 表示 URL 通知深链指定的一次性聊天账号与会话目标。
  chatDeepLink?: ChatDeepLink;
  // onToggleCollapsed 负责切换侧边栏折叠状态。
  onToggleCollapsed: () => void;
  // onNavigate 负责切换业务页面并同步外部路由。
  onNavigate: (tab: string) => void;
  // onLogout 负责注销当前会话并清理认证状态。
  onLogout: () => void;
  // onConfigureDelivery 负责接收商品页发起的规则配置目标。
  onConfigureDelivery: (target: DeliveryRuleTarget) => void;
  // onDeliveryTargetHandled 负责确认规则页已经消费跳转目标。
  onDeliveryTargetHandled: () => void;
}

// Dashboard 是按需加载的仪表盘页面，避免首屏同步载入图表依赖。
const Dashboard = lazy(/* Dashboard 页面按路由激活时加载。 */ () => import('../features/dashboard/pages/Dashboard'));
// AccountList 是按需加载的账号管理页面，避免未访问时载入账号弹窗和二维码代码。
const AccountList = lazy(/* AccountList 页面按路由激活时加载。 */ () => import('../features/accounts/pages/AccountList'));
// AccountAutomationModal 在首次打开账号自动任务时按需加载，保持账号页主分片在预算内。
const AccountAutomationModal = lazy(/* 账号自动任务弹窗随账号页面按需加载。 */ () => import('../features/accounts/components/AccountAutomationModal'));
// AccountEditModal 在账号页面首次打开编辑时按需加载，保持账号页主分片在预算内。
const AccountEditModal = lazy(/* 账号编辑弹窗随账号页面按需加载。 */ () => import('../features/accounts/components/AccountEditModal').then(/* module 提供账号编辑弹窗的具名导出。 */ module => ({ default: module.AccountEditModal })));
// OrderList 是按需加载的订单页面，避免首屏载入订单导入与刷新代码。
const OrderList = lazy(/* OrderList 页面按路由激活时加载。 */ () => import('../features/orders/pages/OrderList'));
// OwnershipReviewSection 在订单详情首次打开时按需加载，保持订单页主分片在预算内。
const OwnershipReviewSection = lazy(/* 归属复核区块随订单详情按需加载。 */ () => import('../features/orders/components/OwnershipReviewSection').then(/* module 提供归属复核区块的具名导出。 */ module => ({ default: module.OwnershipReviewSection })));
// ReviewGiftSection 在打开已完成订单详情时按需加载，保持订单页主分片在预算内。
const ReviewGiftSection = lazy(/* 补发评价赠品区块随订单详情按需加载。 */ () => import('../features/orders/components/ReviewGiftSection').then(/* module 提供补发评价赠品区块的具名导出。 */ module => ({ default: module.ReviewGiftSection })));
// SalesStats 是按需加载的销售统计页面，避免首屏载入图表代码。
const SalesStats = lazy(/* SalesStats 页面按路由激活时加载。 */ () => import('../features/sales/pages/SalesStats'));
// CardList 是按需加载的卡密页面，避免首屏载入卡密批量处理代码。
const CardList = lazy(/* CardList 页面按路由激活时加载。 */ () => import('../features/cards/pages/CardList'));
// ItemList 是按需加载的商品页面，避免首屏载入商品发布编辑器代码。
const ItemList = lazy(/* ItemList 页面按路由激活时加载。 */ () => import('../features/items/pages/ItemList'));
// PublishSpecsEditor 在商品页面中按需加载，保持规格编辑器与商品主分片解耦。
const PublishSpecsEditor = lazy(/* 规格编辑器随商品页面路由加载。 */ () => import('../../shared/ui/publish/PublishSpecsEditor').then(/* module 提供规格编辑器的具名导出。 */ module => ({ default: module.PublishSpecsEditor })));
// PublishImagesEditor 在商品页面中按需加载，避免图片编辑交互增大商品主分片。
const PublishImagesEditor = lazy(/* 图片编辑器随商品页面路由加载。 */ () => import('../features/items/components/PublishImagesEditor').then(/* module 提供图片编辑器的具名导出。 */ module => ({ default: module.PublishImagesEditor })));
// ItemAISettingsModal 在商品页面中按需加载，保持商品主分片在预算内。
const ItemAISettingsModal = lazy(/* 商品 AI 弹窗随商品页面路由加载。 */ () => import('../features/items/components/ItemAISettingsModal').then(/* module 提供商品 AI 弹窗的具名导出。 */ module => ({ default: module.ItemAISettingsModal })));
// ItemExportButton 在商品页面中按需加载，保持商品主分片在预算内。
const ItemExportButton = lazy(/* 商品导出按钮随商品页面路由加载。 */ () => import('../features/items/components/ItemExportButton').then(/* module 提供商品导出按钮的具名导出。 */ module => ({ default: module.ItemExportButton })));
// ItemTable 是商品页列表视图表格，切到列表视图时才渲染。
const ItemTable = lazy(/* 商品列表表格随商品页面路由加载。 */ () => import('../features/items/components/ItemTable'));
// ItemGroupToolbar、AddToGroupDialog 是商品分组管理界面，保持商品主分片在预算内。
const ItemGroupToolbar = lazy(/* 分组标签栏随商品页面路由加载。 */ () => import('../features/items/components/ItemGroupToolbar'));
const AddToGroupDialog = lazy(/* 添加商品弹窗在打开时加载。 */ () => import('../features/items/components/AddToGroupDialog'));
// ItemStockModal 在商品页面中按需加载，保持商品主分片在预算内。
const ItemStockModal = lazy(/* 商品库存弹窗随商品页面路由加载。 */ () => import('../features/items/components/ItemStockModal').then(/* module 提供商品库存弹窗的具名导出。 */ module => ({ default: module.ItemStockModal })));
// LibraryImagePicker 供商品页单品发布按需使用，图片库代码仅在打开选择器时加载。
const LibraryImagePicker = lazy(/* 图片库选择器随商品页面路由按需加载。 */ () => import('../features/library/components/LibraryImagePicker'));
// ResourceLibrary 是按需加载的本地资源库页面（商品模板与图片库）。
// OrderShipHost 供聊天页对待发货订单直接发货，仅在首次点击发货时加载。
const OrderShipHost = lazy(/* 发货弹窗随首次发货操作按需加载。 */ () => import('../features/orders/components/OrderShipHost'));
// LibraryImageChooser 供规则、卡密、发货模板和聊天页单选图片库图片，仅在打开选择器时加载。
const LibraryImageChooser = lazy(/* 图片库单选器随使用它的页面按需加载。 */ () => import('../features/library/components/LibraryImageChooser'));

// CardCreateDialog 是“新建卡密”弹窗，经应用壳注入资源库与规则页，使其能在选择卡密处就地新建，且 feature 之间不互相导入。
const CardCreateDialog = lazy(/* 新建卡密弹窗在首次打开时按需加载。 */ () => import('../features/cards/components/CardCreateDialog'));

// PublishLocationField 与 PublishCategoryField 是商品管理发布使用的定位/手动选点与类目推荐字段，经应用壳注入资源库以避免特性之间互相导入。
// PublishLocationField 是按需加载的发货地字段。
const PublishLocationField = lazy(/* 发货地字段随资源库发布弹窗按需加载。 */ () => import('../features/items/components/PublishLocationField'));
// PublishCategoryField 是按需加载的类目字段。
const PublishCategoryField = lazy(/* 类目字段随资源库模板编辑器按需加载。 */ () => import('../features/items/components/PublishCategoryField'));
const ResourceLibrary = lazy(/* ResourceLibrary 页面按路由激活时加载。 */ () => import('../features/library/pages/ResourceLibrary'));
// Settings 是按需加载的系统设置页面，仅在管理员访问时加载。
const Settings = lazy(/* Settings 页面按路由激活时加载。 */ () => import('../features/settings/pages/Settings'));
/** AgentReplyPanel 经应用壳注入设置页，复用规则模块的个人配置表单，避免 feature 相互导入。 */
const AgentReplyPanel = lazy(/* 个人配置仅在相应页面使用时加载。 */ () => import('../features/rules/components/AgentReplyPanel'));
// APIAccessTokensPage 是独立路由页面，令牌管理代码仅在用户进入 API 管理时下载。
const APIAccessTokensPage = lazy(/* 外部 API 管理页面按路由激活时加载。 */ () => import('../features/settings/pages/APIAccessTokensPage'));
// Rules 是按需加载的自动化规则页面，避免首屏载入规则编辑器代码。
const Rules = lazy(/* Rules 页面按路由激活时加载。 */ () => import('../features/rules/pages/Rules'));
// AutomationAuditPanel 是规则日志面板，仅在规则页打开“规则日志”页签时才下载，避免撑大规则页分片。
const AutomationAuditPanel = lazy(/* 规则日志面板随规则页签按需加载。 */ () => import('../features/rules/components/AutomationAuditPanel'));
// ItemGroupPanel 是商品分组 Agent 配置区块，仅在规则页打开“Agent 回复”页签时下载。
const ItemGroupPanel = lazy(/* 分组 Agent 配置随规则页签按需加载。 */ () => import('../features/rules/components/ItemGroupPanel'));
// DeliveryTemplates 是按需加载的发货模板管理页面。
const DeliveryTemplates = lazy(/* DeliveryTemplates 页面按路由激活时加载。 */ () => import('../features/delivery-templates/pages/DeliveryTemplates'));
// Notifications 是按需加载的通知页面，避免首屏载入通知配置代码。
const Notifications = lazy(/* Notifications 页面按路由激活时加载。 */ () => import('../features/notifications/pages/Notifications'));
const SecurityCenter = lazy(/* SecurityCenter 页面按路由激活时加载。 */ () => import('../features/security/pages/SecurityCenter'));
// FeishuBindingPanel 是新建渠道弹窗里“飞书 → 扫码授权”的交互，仅在用户选择该连接方式后才下载，避免撑大通知页分片。
const FeishuBindingPanel = lazy(/* FeishuBindingPanel 在用户选择扫码授权连接方式时加载。 */ () => import('../features/notifications/components/FeishuBindingPanel').then(/* module 提供扫码绑定面板的具名导出。 */ module => ({ default: module.FeishuBindingPanel })));
// Chat 是按需加载的聊天页面，避免未访问时载入聊天历史和 WebSocket 视图。
const Chat = lazy(/* Chat 页面按路由激活时加载。 */ () => import('../features/chat/pages/Chat'));
// RuntimeLogs 是按需加载的运行日志页面，仅在管理员访问时加载，避免普通用户下载诊断代码。
const RuntimeLogs = lazy(/* RuntimeLogs 页面按路由激活时加载。 */ () => import('../features/logs/pages/RuntimeLogs'));

// PageLoading 展示路由页面代码加载期间的统一占位状态。
const PageLoading: React.FC = () => (
  <div className="flex min-h-[24rem] items-center justify-center" role="status" aria-label="正在加载页面">
    <div className="h-8 w-8 animate-spin rounded-full border-4 border-brand/20 border-t-brand" />
  </div>
);

// AppContentProps 描述页面组合器接收的路由和跨页面联动状态。
export interface AppContentProps {
  // activeTab 表示当前需要渲染的业务页面标识。
  activeTab: string;
  // isAdmin 表示当前会话是否允许访问管理员页面。
  isAdmin: boolean;
  // deliveryRuleTarget 表示商品页传递给规则页的目标信息。
  deliveryRuleTarget?: DeliveryRuleTarget;
  // chatDeepLink 表示 URL 通知深链指定的一次性聊天账号与会话目标。
  chatDeepLink?: ChatDeepLink;
  // onConfigureDelivery 负责接收商品页面发起的规则配置目标。
  onConfigureDelivery: (target: DeliveryRuleTarget) => void;
  // onDeliveryTargetHandled 负责确认规则页已经消费跳转目标。
  onDeliveryTargetHandled: () => void;
  // onNavigateToItems 在模板批次启动后跳转到商品页查看批量铺货进度。
  onNavigateToItems?: () => void;
  // onNavigateToLibrary 在商品页保存模板后经应用路由进入资源库。
  onNavigateToLibrary?: () => void;
  // onOpenChat 负责在账号页点击“进入聊天”时记录目标账号并切换到聊天页。
  onOpenChat: (accountID: string) => void;
}

// AppContent 按当前导航标识选择业务页面，并隔离页面代码的动态加载边界。
export const AppContent: React.FC<AppContentProps> = ({
  activeTab,
  isAdmin,
  deliveryRuleTarget,
  chatDeepLink,
  onConfigureDelivery,
  onDeliveryTargetHandled,
  onNavigateToItems,
  onNavigateToLibrary,
  onOpenChat,
}) => {
  // handleConfigureDelivery 将商品页面对象转换成路由壳使用的最小联动载荷。
  const handleConfigureDelivery = (item /* item 表示用户选择的商品。 */: Item) => {
    onConfigureDelivery({
      cookieId: item.cookie_id,
      itemId: item.item_id,
      requestId: Date.now(),
    });
  };

  // renderPage 根据当前页面标识选择唯一的业务页面组件。
  const renderPage = () => {
    switch (activeTab) {
      case 'dashboard': return <Dashboard />;
      case 'accounts': return <AccountList accountEditModal={AccountEditModal} accountAutomationModal={AccountAutomationModal} onOpenChat={onOpenChat} />;
      case 'chat': return <Chat libraryImageChooser={LibraryImageChooser} orderShipHost={OrderShipHost} initialChatLink={chatDeepLink} />;
      case 'orders': return <OrderList ownershipReviewSection={OwnershipReviewSection} reviewGiftSection={ReviewGiftSection} />;
      case 'sales': return <SalesStats />;
      case 'cards': return <CardList libraryImageChooser={LibraryImageChooser} />;
      case 'items': return <ItemList onConfigureDelivery={handleConfigureDelivery} onOpenLibrary={onNavigateToLibrary} itemTable={ItemTable} itemGroupToolbar={ItemGroupToolbar} addToGroupDialog={AddToGroupDialog} publishSpecsEditor={PublishSpecsEditor} publishImagesEditor={PublishImagesEditor} itemAISettingsModal={ItemAISettingsModal} itemStockModal={ItemStockModal} libraryImagePicker={LibraryImagePicker} itemExportButton={ItemExportButton} />;
      case 'rules': return <Rules
        initialDeliveryTarget={deliveryRuleTarget}
        onDeliveryTargetHandled={onDeliveryTargetHandled}
        auditPanel={AutomationAuditPanel}
        itemGroupPanel={ItemGroupPanel}
        libraryImageChooser={LibraryImageChooser}
        cardCreateDialog={CardCreateDialog}
      />;
      case 'delivery-templates': return <DeliveryTemplates libraryImageChooser={LibraryImageChooser} />;
      case 'library': return <ResourceLibrary onBatchStarted={onNavigateToItems} locationField={PublishLocationField} categoryField={PublishCategoryField} cardCreateDialog={CardCreateDialog} libraryImageChooser={LibraryImageChooser} />;
      case 'notifications': return <Notifications isAdmin={isAdmin} feishuBindingPanel={FeishuBindingPanel} />;
      case 'security': return <SecurityCenter />;
      case 'logs': return isAdmin ? <RuntimeLogs /> : <Dashboard />;
      case 'settings': return isAdmin ? <Settings globalAgentPanel={<AgentReplyPanel accountID="" personal />} /> : <Dashboard />;
      case 'api-access': return <APIAccessTokensPage />;
      default: return <Dashboard />;
    }
  };

  return (
    <Suspense fallback={<PageLoading />}>
      {renderPage()}
    </Suspense>
  );
};

// AuthenticatedShell 组合认证后的侧边栏、主内容区域和页面动态加载边界。
const AuthenticatedShell: React.FC<AuthenticatedShellProps> = ({
  activeTab,
  isAdmin,
  collapsed,
  deliveryRuleTarget,
  chatDeepLink,
  onToggleCollapsed,
  onNavigate,
  onLogout,
  onConfigureDelivery,
  onDeliveryTargetHandled,
}) => {
  // buildInfo 保存壳层加载的公开构建版本，侧边栏保持为无请求的共享展示组件。
  const [buildInfo, setBuildInfo] = useState<BuildInfo>({ version: 'dev', commit: 'unknown' });
  // latestVersion 是 GitHub 上高于当前运行版本的最新 Release 标签，仅用于提示。
  const latestVersion = useLatestRelease(buildInfo.version);
  // displayBuildInfo 把更新提示附加到传给导航组件的版本信息上。
  const displayBuildInfo = { ...buildInfo, latestVersion };
  // hasUnreadChatMessage 保存侧边栏在线聊天入口的服务端/实时聚合未读状态，不因导航动作改变。
  const { hasUnreadChatMessage } = useChatTitleNotification();

  useEffect(/* effect 在壳层挂载时读取版本信息，并在卸载时中止尚未完成的请求。 */ () => {
    // controller 取消壳层卸载后不再需要的健康检查请求。
    const controller = new AbortController();
    getHealth({ signal: controller.signal })
      .then(/* response 是健康接口返回的公开构建标识。 */ response => setBuildInfo({
        version: String(response.version || 'dev'),
        commit: String(response.commit || 'unknown'),
      }))
      .catch(/* error 是健康检查失败原因，取消请求不需要改变默认展示版本。 */ error => {
        if (error instanceof DOMException && error.name === 'AbortError') return;
      });
    return /* cleanup 在壳层卸载时释放健康检查请求。 */ () => controller.abort();
  }, []);

  // themePreference 与 cycleThemePreference 是主题偏好及切换回调，主题同步到 <html> 由 Hook 完成。
  const { preference: themePreference, cyclePreference: cycleThemePreference } = useThemePreference();

  // handleOpenChatAccount 由账号页“进入聊天”点击触发，写入一次性目标账号后切换到聊天页。
  const handleOpenChatAccount = (accountID /* accountID 是用户希望进入聊天时优先选中的账号标识。 */: string): void => {
    requestChatAccount(accountID);
    onNavigate('chat');
  };

  return (
    <div className="flex min-h-screen bg-canvas text-ink">
    {/* 侧边栏只在 lg 及以上桌面宽度展示；移动端主导航改由底部导航承担。 */}
    <div className="hidden lg:block">
    <Sidebar
      activeTab={activeTab}
      isAdmin={isAdmin}
      collapsed={collapsed}
      onToggleCollapsed={onToggleCollapsed}
      onNavigate={onNavigate}
      onLogout={onLogout}
      buildInfo={displayBuildInfo}
      hasUnreadChatMessage={hasUnreadChatMessage}
      themePreference={themePreference}
      onCycleTheme={cycleThemePreference}
    />
    </div>

    <main className={`h-screen min-w-0 flex-1 overflow-x-hidden overflow-y-auto scroll-smooth transition-[margin] duration-300 ml-0 ${collapsed ? 'lg:ml-16' : 'lg:ml-64'} ${activeTab === 'chat' ? 'p-0 lg:p-4 xl:p-6' : 'p-4 pb-[calc(var(--mobile-nav-height)+env(safe-area-inset-bottom)+1rem)] md:p-8 md:pb-[calc(var(--mobile-nav-height)+env(safe-area-inset-bottom)+1rem)] lg:p-12 lg:pb-10'}`}>
      {/* 主内容区域的背景装饰不参与交互，避免遮挡业务页面。 */}
      <div className="fixed top-0 right-0 -z-10 h-[800px] w-[800px] pointer-events-none rounded-full bg-gradient-to-bl from-blue-50 to-transparent opacity-60 blur-[120px]" />

      <div className={`${activeTab === 'chat' ? 'mx-auto max-w-[1680px]' : 'mx-auto max-w-[1400px] lg:pb-10'}`}>
        <AppContent
          activeTab={activeTab}
          isAdmin={isAdmin}
          deliveryRuleTarget={deliveryRuleTarget}
          chatDeepLink={chatDeepLink}
          onConfigureDelivery={onConfigureDelivery}
          onDeliveryTargetHandled={onDeliveryTargetHandled}
          onNavigateToItems={/* 批次启动后进入商品页查看进度。 */ () => onNavigate('items')}
          onNavigateToLibrary={/* 模板保存后进入资源库查看。 */ () => onNavigate('library')}
          onOpenChat={handleOpenChatAccount}
        />
      </div>
    </main>

    {/* 移动端底部导航仅在 lg 以下渲染，复用壳层的未读状态、构建版本和会话回调。 */}
    <MobileNav
      activeTab={activeTab}
      isAdmin={isAdmin}
      buildInfo={displayBuildInfo}
      hasUnreadChatMessage={hasUnreadChatMessage}
      onNavigate={onNavigate}
      onLogout={onLogout}
      themePreference={themePreference}
      onCycleTheme={cycleThemePreference}
    />
    </div>
  );
};

export default AuthenticatedShell;

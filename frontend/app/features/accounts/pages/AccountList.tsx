import { Loader2,Pencil,QrCode,Trash2,User,Zap } from 'lucide-react';
import React,{ Suspense,useState } from 'react';
import { createPortal } from 'react-dom';
import { AccountDetail } from '../api';
import {
deleteAccount,
refreshAccountProfile,
updateAccountStatus,
} from '../api';
import { AccountAISettingsModal } from '../components/AccountAISettingsModal';
import { AccountCard } from '../components/AccountCard';
import { AccountDeleteDialog } from '../components/AccountDeleteDialog';
import { AccountQRCodeModal } from '../components/AccountQRCodeModal';
import { alertAccountFailure } from '../accountAutomationState';
import { useAccountsData } from '../hooks';
import { useAccountQRCodeLogin } from '../qrLogin';
import { useAccountSubmodules,type AccountModalType } from '../submoduleHooks';
import { AccountTransferModal } from '../proxies/AccountTransferModal';
import { useAccountProxies } from '../proxies/hooks';
import { ProxyFormModal } from '../proxies/ProxyFormModal';
import { DIRECT_TAB,ProxyTabs } from '../proxies/ProxyTabs';
import type { AccountProxyInput,ProxyChangeResult } from '../proxies/models';
import type { AccountEditForm,AccountListProps } from '../types';
import { PageHeader } from '../../../../shared/ui/PageHeader';

// EditModalLoading 是编辑弹窗分片下载期间的遮罩占位，避免点击“编辑”后界面无反馈。
const EditModalLoading: React.FC = () => (
  <div className="modal-overlay-centered" role="status" aria-label="正在加载编辑弹窗">
    <Loader2 className="w-8 h-8 animate-spin text-white" />
  </div>
);

// AccountList 渲染账号列表组件，并把应用壳注入的编辑弹窗和账号→聊天跳转回调转交给账号卡片。
const AccountList: React.FC<AccountListProps> = ({ accountEditModal: AccountEditModal, accountAutomationModal: AccountAutomationModal, onOpenChat }) => {
  // accountData 保存账号列表及其加载控制器。
  const { accounts, setAccounts, loading, loadAccounts } = useAccountsData();
  // accountSearch 保存列表过滤关键词。
  const [accountSearch, setAccountSearch] = useState('');
  // refreshingProfileId 保存正在刷新资料的账号 ID。
  const [refreshingProfileId, setRefreshingProfileId] = useState<string>('');
  // deletingAccountId 保存正在删除的账号 ID。
  const [deletingAccountId, setDeletingAccountId] = useState<string>('');
  // deleteDialogAccount 保存待确认删除的账号。
  const [deleteDialogAccount, setDeleteDialogAccount] = useState<AccountDetail | null>(null);
  // deleteError 保存删除失败提示。
  const [deleteError, setDeleteError] = useState('');
  // activeModal 保存当前打开的账号配置弹窗。
  const [activeModal, setActiveModal] = useState<AccountModalType>(null);
  // editingAccount 保存当前编辑账号。
  const [editingAccount, setEditingAccount] = useState<AccountDetail | null>(null);
  // taskAccount 保存当前打开自动化任务弹窗的账号。
  const [taskAccount, setTaskAccount] = useState<AccountDetail | null>(null);

  // proxyState 保存代理列表及其变更动作。
  const proxyState = useAccountProxies();
  // activeTab 是当前选中的标签页：DIRECT_TAB 为直连，其余为代理 ID。
  const [activeTab, setActiveTab] = useState<number>(DIRECT_TAB);
  // proxyModal 是代理表单弹窗状态：'create' 新建，数字为编辑的代理 ID，null 关闭。
  const [proxyModal, setProxyModal] = useState<'create' | number | null>(null);
  // transferAccount 是待转移代理的账号。
  const [transferAccount, setTransferAccount] = useState<AccountDetail | null>(null);
  // proxyBusy 表示代理相关请求是否进行中；proxyError 是其失败提示；proxyNotice 是成功后的提示（含重启失败账号）。
  const [proxyBusy, setProxyBusy] = useState(false);
  // proxyError 是代理操作失败提示。
  const [proxyError, setProxyError] = useState('');
  // proxyNotice 是代理操作成功提示。
  const [proxyNotice, setProxyNotice] = useState('');
  // testingProxyId 是正在检测连通性的代理。
  const [testingProxyId, setTestingProxyId] = useState<number | null>(null);

  // 编辑表单状态。
  // editForm 保存编辑弹窗中的账号草稿。
  const [editForm, setEditForm] = useState<AccountEditForm>({
    remark: '',
    cookie: '',
    auto_confirm: false,
    auto_consign: false,
    auto_bargain: false,
    auto_relist: false,
    consign_proof_mode: 'delivery',
    consign_proof_text: '',
    manual_takeover_minutes: 0,
    manual_takeover_scope: 'ai',
    reply_merge_seconds: 3,
    pause_duration: 0,
    username: '',
    login_password: '',
    show_browser: false,
    showLoginPassword: false,
    clear_password: false,
  });

  // accountSubmodules 集中管理编辑弹窗的长登录、通知绑定、AI 和密码登录状态。
  const accountSubmodules = useAccountSubmodules({
    editingAccount,
    setEditingAccount,
    setActiveModal,
    editForm,
    setEditForm,
    loadAccounts,
  });
  // submoduleHandlers 保存编辑弹窗子模块的状态和事件处理函数。
  const {
    longLogin,
    notifChannels,
    selectedChannelIds,
    bindingsLoaded,
    bindingsLoading,
    bindingsLoadError,
    aiSettings,
    saving,
    passwordLoginView,
    setAiSettings,
    setBindingsDirty,
    openEditModal,
    closeEditModal,
    openAIModal,
    closeAIModal,
    loadNotificationBindings,
    toggleNotificationChannel,
    handleLongLoginToggle,
    handleSaveAISettings,
    handleSaveEdit,
    handleRestartPause,
    handlePasswordLogin,
    handleCancelPasswordLogin,
  } = accountSubmodules;

  // qrLogin 集中管理二维码弹窗状态、轮询、风控验证和异步资源收束。
  const qrLogin = useAccountQRCodeLogin({ onLoginSuccess: /* 扫码会改变账号与代理的绑定，两份列表必须一起刷新，否则新账号会显示在错误的标签页。 */ async () => { await Promise.all([loadAccounts(), proxyState.reload()]); } });
  // qrViewState 解构二维码弹窗向页面展示和触发操作所需的最小状态。
  const {
    showQRModal,
    qrCodeUrl,
    qrStatus,
    qrErrorMessage,
    verificationScreenshot,
    faceQrUrl,
    qrReauthTarget,
    qrFlow,
    startQRLogin,
    startCredentialVerification,
    closeQRModal,
  } = qrLogin;

  // describeChange 把代理变更结果转成提示：重启失败的账号必须让用户看到。
  const describeChange = (result: ProxyChangeResult, done: string): string =>
    result.routesPending
      ? `${done}，但出站路由刷新失败，受影响账号已暂停出站（不会直连），系统会自动重试`
      : result.restartFailures.length > 0
      ? `${done}，但 ${result.restartFailures.length} 个账号重启失败并已停用：${result.restartFailures.map(/* failure 是单个重启失败项。 */ failure => `${failure.accountId}（${failure.message}）`).join('；')}`
      : done;

  // runProxyAction 统一处理代理请求的忙碌态、错误和成功后的收尾；返回是否成功。
  const runProxyAction = async (/* action 执行具体代理请求并返回成功提示。 */ action: () => Promise<string>): Promise<boolean> => {
    setProxyBusy(true);
    setProxyError('');
    setProxyNotice('');
    try {
      // message 是本次代理操作的成功提示。
      const message = await action();
      setProxyNotice(message);
      await loadAccounts();
      return true;
    } catch (/* failure 是代理请求失败原因，仅转换为界面提示。 */ failure) {
      setProxyError(failure instanceof Error ? failure.message : '操作失败，请稍后重试');
      return false;
    } finally {
      setProxyBusy(false);
    }
  };

  // submitProxy 保存新建或编辑的代理；新建成功后切换到新标签页。
  const submitProxy = async (input: AccountProxyInput) => {
    if (proxyModal === null) return;
    // editingId 是被编辑的代理 ID，新建时为 null。
    const editingId = proxyModal === 'create' ? null : proxyModal;
    // createdId 记录新建成功后的代理 ID，用于切换标签页。
    let createdId: number | undefined;
    // ok 表示保存是否成功。
    const ok = await runProxyAction(/* 新建或更新代理并返回提示。 */ async () => {
      if (editingId === null) {
        // result 是创建结果。
        const result = await proxyState.create(input);
        createdId = result.proxy?.id;
        return describeChange(result, '代理已创建');
      }
      return describeChange(await proxyState.update(editingId, input), '代理已更新');
    });
    if (!ok) return;
    setProxyModal(null);
    if (createdId !== undefined) setActiveTab(createdId);
  };

  // submitTransfer 把账号转移到目标代理（null 为直连）；成功后跟随到目标标签页。
  const submitTransfer = async (proxyId: number | null) => {
    if (!transferAccount) return;
    // accountId 是被转移的账号。
    const accountId = transferAccount.id;
    // ok 表示转移是否成功。
    const ok = await runProxyAction(/* 转移账号并返回提示。 */ async () => describeChange(await proxyState.assign([accountId], proxyId), '账号已转移'));
    if (!ok) return;
    setTransferAccount(null);
    setActiveTab(proxyId ?? DIRECT_TAB);
  };

  // removeActiveProxy 删除当前标签页的代理；非空时服务端返回 409，提示先转移账号。
  const removeActiveProxy = async () => {
    if (!activeProxy) return;
    if (activeProxy.accountIds.length > 0) {
      setProxyError('代理下仍有账号，请先把账号转移到其他标签页');
      return;
    }
    if (!window.confirm(`确认删除代理“${activeProxy.name}”？`)) return;
    // deletedId 是被删除的代理 ID。
    const deletedId = activeProxy.id;
    // ok 表示删除是否成功。
    const ok = await runProxyAction(/* 删除代理并返回提示。 */ async () => { await proxyState.remove(deletedId); return '代理已删除'; });
    if (ok) setActiveTab(DIRECT_TAB);
  };

  // testActiveProxy 手动检测当前代理的连通性。
  const testActiveProxy = async () => {
    if (!activeProxy) return;
    setTestingProxyId(activeProxy.id);
    setProxyError('');
    setProxyNotice('');
    try {
      // tested 是带最新检测结果的代理。
      const tested = await proxyState.test(activeProxy.id);
      setProxyNotice(tested.lastCheck.ok ? `连通正常，出口 IP ${tested.lastCheck.ip}（${tested.lastCheck.latencyMs}ms）` : `连通失败：${tested.lastCheck.error || '未知错误'}`);
    } catch (/* failure 是检测请求失败原因。 */ failure) {
      setProxyError(failure instanceof Error ? failure.message : '检测失败，请稍后重试');
    } finally {
      setTestingProxyId(null);
    }
  };

  // handleToggle 切换账号启用状态。
  const handleToggle = async (id: string, currentStatus: boolean) => {
    try {
      await updateAccountStatus(id, !currentStatus);
    } catch (/* error 是启停请求失败原因，仅转换为界面提示。 */ error) {
      alertAccountFailure('切换账号状态失败', error);
    }
    await loadAccounts();
  };

  // openDeleteDialog 打开账号删除确认框。
  const openDeleteDialog = (account: AccountDetail) => {
    if (deletingAccountId) return;
    setDeleteError('');
    setDeleteDialogAccount(account);
  };

  // closeDeleteDialog 关闭账号删除确认框。
  const closeDeleteDialog = () => {
    if (deletingAccountId) return;
    setDeleteError('');
    setDeleteDialogAccount(null);
  };

  // confirmDeleteAccount 执行账号删除并刷新列表状态。
  const confirmDeleteAccount = async () => {
    // account 保存当前确认删除的账号。
    const account = deleteDialogAccount;
    if (!account || deletingAccountId) return;
    setDeletingAccountId(account.id);
    setDeleteError('');
    try {
      await deleteAccount(account.id);
      setAccounts(/* 当前回调处理集合中的单个元素。 */ current => current.filter(/* 当前回调处理集合中的单个元素。 */ item => item.id !== account.id));
      setDeleteDialogAccount(null);
      void proxyState.reload();
    } catch (/* error 保存账号删除请求的失败原因，仅转换为界面提示。 */ error: any) {
      console.error('删除账号失败:', error);
      setDeleteError(error?.message || '删除账号失败，请稍后重试');
    } finally {
      setDeletingAccountId('');
    }
  };

  // handleRefreshProfile 刷新账号资料并同步列表。
  const handleRefreshProfile = async (account: AccountDetail) => {
    setRefreshingProfileId(account.id);
    try {
      // res 保存资料刷新接口返回值。
      const res = await refreshAccountProfile(account.id);
      if (res?.profile_error) {
        alert('资料刷新失败：' + res.profile_error);
      }
      await loadAccounts();
    } catch (/* error 保存资料刷新请求的失败原因，仅转换为界面提示。 */ error: any) {
      console.error('刷新账号资料失败:', error);
      alert(error?.message || '刷新账号资料失败，请先重新授权该账号');
    } finally {
      setRefreshingProfileId('');
    }
  };
  // 代理标签页数据：账号归属完全由代理列表派生，不另存状态。
  // activeProxy 是当前选中的代理；标签页对应的代理被删除后自动视为直连。
  const activeProxy = proxyState.proxies.find(/* proxy 是当前代理。 */ proxy => proxy.id === activeTab);
  // currentTab 是实际生效的标签页。
  const currentTab = activeProxy ? activeProxy.id : DIRECT_TAB;
  // boundAccountIds 是已绑定到任一代理的账号集合；其余账号属于直连。
  const boundAccountIds = new Set(proxyState.proxies.flatMap(/* proxy 是当前代理。 */ proxy => proxy.accountIds));
  // qrProxyId 是扫码携带的代理标签页；代理列表加载失败时归属未知，不携带以免把代理账号误改绑为直连。
  const qrProxyId = proxyState.error ? undefined : currentTab;
  // tabAccounts 是当前标签页内的账号。
  const tabAccounts = accounts.filter(/* account 是当前账号。 */ account => (activeProxy ? activeProxy.accountIds.includes(account.id) : !boundAccountIds.has(account.id)));
  // directCount 是直连账号数量。
  const directCount = accounts.filter(/* account 是当前账号。 */ account => !boundAccountIds.has(account.id)).length;
  // accountLabel 返回账号展示名。
  const accountLabel = (account: AccountDetail) => account.nickname || account.remark || account.id;
  if (loading || proxyState.loading) return <div className="p-20 flex justify-center"><Loader2 className="w-8 h-8 text-brand animate-spin"/></div>;

  // filteredAccounts 过滤后的账号列表，负责当前功能中的对应处理。
  const filteredAccounts = tabAccounts.filter(/* 当前回调处理集合中的单个元素。 */ account => {
    // keyword 搜索关键词。
    const keyword = accountSearch.trim().toLowerCase();
    if (!keyword) return true;
    return [
      account.id,
      account.nickname,
      account.remark,
      account.username,
      account.runtime_message,
    ].some(/* 当前回调处理用户交互或异步状态变化。 */ value => (value || '').toLowerCase().includes(keyword));
  });

  return (
    <div className="min-w-0 space-y-8 animate-fade-in">
      <PageHeader title="账号管理" description="管理您的闲鱼授权账号及设置。建议给账号填写备注，便于多账号区分。">
        <div className="flex flex-col sm:flex-row gap-3">
          <input
            value={accountSearch}
            onChange={/* 当前回调处理用户交互或异步状态变化。 */ event => setAccountSearch(event.target.value)}
            placeholder="搜索昵称 / 备注 / 账号ID"
            className="ios-input px-4 py-3 rounded-2xl text-sm w-full sm:w-72"
          />
          <button
            onClick={/* 在当前标签页发起扫码，账号会绑定到该标签页的 IP。 */ () => startQRLogin(undefined, qrProxyId)}
            className="ios-btn-primary flex w-full items-center justify-center gap-2 px-6 py-3 rounded-2xl font-bold shadow-lg shadow-blue-200 transition-transform hover:scale-105 active:scale-95 sm:w-auto"
          >
            <QrCode className="w-5 h-5" />
            扫码添加新账号
          </button>
        </div>
      </PageHeader>

      {proxyState.error && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">代理列表加载失败：{proxyState.error}。在恢复前所有账号显示在“直连”标签页，请勿据此判断账号出口。</div>}
      <ProxyTabs proxies={proxyState.proxies} directCount={directCount} active={currentTab} onSelect={/* 切换标签页时清除上一次操作的提示，避免与新标签页内容矛盾。 */ tab => { setProxyNotice(''); setProxyError(''); setActiveTab(tab); }} onCreate={/* 打开新建代理弹窗。 */ () => { setProxyError(''); setProxyModal('create'); }} />
      {activeProxy && (
        <div className="flex flex-wrap items-center gap-3 rounded-2xl border border-gray-100 bg-white px-5 py-3 text-sm">
          <span className="font-bold">{activeProxy.scheme.toUpperCase()} {activeProxy.host}:{activeProxy.port}</span>
          <span className="text-gray-500">{activeProxy.lastCheck.checkedAt > 0 ? (activeProxy.lastCheck.ok ? `出口 IP ${activeProxy.lastCheck.ip}` : `上次检测失败：${activeProxy.lastCheck.error}`) : '尚未检测'}</span>
          <div className="ml-auto flex gap-2">
            <button type="button" onClick={/* 检测当前代理连通性。 */ () => void testActiveProxy()} disabled={testingProxyId !== null} className="ios-btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-bold disabled:opacity-50">{testingProxyId === activeProxy.id ? <Loader2 className="h-4 w-4 animate-spin" /> : <Zap className="h-4 w-4" />}测试连通性</button>
            <button type="button" onClick={/* 编辑当前代理。 */ () => { setProxyError(''); setProxyModal(activeProxy.id); }} aria-label="编辑代理" className="ios-btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-bold"><Pencil className="h-4 w-4" />编辑</button>
            <button type="button" onClick={/* 删除当前代理。 */ () => void removeActiveProxy()} disabled={proxyBusy} aria-label="删除代理" className="ios-btn-danger inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-bold disabled:opacity-50"><Trash2 className="h-4 w-4" />删除</button>
          </div>
        </div>
      )}
      {proxyNotice && <div role="status" className="rounded-xl border border-emerald-100 bg-emerald-50 px-4 py-3 text-sm text-emerald-800">{proxyNotice}</div>}
      {proxyError && proxyModal === null && transferAccount === null && <div role="alert" className="rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700">{proxyError}</div>}

      <div className="rounded-2xl border border-blue-100 bg-blue-50 px-5 py-4 text-sm text-blue-900 flex flex-col md:flex-row md:items-center md:justify-between gap-2">
        <div className="font-bold">当前显示 {filteredAccounts.length} / {tabAccounts.length} 个账号</div>
        <div className="text-blue-700">如果某个账号只显示 ID，点该账号右侧“刷新资料”；若刷新失败，先点二维码重新授权。</div>
      </div>

      {/* Account Grid */}
      <div className="grid grid-cols-1 gap-6">
        {filteredAccounts.map(/* 当前回调处理集合中的单个元素。 */ account => (
          <AccountCard
            key={account.id}
            account={account}
            refreshing={refreshingProfileId === account.id}
            deleting={deletingAccountId === account.id}
            onRefreshProfile={handleRefreshProfile}
            onReauthorize={/* 重新授权沿用账号当前所在标签页的代理，保证登录 IP 与运行 IP 一致。 */ target => startQRLogin(target, qrProxyId)}
            onVerify={/* 安全验证失败回退扫码时同样沿用当前标签页代理。 */ target => startCredentialVerification(target, qrProxyId)}
            onTransfer={/* 打开账号转移弹窗。 */ target => { setProxyError(''); setTransferAccount(target); }}
            onEdit={openEditModal}
            onAI={openAIModal}
            onTasks={setTaskAccount}
            onToggle={handleToggle}
            onDelete={openDeleteDialog}
            onOpenChat={onOpenChat}
          />
        ))}

        {tabAccounts.length === 0 && (<div className="ios-card p-12 text-center text-gray-500">{activeProxy ? '该代理下还没有账号：点击右上角扫码添加，或从其他标签页转移账号到这里。' : '暂无直连账号'}</div>)}
        {accounts.length === 0 && (
            <div className="ios-card p-12 text-center">
                <div className="w-20 h-20 bg-gray-100 rounded-full flex items-center justify-center mx-auto mb-4">
                    <User className="w-10 h-10 text-gray-400" />
                </div>
                <h3 className="text-lg font-bold text-gray-900">暂无账号</h3>
                <p className="text-gray-500 mt-1">请点击右上角扫码添加您的闲鱼账号</p>
            </div>
        )}
        {tabAccounts.length > 0 && filteredAccounts.length === 0 && (
            <div className="ios-card p-12 text-center">
                <h3 className="text-lg font-bold text-gray-900">没有匹配的账号</h3>
                <p className="text-gray-500 mt-1">换一个关键词搜索昵称、备注或账号ID。</p>
            </div>
        )}
      </div>

      {proxyModal !== null && (
        <ProxyFormModal
          key={String(proxyModal)}
          proxy={proxyModal === 'create' ? null : (proxyState.proxies.find(/* proxy 是当前代理。 */ item => item.id === proxyModal) ?? null)}
          candidates={accounts.map(/* account 是候选账号。 */ account => ({ id: account.id, label: accountLabel(account) }))}
          busy={proxyBusy}
          error={proxyError}
          onSubmit={submitProxy}
          onClose={/* 提交中不允许关闭。 */ () => { if (!proxyBusy) setProxyModal(null); }}
        />
      )}
      {transferAccount && (
        <AccountTransferModal
          accountLabel={accountLabel(transferAccount)}
          currentTab={currentTab}
          proxies={proxyState.proxies}
          busy={proxyBusy}
          error={proxyError}
          onSubmit={submitTransfer}
          onClose={/* 提交中不允许关闭。 */ () => { if (!proxyBusy) setTransferAccount(null); }}
        />
      )}

      {taskAccount && createPortal(
        <Suspense fallback={<EditModalLoading />}>
        <AccountAutomationModal
          account={taskAccount}
          onClose={/* 当前回调处理用户交互或异步状态变化。 */ () => setTaskAccount(null)}
          onSaved={/* 当前回调处理集合中的单个元素。 */ settings => {
            setAccounts(/* 当前回调处理集合中的单个元素。 */ current => current.map(/* 当前回调处理集合中的单个元素。 */ account => account.id === taskAccount.id ? {
              ...account,
              auto_rate_enabled: settings.auto_rate_enabled,
              rate_content: settings.rate_content,
              auto_polish_enabled: settings.auto_polish_enabled,
              polish_time: settings.polish_time,
              auto_flower_enabled: settings.auto_flower_enabled,
              last_rate_scan_at: settings.last_rate_scan_at,
              last_polish_date: settings.last_polish_date,
              last_polish_at: settings.last_polish_at,
            } : account));
          }}
        />
        </Suspense>,
        document.body
      )}

      {deleteDialogAccount && (
        <AccountDeleteDialog
          account={deleteDialogAccount}
          deleting={deletingAccountId === deleteDialogAccount.id}
          error={deleteError}
          onClose={closeDeleteDialog}
          onConfirm={confirmDeleteAccount}
        />
      )}

      {showQRModal && (
        <AccountQRCodeModal
          target={qrReauthTarget}
          flow={qrFlow}
          status={qrStatus}
          codeUrl={qrCodeUrl}
          errorMessage={qrErrorMessage}
          faceQrUrl={faceQrUrl}
          verificationScreenshot={verificationScreenshot}
          onClose={closeQRModal}
        />
      )}

      {/* 编辑账号弹窗由 accounts feature 组件负责渲染和表单交互。 */}
      {activeModal === 'edit' && editingAccount && (
        <Suspense fallback={<EditModalLoading />}>
        <AccountEditModal
          account={editingAccount}
          editForm={editForm}
          setEditForm={setEditForm}
          saving={saving}
          onClose={closeEditModal}
          onSave={handleSaveEdit}
          onRestartPause={handleRestartPause}
          longLogin={longLogin}
          onToggleLongLogin={handleLongLoginToggle}
          passwordLoginView={passwordLoginView}
          onPasswordLogin={handlePasswordLogin}
          onCancelPasswordLogin={handleCancelPasswordLogin}
          notifChannels={notifChannels}
          selectedChannelIds={selectedChannelIds}
          bindingsLoaded={bindingsLoaded}
          bindingsLoading={bindingsLoading}
          bindingsLoadError={bindingsLoadError}
          onRetryBindings={/* 当前回调处理用户交互或异步状态变化。 */ () => loadNotificationBindings(editingAccount.id)}
          onToggleChannel={toggleNotificationChannel}
          onSettingsDirty={/* 当前回调处理用户交互或异步状态变化。 */ () => setBindingsDirty(true)}
        />
        </Suspense>
      )}


      {activeModal === 'ai-settings' && editingAccount && (
        <AccountAISettingsModal
          account={editingAccount}
          settings={aiSettings}
          saving={saving}
          onChange={setAiSettings}
          onClose={closeAIModal}
          onSave={handleSaveAISettings}
        />
      )}
    </div>
  );
};

export default AccountList;

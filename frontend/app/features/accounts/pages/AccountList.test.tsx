// @vitest-environment jsdom
import { cleanup,fireEvent,render,screen,waitFor,within } from '@testing-library/react';
import React from 'react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import type { AccountDetail } from '../api';

// accountListMocks 保存 AccountList 页面测试使用的 API、Hook 和轮询替身。
const accountListMocks = vi.hoisted(/* accountListMockFactory 创建页面测试共享替身。 */ () => ({
  accounts: [
    { id: 'account-1', nickname: 'Alpha', remark: '主账号', enabled: true, runtime_message: '在线' },
    { id: 'account-2', nickname: 'Beta', remark: '备用账号', enabled: false, runtime_message: '已停用' },
  ] as AccountDetail[],
  setAccounts: vi.fn(),
  loadAccounts: vi.fn(),
  updateAccountStatus: vi.fn(),
  deleteAccount: vi.fn(),
  generateQRLogin: vi.fn(),
  checkQRLoginStatus: vi.fn(),
  completeQRVerification: vi.fn(),
  refreshAccountProfile: vi.fn(),
  pollerStart: vi.fn(),
  pollerStop: vi.fn(),
  requestNext: vi.fn(),
  requestIsCurrent: vi.fn(),
  requestCancel: vi.fn(),
  pollCallbacks: null as Record<string, (...args: any[]) => void> | null,
  // proxyState 是 useAccountProxies 的可变替身状态，用例按需改写 proxies 和各动作的返回值。
  proxyState: {
    proxies: [] as any[],
    loading: false,
    error: '',
    reload: vi.fn(),
    create: vi.fn(),
    update: vi.fn(),
    remove: vi.fn(),
    test: vi.fn(),
    assign: vi.fn(),
  },
}));

vi.mock('../proxies/hooks', /* proxyHookMockFactory 提供代理列表 Hook 替身。 */ () => ({
  useAccountProxies: /* useAccountProxiesMock 返回可变的代理状态。 */ () => accountListMocks.proxyState,
}));

vi.mock('../hooks', /* accountsHookMockFactory 提供账号列表数据 Hook 替身。 */ () => ({
  useAccountsData: /* useAccountsDataMock 返回固定账号列表和刷新操作。 */ () => ({
    accounts: accountListMocks.accounts,
    setAccounts: accountListMocks.setAccounts,
    loading: false,
    loadAccounts: accountListMocks.loadAccounts,
  }),
}));

vi.mock('../submoduleHooks', /* submoduleHookMockFactory 提供账号弹窗状态 Hook 替身。 */ () => ({
  useAccountSubmodules: /* useAccountSubmodulesMock 返回不阻断页面渲染的子模块状态；params 是页面传入的弹窗状态 setter。 */ (params: any) => ({
    longLogin: false,
    notifChannels: [],
    selectedChannelIds: [],
    bindingsLoaded: true,
    bindingsLoading: false,
    bindingsLoadError: '',
    aiSettings: {},
    saving: false,
    passwordLoginView: { status: 'idle', message: '' },
    setAiSettings: vi.fn(),
    setBindingsDirty: vi.fn(),
    openEditModal: /* openEditModalMock 复现真实 Hook 打开编辑弹窗的状态切换；account 是被编辑账号。 */ (account: AccountDetail) => { params.setEditingAccount(account); params.setActiveModal('edit'); },
    closeEditModal: vi.fn(),
    openAIModal: vi.fn(),
    closeAIModal: vi.fn(),
    loadNotificationBindings: vi.fn(),
    toggleNotificationChannel: vi.fn(),
    handleLongLoginToggle: vi.fn(),
    handleSaveAISettings: vi.fn(),
    handleSaveEdit: vi.fn(),
    handleRestartPause: vi.fn(),
    handlePasswordLogin: vi.fn(),
    handleCancelPasswordLogin: vi.fn(),
  }),
}));

vi.mock('../api', /* accountApiMockFactory 提供账号页面 API 替身。 */ () => ({
  updateAccountStatus: accountListMocks.updateAccountStatus,
  deleteAccount: accountListMocks.deleteAccount,
  generateQRLogin: accountListMocks.generateQRLogin,
  checkQRLoginStatus: accountListMocks.checkQRLoginStatus,
  completeQRVerification: accountListMocks.completeQRVerification,
  refreshAccountProfile: accountListMocks.refreshAccountProfile,
}));

vi.mock('../qrPolling', /* qrPollingMockFactory 提供二维码轮询器替身。 */ () => ({
  createLatestRequestGate: /* requestGateFactory 创建二维码请求代次门禁。 */ () => ({
    next: accountListMocks.requestNext,
    isCurrent: accountListMocks.requestIsCurrent,
    cancel: accountListMocks.requestCancel,
  }),
  createQRLoginPoller: /* qrPollerFactory 创建二维码轮询控制器。 */ () => ({
    start: accountListMocks.pollerStart,
    stop: accountListMocks.pollerStop,
  }),
}));

vi.mock('../components/AccountCard', /* accountCardMockFactory 提供账号卡片交互替身。 */ () => {
  // AccountCardMock 渲染页面测试需要的账号操作入口。
  const AccountCardMock: React.FC<any> = (props /* props 表示账号卡片及其事件回调。 */) => (
    <div data-testid={`account-card-${props.account.id}`}>
      <span>{props.account.nickname}</span>
      <button onClick={/* deleteAction 触发账号删除确认。 */ () => props.onDelete(props.account)}>删除</button>
      <button onClick={/* toggleAction 切换账号启用状态。 */ () => props.onToggle(props.account.id, props.account.enabled)}>切换</button>
      <button onClick={/* refreshAction 刷新账号资料。 */ () => props.onRefreshProfile(props.account)}>刷新资料</button>
      <button onClick={/* reauthorizeAction 启动账号二维码重新授权。 */ () => props.onReauthorize(props.account)}>重新授权</button>
      <button onClick={/* editAction 打开账号编辑弹窗。 */ () => props.onEdit(props.account)}>编辑</button>
      <button onClick={/* transferAction 打开账号转移弹窗。 */ () => props.onTransfer?.(props.account)}>转移</button>
      <button onClick={/* chatAction 打开当前账号的在线聊天并透传应用壳回调。 */ () => props.onOpenChat?.(props.account.id)}>在线聊天</button>
    </div>
  );
  return { AccountCard: AccountCardMock };
});

vi.mock('../components/AccountDeleteDialog', /* deleteDialogMockFactory 提供删除确认弹窗替身。 */ () => {
  // AccountDeleteDialogMock 展示删除错误并暴露确认/关闭操作。
  const AccountDeleteDialogMock: React.FC<any> = (props /* props 表示删除弹窗及其操作回调。 */) => (
    <div data-testid="delete-dialog">
      <span>{props.error}</span>
      <button onClick={/* confirmAction 确认删除当前账号。 */ () => props.onConfirm()}>确认删除</button>
      <button onClick={/* closeAction 关闭删除确认弹窗。 */ () => props.onClose()}>取消</button>
    </div>
  );
  return { AccountDeleteDialog: AccountDeleteDialogMock };
});

vi.mock('../components/AccountQRCodeModal', /* qrModalMockFactory 提供二维码弹窗替身。 */ () => {
  // AccountQRCodeModalMock 展示二维码状态并暴露关闭操作。
  const AccountQRCodeModalMock: React.FC<any> = (props /* props 表示二维码弹窗及其操作回调。 */) => (
    <div data-testid="qr-modal">
      <span>{props.status}</span>
      <button onClick={/* closeAction 关闭二维码登录弹窗。 */ () => props.onClose()}>关闭二维码</button>
    </div>
  );
  return { AccountQRCodeModal: AccountQRCodeModalMock };
});

vi.mock('../components/AccountAISettingsModal', /* aiModalMockFactory 提供 AI 设置弹窗替身。 */ () => ({
  AccountAISettingsModal: /* AccountAISettingsModalMock 表示 AI 设置弹窗替身。 */ () => null,
}));

import AccountListPage from './AccountList';

// InjectedEditModal 是应用壳注入的编辑弹窗替身，展示当前编辑账号以验证注入与 props 透传。
const InjectedEditModal: React.FC<any> = (props /* props 表示编辑弹窗收到的账号与回调。 */) => <div data-testid="edit-modal">{props.account.nickname}</div>;

// AutomationModalStub 是应用壳注入的账号自动任务弹窗替身。
const AutomationModalStub: React.FC = () => null;
// AccountList 是注入编辑弹窗替身后的被测页面，保持既有用例的渲染写法不变。
const AccountList: React.FC = () => <AccountListPage accountAutomationModal={AutomationModalStub} accountEditModal={InjectedEditModal} />;

describe('AccountList 页面组合行为', /* 当前回调验证账号列表页面的搜索、删除、资料和二维码流程。 */ () => {
  beforeEach(/* 当前回调重置账号页面 API、请求门禁和浏览器提示替身。 */ () => {
    vi.clearAllMocks();
    accountListMocks.proxyState.proxies = [];
    accountListMocks.proxyState.loading = false;
    accountListMocks.proxyState.error = '';
    accountListMocks.proxyState.create.mockResolvedValue({ proxy: { id: 9 }, affectedAccountIds: [], restartFailures: [] });
    accountListMocks.proxyState.update.mockResolvedValue({ affectedAccountIds: [], restartFailures: [] });
    accountListMocks.proxyState.remove.mockResolvedValue(undefined);
    accountListMocks.proxyState.assign.mockResolvedValue({ affectedAccountIds: ['account-1'], restartFailures: [] });
    accountListMocks.requestNext.mockReturnValue(1);
    accountListMocks.requestIsCurrent.mockReturnValue(true);
    accountListMocks.generateQRLogin.mockResolvedValue({ success: true, qr_code_url: 'qr-url', session_id: 'session-1' });
    accountListMocks.completeQRVerification.mockResolvedValue({ success: true, account_id: 'account-1' });
    accountListMocks.updateAccountStatus.mockResolvedValue({ success: true });
    accountListMocks.deleteAccount.mockResolvedValue({ success: true });
    accountListMocks.refreshAccountProfile.mockResolvedValue({ success: true });
    vi.spyOn(window, 'alert').mockImplementation(/* alertImplementation 屏蔽页面资料刷新提示。 */ () => undefined);
    accountListMocks.pollerStart.mockImplementation(/* pollerStartImplementation 保存二维码轮询回调。 */ (_sessionId: string, _check: unknown, callbacks: Record<string, (...args: any[]) => void>) => {
      accountListMocks.pollCallbacks = callbacks;
    });
  });

  afterEach(/* 当前回调清理页面 DOM 和浏览器提示替身。 */ () => {
    cleanup();
    vi.restoreAllMocks();
  });

  test('在线聊天入口向应用壳转发目标账号', /* 当前回调验证账号页面把聊天跳转目标传给应用壳。 */ () => {
    // onOpenChat 是应用壳聊天跳转回调的测试替身。
    const onOpenChat = vi.fn();
    render(<AccountListPage accountAutomationModal={AutomationModalStub} accountEditModal={InjectedEditModal} onOpenChat={onOpenChat} />);
    fireEvent.click(screen.getAllByText('在线聊天')[0]);
    expect(onOpenChat).toHaveBeenCalledWith('account-1');
  });

  test('点击编辑后渲染应用壳注入的编辑弹窗', /* 当前回调验证按需加载的编辑弹窗通过 props 注入并收到当前账号。 */ () => {
    render(<AccountList />);
    expect(screen.queryByTestId('edit-modal')).toBeNull();
    fireEvent.click(screen.getAllByText('编辑')[1]);
    expect(screen.getByTestId('edit-modal').textContent).toBe('Beta');
  });

  test('编辑弹窗分片加载期间显示加载遮罩', /* 当前回调验证懒加载组件挂起时的 Suspense 占位。 */ async () => {
    // PendingModalModule 是懒加载模块形状；default 是加载完成后才会渲染的弹窗组件。
    type PendingModalModule = {
      // default 是模块默认导出的弹窗组件，本用例中永远不会到达。
      default: React.FC<any>;
    };
    // PendingModal 是永不完成加载的懒加载组件，用于停留在 Suspense 占位状态。
    const PendingModal = React.lazy(/* 加载永不完成。 */ () => new Promise<PendingModalModule>(/* 不 resolve 以保持挂起。 */ () => undefined));
    render(<AccountListPage accountAutomationModal={AutomationModalStub} accountEditModal={PendingModal} />);
    fireEvent.click(screen.getAllByText('编辑')[0]);
    expect(await screen.findByRole('status', { name: '正在加载编辑弹窗' })).toBeTruthy();
  });

  test('搜索只展示匹配账号并保留总数提示', /* 当前回调验证账号搜索过滤行为。 */ () => {
    render(<AccountList />);

    expect(screen.getByTestId('account-card-account-1')).toBeTruthy();
    expect(screen.getByTestId('account-card-account-2')).toBeTruthy();
    fireEvent.change(screen.getByPlaceholderText('搜索昵称 / 备注 / 账号ID'), { target: { value: 'Alpha' } });

    expect(screen.getByTestId('account-card-account-1')).toBeTruthy();
    expect(screen.queryByTestId('account-card-account-2')).toBeNull();
    expect(screen.getByText('当前显示 1 / 2 个账号')).toBeTruthy();
  });

  test('删除确认成功后调用 API 并移除目标账号', /* 当前回调验证删除确认和本地列表更新边界。 */ async () => {
    render(<AccountList />);
    fireEvent.click(screen.getAllByText('删除')[0]);
    expect(screen.getByTestId('delete-dialog')).toBeTruthy();

    fireEvent.click(screen.getByText('确认删除'));
    await waitFor(/* deleteAssertion 等待删除请求完成。 */ () => expect(accountListMocks.deleteAccount).toHaveBeenCalledWith('account-1'));
    expect(accountListMocks.setAccounts).toHaveBeenCalledTimes(1);
    // nextAccounts 是页面删除逻辑提交给状态 Setter 的过滤函数结果。
    const nextAccounts = accountListMocks.setAccounts.mock.calls[0][0](accountListMocks.accounts);
    expect(nextAccounts).toEqual([accountListMocks.accounts[1]]);
  });

  test('账号卡片操作分别触发状态切换和资料刷新', /* 当前回调验证账号卡片向页面协调器转发操作。 */ async () => {
    render(<AccountList />);
    fireEvent.click(screen.getAllByText('切换')[0]);
    await waitFor(/* toggleAssertion 等待账号状态更新请求完成。 */ () => expect(accountListMocks.updateAccountStatus).toHaveBeenCalledWith('account-1', false));
    expect(accountListMocks.loadAccounts).toHaveBeenCalled();

    fireEvent.click(screen.getAllByText('刷新资料')[0]);
    await waitFor(/* refreshAssertion 等待资料刷新请求完成。 */ () => expect(accountListMocks.refreshAccountProfile).toHaveBeenCalledWith('account-1'));
    expect(accountListMocks.loadAccounts).toHaveBeenCalledTimes(2);
  });

  test('二维码授权启动轮询并在成功后保存会话结果', /* 当前回调验证二维码生成、轮询成功和延迟收束流程。 */ async () => {
    render(<AccountList />);
    fireEvent.click(screen.getByText('扫码添加新账号'));
    expect(await screen.findByTestId('qr-modal')).toBeTruthy();
    await waitFor(/* pollerAssertion 等待二维码轮询器启动。 */ () => expect(accountListMocks.pollerStart).toHaveBeenCalledWith('session-1', accountListMocks.checkQRLoginStatus, expect.anything()));
    expect(screen.getByText('waiting')).toBeTruthy();

    await accountListMocks.pollCallbacks?.onSuccess();
    expect(accountListMocks.completeQRVerification).toHaveBeenCalledWith('session-1', undefined, expect.objectContaining({ signal: expect.any(AbortSignal) }));
    await waitFor(/* successAssertion 等待二维码成功状态渲染。 */ () => expect(screen.getByText('success')).toBeTruthy());
    await waitFor(/* reloadAssertion 等待成功后的账号列表刷新。 */ () => expect(accountListMocks.loadAccounts).toHaveBeenCalled(), { timeout: 2_000 });
  });

  test('关闭二维码弹窗会停止轮询并取消请求', /* 当前回调验证页面卸载前的二维码资源收束。 */ async () => {
    // view 是关闭二维码资源后用于卸载页面的渲染结果。
    const view = render(<AccountList />);
    fireEvent.click(screen.getByText('扫码添加新账号'));
    expect(await screen.findByTestId('qr-modal')).toBeTruthy();
    fireEvent.click(screen.getByText('关闭二维码'));

    expect(accountListMocks.pollerStop).toHaveBeenCalled();
    expect(accountListMocks.requestCancel).toHaveBeenCalled();
    view.unmount();
  });

  // makeProxy 构造含指定账号的代理替身。
  const makeProxy = (id: number, name: string, accountIds: string[]) => ({
    id, name, scheme: 'socks5', host: '127.0.0.1', port: 1080, username: '', hasPassword: false, accountIds,
    lastCheck: { ok: true, ip: '203.0.113.9', latencyMs: 10, error: '', checkedAt: 1 },
  });

  test('标签页按代理分组账号：直连只显示未绑定账号，代理标签页只显示其账号', /* 当前回调验证账号归属完全由代理列表派生。 */ () => {
    accountListMocks.proxyState.proxies = [makeProxy(5, '东京', ['account-2'])];
    render(<AccountList />);
    expect(screen.getByTestId('account-card-account-1')).toBeTruthy();
    expect(screen.queryByTestId('account-card-account-2')).toBeNull();
    fireEvent.click(screen.getByRole('tab', { name: /东京/ }));
    expect(screen.getByTestId('account-card-account-2')).toBeTruthy();
    expect(screen.queryByTestId('account-card-account-1')).toBeNull();
  });

  test('在代理标签页扫码会把该代理 ID 带给二维码生成请求，直连标签页带 0', /* 当前回调验证扫码绑定到当前标签页的 IP。 */ async () => {
    accountListMocks.proxyState.proxies = [makeProxy(5, '东京', [])];
    render(<AccountList />);
    fireEvent.click(screen.getByText('扫码添加新账号'));
    await waitFor(/* directAssertion 等待直连标签页的生成请求。 */ () => expect(accountListMocks.generateQRLogin).toHaveBeenCalledWith(expect.objectContaining({ proxyId: 0 })));
    fireEvent.click(screen.getByText('关闭二维码'));
    fireEvent.click(screen.getByRole('tab', { name: /东京/ }));
    fireEvent.click(screen.getByText('扫码添加新账号'));
    await waitFor(/* proxyAssertion 等待代理标签页的生成请求。 */ () => expect(accountListMocks.generateQRLogin).toHaveBeenLastCalledWith(expect.objectContaining({ proxyId: 5 })));
  });

  test('新建代理成功后关闭弹窗并切换到新标签页，重启失败的账号会提示', /* 当前回调验证创建流程与失败提示。 */ async () => {
    accountListMocks.proxyState.create.mockResolvedValue({ proxy: { id: 9 }, affectedAccountIds: ['account-1'], restartFailures: [{ accountId: 'account-1', message: '代理不可用' }] });
    render(<AccountList />);
    fireEvent.click(screen.getByRole('button', { name: /新建代理/ }));
    fireEvent.change(screen.getByLabelText('名称'), { target: { value: '新代理' } });
    fireEvent.change(screen.getByLabelText('主机'), { target: { value: 'proxy.example.com' } });
    fireEvent.click(screen.getByLabelText('Alpha'));
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(/* createAssertion 等待创建请求。 */ () => expect(accountListMocks.proxyState.create).toHaveBeenCalledWith(expect.objectContaining({ name: '新代理', host: 'proxy.example.com', accountIds: ['account-1'] })));
    expect(await screen.findByText(/1 个账号重启失败并已停用/)).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('代理表单校验端口且失败时保留弹窗并显示错误', /* 当前回调验证前端校验和服务端失败。 */ async () => {
    render(<AccountList />);
    fireEvent.click(screen.getByRole('button', { name: /新建代理/ }));
    fireEvent.change(screen.getByLabelText('名称'), { target: { value: 'x' } });
    fireEvent.change(screen.getByLabelText('主机'), { target: { value: 'h' } });
    fireEvent.change(screen.getByLabelText('端口'), { target: { value: '70000' } });
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('端口必须是 1–65535 的整数')).toBeTruthy();
    expect(accountListMocks.proxyState.create).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText('端口'), { target: { value: '8080' } });
    accountListMocks.proxyState.create.mockRejectedValue(new Error('代理名称已存在'));
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('代理名称已存在')).toBeTruthy();
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  test('转移账号到代理后跟随到目标标签页；转回直连传 null', /* 当前回调验证账号转移流程。 */ async () => {
    accountListMocks.proxyState.proxies = [makeProxy(5, '东京', [])];
    render(<AccountList />);
    fireEvent.click(within(screen.getByTestId('account-card-account-1')).getByText('转移'));
    fireEvent.change(screen.getByLabelText('目标代理'), { target: { value: '5' } });
    fireEvent.click(screen.getByRole('button', { name: '确认转移' }));
    await waitFor(/* assignAssertion 等待转移请求。 */ () => expect(accountListMocks.proxyState.assign).toHaveBeenCalledWith(['account-1'], 5));
    await waitFor(/* tabAssertion 等待跟随到目标标签页。 */ () => expect(screen.getByRole('tab', { name: /东京/ }).getAttribute('aria-selected')).toBe('true'));
  });

  test('转移失败时显示错误并停留在弹窗', /* 当前回调验证转移失败分支。 */ async () => {
    accountListMocks.proxyState.proxies = [makeProxy(5, '东京', [])];
    accountListMocks.proxyState.assign.mockRejectedValue(new Error('转移失败了'));
    render(<AccountList />);
    fireEvent.click(within(screen.getByTestId('account-card-account-1')).getByText('转移'));
    fireEvent.click(screen.getByRole('button', { name: '确认转移' }));
    expect(await screen.findByText('转移失败了')).toBeTruthy();
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  test('代理标签页的测试连通性、删除非空代理的提示与删除空代理', /* 当前回调验证代理标签页操作栏。 */ async () => {
    accountListMocks.proxyState.proxies = [makeProxy(5, '东京', ['account-2']), makeProxy(6, '空代理', [])];
    accountListMocks.proxyState.test.mockResolvedValue({ lastCheck: { ok: true, ip: '198.51.100.7', latencyMs: 33, error: '', checkedAt: 2 } });
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    render(<AccountList />);
    fireEvent.click(screen.getByRole('tab', { name: /东京/ }));
    fireEvent.click(screen.getByRole('button', { name: /测试连通性/ }));
    expect(await screen.findByText(/连通正常，出口 IP 198.51.100.7/)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '删除代理' }));
    expect(await screen.findByText('代理下仍有账号，请先把账号转移到其他标签页')).toBeTruthy();
    expect(accountListMocks.proxyState.remove).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('tab', { name: /空代理/ }));
    fireEvent.click(screen.getByRole('button', { name: '删除代理' }));
    await waitFor(/* removeAssertion 等待删除空代理。 */ () => expect(accountListMocks.proxyState.remove).toHaveBeenCalledWith(6));
  });

  test('切换标签页会清除上一次操作的成功提示', /* 当前回调验证过期提示不会与新标签页内容并存。 */ async () => {
    accountListMocks.proxyState.proxies = [makeProxy(5, '东京', ['account-2'])];
    accountListMocks.proxyState.test.mockResolvedValue({ lastCheck: { ok: true, ip: '198.51.100.7', latencyMs: 33, error: '', checkedAt: 2 } });
    render(<AccountList />);
    fireEvent.click(screen.getByRole('tab', { name: /东京/ }));
    fireEvent.click(screen.getByRole('button', { name: /测试连通性/ }));
    expect(await screen.findByText(/连通正常/)).toBeTruthy();
    fireEvent.click(screen.getByRole('tab', { name: /直连/ }));
    expect(screen.queryByText(/连通正常/)).toBeNull();
  });

  test('代理列表加载失败时提示并把账号留在直连标签页', /* 当前回调验证失败即显式提示。 */ () => {
    accountListMocks.proxyState.error = 'boom';
    render(<AccountList />);
    expect(screen.getByRole('alert').textContent).toContain('代理列表加载失败');
    expect(screen.getByTestId('account-card-account-1')).toBeTruthy();
  });
});

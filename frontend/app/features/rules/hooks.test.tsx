// @vitest-environment jsdom
import { act,renderHook } from '@testing-library/react';
import { useState } from 'react';
import { beforeEach,describe,expect,test,vi } from 'vitest';
import type { AccountDetail,Card,DefaultReply,Item,ReplyRule,ShippingRule } from './api';
import {
getAccountDetails,
getAutomationIssues,
getCards,
getDefaultReplies,
getDeliveryTemplates,
getItems,
getReplyRules,
getShippingRulesPage,
} from './api';
import { useRulesData,useRulesDataWithPageChange } from './hooks';

vi.mock('./api', /* rulesApiMockFactory 提供规则数据 Hook 的确定性 API 替身。 */ () => ({
  getAccountDetails: vi.fn(),
  getAutomationIssues: vi.fn(),
  getCards: vi.fn(),
  getDefaultReplies: vi.fn(),
  getDeliveryTemplates: vi.fn(),
  getItems: vi.fn(),
  getReplyRules: vi.fn(),
  getShippingRulesPage: vi.fn(),
}));

// accountsMock 是账号参考数据请求的可控替身。
const accountsMock = vi.mocked(getAccountDetails);
// issuesMock 是自动化异常请求的可控替身。
const issuesMock = vi.mocked(getAutomationIssues);
// cardsMock 是卡密参考数据请求的可控替身。
const cardsMock = vi.mocked(getCards);
// defaultsMock 是默认回复请求的可控替身。
const defaultsMock = vi.mocked(getDefaultReplies);
// deliveryTemplatesMock 是发货模板参考数据请求的可控替身。
const deliveryTemplatesMock = vi.mocked(getDeliveryTemplates);
// itemsMock 是商品参考数据请求的可控替身。
const itemsMock = vi.mocked(getItems);
// repliesMock 是关键词回复规则请求的可控替身。
const repliesMock = vi.mocked(getReplyRules);
// shippingPageMock 是自动化规则分页请求的可控替身。
const shippingPageMock = vi.mocked(getShippingRulesPage);

// accountFixture 是规则筛选使用的账号摘要。
const accountFixture = { id: 'account-1', enabled: true, auto_confirm: false, nickname: '账号一' } as AccountDetail;
// cardFixture 是动作配置使用的卡密摘要。
const cardFixture = { id: 1, group_id: 2, content: '卡密内容', status: 'available' } as never as Card;
// itemFixture 是规则编辑器使用的商品摘要。
const itemFixture = { id: 'item-1', cookie_id: 'account-1', title: '测试商品' } as never as Item;
// defaultReplyFixture 是账号默认回复配置。
const defaultReplyFixture = { cookie_id: 'account-1', enabled: true, reply_content: '欢迎', reply_once: false, reply_image_url: '' } as DefaultReply;
// replyFixture 是关键词回复规则。
const replyFixture = { id: 'reply-1', keyword: '你好', expressions: ['你好'], reply_content: '您好', match_type: 'contains', enabled: true, item_id: '', item_ids: [], type: 'text', image_url: '' } as ReplyRule;
// shippingFixture 是自动化规则分页中的一条规则。
const shippingFixture = { id: 1, cookie_id: 'account-1', name: '付款发货', trigger_type: 'order_paid', enabled: true, actions: [], variants: [], config_json: '{}' } as never as ShippingRule;

describe('useRulesData', /* 当前回调处理规则页参考数据、分页和页签刷新。 */ () => {
  beforeEach(/* 当前回调重置规则 API 替身为成功默认值。 */ () => {
    vi.clearAllMocks();
    accountsMock.mockResolvedValue([accountFixture]);
    cardsMock.mockResolvedValue([cardFixture]);
    itemsMock.mockResolvedValue([itemFixture]);
    defaultsMock.mockResolvedValue({ 'account-1': defaultReplyFixture });
    deliveryTemplatesMock.mockResolvedValue([]);
    issuesMock.mockResolvedValue({ runs: [], pending_tasks: [] });
    repliesMock.mockResolvedValue([replyFixture]);
    shippingPageMock.mockResolvedValue({ success: true, data: [shippingFixture], total: 1, page: 1, page_size: 10, total_pages: 1, trigger_counts: { order_paid: 1 } });
  });

  test('加载参考数据、自动化规则并处理服务端页码修正', /* 当前回调验证自动化页的主要成功路径。 */ async () => {
    // setSelectedAccountId 是参考数据加载后回填首个账号的状态替身。
    const setSelectedAccountId = vi.fn();
    // onPageChange 接收服务端修正后的页码。
    const onPageChange = vi.fn();
    // options 是自动化页的固定筛选条件。
    const options = { activeTab: 'automation' as const, selectedAccountId: 'account-1', automationTriggerFilter: '' as const, automationStatusFilter: 'all' as const, debouncedAutomationSearch: '测试', automationPage: 2, automationPageSize: 10, setSelectedAccountId, onAutomationPageChange: onPageChange };
    shippingPageMock.mockResolvedValueOnce({ success: true, data: [shippingFixture], total: 1, page: 1, page_size: 10, total_pages: 1, trigger_counts: { order_paid: 1 } });
    // hook 是规则数据 Hook 的渲染结果。
    const hook = renderHook(
      // automationHookFactory 创建自动化页规则 Hook。
      () => useRulesData(options),
    );
    await act(
      // referenceAction 加载规则编辑器参考数据。
      async () => hook.result.current.loadReferenceData(),
    );
    expect(hook.result.current.accounts).toEqual([accountFixture]);
    expect(hook.result.current.cards).toEqual([cardFixture]);
    expect(setSelectedAccountId).toHaveBeenCalled();
    // selectedAccountUpdater 是规则 Hook 回填账号时交给 React 的函数式更新器。
    const selectedAccountUpdater = setSelectedAccountId.mock.calls[0][0] as (current: string) => string;
    expect(selectedAccountUpdater('')).toBe('account-1');
    expect(selectedAccountUpdater('existing')).toBe('existing');
    await act(
      // automationAction 加载分页规则和异常。
      async () => hook.result.current.loadAutomationRules(),
    );
    expect(shippingPageMock).toHaveBeenCalledWith(expect.objectContaining({ cookieId: 'account-1', page: 2, search: '测试' }));
    expect(hook.result.current.automationRules).toEqual([shippingFixture]);
    expect(hook.result.current.automationTotalPages).toBe(1);
    expect(onPageChange).toHaveBeenCalledWith(1);
    hook.unmount();
  });

  test('异常请求失败不阻断规则展示，关键词和默认回复按页签刷新', /* 当前回调验证异常隔离和三个页签刷新分支。 */ async () => {
    // setSelectedAccountId 是页签刷新所需的账号状态替身。
    const setSelectedAccountId = vi.fn();
    // activeTab 是当前规则页签，可在测试中切换。
    let activeTab: 'automation' | 'reply' | 'default' | 'greeting' = 'automation';
    // optionsFactory 根据当前页签生成 Hook 参数。
    const optionsFactory = () => ({ activeTab, selectedAccountId: 'account-1', automationTriggerFilter: 'order_paid' as const, automationStatusFilter: 'enabled' as const, debouncedAutomationSearch: '', automationPage: 1, automationPageSize: 5, setSelectedAccountId });
    issuesMock.mockRejectedValueOnce(new Error('异常接口不可用'));
    // hook 是多页签规则 Hook 的渲染结果。
    const hook = renderHook(
      // multiTabHookFactory 创建可切换页签的规则 Hook。
      () => useRulesData(optionsFactory()),
    );
    await act(
      // automationRefresh 刷新自动化页并隔离异常接口失败。
      async () => hook.result.current.refresh(),
    );
    expect(hook.result.current.automationRules).toEqual([shippingFixture]);
    expect(hook.result.current.automationIssues).toEqual({ runs: [], pending_tasks: [] });

    activeTab = 'reply';
    hook.rerender();
    await act(
      // replyRefresh 刷新关键词规则页签。
      async () => hook.result.current.refresh(),
    );
    expect(repliesMock).toHaveBeenCalledWith('account-1');
    expect(hook.result.current.replyRules).toEqual([replyFixture]);

    activeTab = 'default';
    hook.rerender();
    await act(
      // defaultRefresh 刷新默认回复页签。
      async () => hook.result.current.refresh(),
    );
    expect(defaultsMock).toHaveBeenCalled();
    expect(hook.result.current.defaultReplies).toEqual({ 'account-1': defaultReplyFixture });

    activeTab = 'reply';
    // emptyHook 是无账号筛选场景的规则 Hook 渲染结果。
    const emptyHook = renderHook(
      // emptyHookFactory 创建无账号筛选的规则 Hook。
      () => useRulesData({ ...optionsFactory(), selectedAccountId: '' }),
    );
    await act(
      // emptyReplyAction 验证没有账号时关键词列表直接清空。
      async () => emptyHook.result.current.loadReplyRules(),
    );
    expect(emptyHook.result.current.replyRules).toEqual([]);
    emptyHook.unmount();
    hook.unmount();
  });

  test('选择全部账号后刷新不会被回填为首个账号，已选账号被删除则回退全部账号', /* 当前回调验证“全部账号”被保持的回归场景。 */ async () => {
    // accountTwo 是第二个账号，用于验证删除后的回退。
    const accountTwo = { ...accountFixture, id: 'account-2', nickname: '账号二' };
    accountsMock.mockResolvedValue([accountFixture, accountTwo]);
    // hook 使用真实 useState 承载账号选择，复现页面行为。
    const hook = renderHook(/* 创建带真实选择状态的规则 Hook。 */ () => {
      // [selectedAccountId, 页面当前选中的账号，空串表示全部账号。
      const [selectedAccountId, setSelectedAccountId] = useState('');
      // data 是规则数据 Hook 的返回值。
      const data = useRulesData({ activeTab: 'default', selectedAccountId, automationTriggerFilter: '', automationStatusFilter: 'all', debouncedAutomationSearch: '', automationPage: 1, automationPageSize: 10, setSelectedAccountId });
      return { selectedAccountId, setSelectedAccountId, data };
    });
    await act(/* 首次加载回填首个账号。 */ async () => hook.result.current.data.loadReferenceData());
    expect(hook.result.current.selectedAccountId).toBe('account-1');
    act(/* 用户切换到全部账号。 */ () => hook.result.current.setSelectedAccountId(''));
    await act(/* 刷新不得覆盖全部账号。 */ async () => hook.result.current.data.refresh());
    expect(hook.result.current.selectedAccountId).toBe('');
    await act(/* 再次刷新仍保持全部账号。 */ async () => hook.result.current.data.refresh());
    expect(hook.result.current.selectedAccountId).toBe('');
    act(/* 用户选择第二个账号。 */ () => hook.result.current.setSelectedAccountId('account-2'));
    accountsMock.mockResolvedValue([accountFixture]);
    await act(/* 第二个账号已被删除。 */ async () => hook.result.current.data.refresh());
    expect(hook.result.current.selectedAccountId).toBe('');
    hook.unmount();
  });

  test('首次账号为空不回填，后续刷新拿到账号后回填首个账号', /* 当前回调验证空账号后的延迟回填。 */ async () => {
    accountsMock.mockResolvedValueOnce([]);
    // hook 使用真实 useState 承载账号选择。
    const hook = renderHook(/* 创建带真实选择状态的规则 Hook。 */ () => {
      // [selectedAccountId, 页面当前选中的账号。
      const [selectedAccountId, setSelectedAccountId] = useState('');
      return { selectedAccountId, data: useRulesData({ activeTab: 'default', selectedAccountId, automationTriggerFilter: '', automationStatusFilter: 'all', debouncedAutomationSearch: '', automationPage: 1, automationPageSize: 10, setSelectedAccountId }) };
    });
    await act(/* 空账号列表加载。 */ async () => hook.result.current.data.loadReferenceData());
    expect(hook.result.current.selectedAccountId).toBe('');
    await act(/* 新增账号后刷新。 */ async () => hook.result.current.data.loadReferenceData());
    expect(hook.result.current.selectedAccountId).toBe('account-1');
    hook.unmount();
  });

  test('参考账号为空时不改写当前账号选择', /* 当前回调验证参考数据无账号的默认选择分支。 */ async () => {
    // setSelectedAccountId 是空账号参考数据的选择状态替身。
    const setSelectedAccountId = vi.fn();
    accountsMock.mockResolvedValueOnce([]);
    // hook 是空账号参考数据场景的规则 Hook 渲染结果。
    const hook = renderHook(
      // emptyReferenceHookFactory 创建空账号参考数据的规则 Hook。
      () => useRulesData({ activeTab: 'default', selectedAccountId: '', automationTriggerFilter: '', automationStatusFilter: 'all', debouncedAutomationSearch: '', automationPage: 1, automationPageSize: 10, setSelectedAccountId }),
    );
    await act(
      // referenceAction 加载空账号参考数据。
      async () => hook.result.current.loadReferenceData(),
    );
    expect(setSelectedAccountId).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('参考数据部分失败时仍保留账号，刷新时重新读取账号列表', /* 当前回调验证 Issue #20 的账号显示和刷新回归场景。 */ async () => {
    // setSelectedAccountId 是规则页刷新首个账号选择的状态替身。
    const setSelectedAccountId = vi.fn();
    // refreshedAccount 是账号管理页新增或登录后，刷新规则页应显示的新账号。
    const refreshedAccount = { ...accountFixture, id: 'account-2', nickname: '账号二' };
    // consoleLog 是参考数据部分失败日志的可控替身。
    const consoleLog = vi.spyOn(console, 'log').mockImplementation(/* errorLogger 屏蔽测试日志输出。 */ () => undefined);
    accountsMock.mockResolvedValueOnce([accountFixture]).mockResolvedValueOnce([refreshedAccount]);
    cardsMock.mockRejectedValueOnce(new Error('卡密参考接口失败'));
    // hook 是自动化页参考数据和规则刷新的真实 Hook 实例。
    const hook = renderHook(
      // issue20HookFactory 创建 Issue #20 的部分参考请求失败场景。
      () => useRulesData({ activeTab: 'automation', selectedAccountId: '', automationTriggerFilter: '', automationStatusFilter: 'all', debouncedAutomationSearch: '', automationPage: 1, automationPageSize: 10, setSelectedAccountId }),
    );
    await act(/* 当前回调等待首次参考数据请求完成并保留可观察的失败结果。 */ async () => {
      // referenceAction 首次加载参考数据，卡密失败不应阻断账号列表收口。
      await hook.result.current.loadReferenceData();
    });
    expect(hook.result.current.accounts).toEqual([accountFixture]);
    expect(consoleLog).toHaveBeenCalledWith('规则异常');

    await act(
      // refreshAction 验证页面刷新会重新读取账号，并继续刷新自动化规则。
      async () => hook.result.current.refresh(),
    );
    expect(accountsMock).toHaveBeenCalledTimes(2);
    expect(hook.result.current.accounts).toEqual([refreshedAccount]);
    hook.unmount();
    consoleLog.mockRestore();
  });

  test('带分页回调的规则 Hook 入口保持数据契约', /* 当前回调验证分页兼容入口委托到统一规则 Hook。 */ async () => {
    // setSelectedAccountId 是分页兼容入口所需的账号状态替身。
    const setSelectedAccountId = vi.fn();
    // hook 是分页兼容入口的规则数据 Hook 渲染结果。
    const hook = renderHook(
      // pageChangeHookFactory 创建带分页回调的规则 Hook。
      () => useRulesDataWithPageChange({ activeTab: 'automation', selectedAccountId: 'account-1', automationTriggerFilter: '', automationStatusFilter: 'all', debouncedAutomationSearch: '', automationPage: 1, automationPageSize: 10, setSelectedAccountId }),
    );
    await act(
      // refreshAction 通过兼容入口刷新规则数据。
      async () => hook.result.current.refresh(),
    );
    expect(hook.result.current.automationRules).toEqual([shippingFixture]);
    hook.unmount();
  });
});

test('关键词 adapter 保留多表达式并把历史匹配模式归一为 contains', /* 当前回调验证关键词响应归一和请求载荷兼容。 */ async () => {
  // actualApi 绕过本文件的 Hook mock，取得真实规则 API adapter 实现。
  const actualApi = await vi.importActual<typeof import('./api')>('./api');
  // fetchMock 是真实规则 API adapter 使用的 HTTP 请求替身。
  const fetchMock = vi.fn();
  vi.stubGlobal('fetch', fetchMock);
  fetchMock.mockResolvedValueOnce(new Response(JSON.stringify([
    { id: 1, keyword: '旧关键字', expressions: [' 你好 ', '你好', '再见 '], match_type: 'regexp', reply: '回复一', type: 'text' },
    { id: 2, keyword: '历史 fuzzy', match_type: 'fuzzy', reply: '回复二', type: 'text' },
    { id: 3, keyword: '历史 exact', match_type: 'exact', reply: '回复三', type: 'text' },
  ]), { status: 200, headers: { 'content-type': 'application/json' } }));
  // rules 保存 adapter 归一后的关键词规则集合。
  const rules = await actualApi.getReplyRules('account-1');
  expect(rules[0]).toMatchObject({ keyword: '你好', expressions: ['你好', '再见'], match_type: 'regexp' });
  expect(rules[1]).toMatchObject({ keyword: '历史 fuzzy', expressions: ['历史 fuzzy'], match_type: 'contains' });
  expect(rules[2]).toMatchObject({ keyword: '历史 exact', expressions: ['历史 exact'], match_type: 'contains' });

  fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ success: true }), { status: 200, headers: { 'content-type': 'application/json' } }));
  await actualApi.updateReplyRule({ keyword: '首项', expressions: [' 首项 ', '第二项', '首项'], match_type: 'regexp', reply_content: '回复' }, 'account-1');
  // requestInput 保存 adapter 发出的请求对象或 URL。
  const requestInput = fetchMock.mock.calls[1][0] as RequestInfo | URL;
  // requestInit 保存 adapter 发出的请求初始化参数。
  const requestInit = fetchMock.mock.calls[1][1] as RequestInit | undefined;
  // request 保存便于读取请求体的标准 Request 视图。
  const request = requestInput instanceof Request ? requestInput : new Request(requestInput, requestInit);
  // payload 保存请求体中的兼容单值、多表达式和匹配模式字段。
  const payload = JSON.parse(await request.text()) as Record<string, unknown>;
  expect(payload).toMatchObject({ keyword: '首项', expressions: ['首项', '第二项'], match_type: 'regexp', item_id: '', item_ids: [], type: 'text', image_url: '' });
  vi.unstubAllGlobals();
});

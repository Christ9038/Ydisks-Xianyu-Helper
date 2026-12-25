// @vitest-environment jsdom
import { act,renderHook } from '@testing-library/react';
import { useState } from 'react';
import { afterEach,beforeEach,describe,expect,test,vi } from 'vitest';
import * as api from './api';
import { useRuleActions,type RuleActionsOptions } from './ruleActions';
import { AUTO_LOAD_DELAY_MS } from './useItemSkuPrefill';
import type { Card,DeliveryTemplate,Item,ShippingRule } from './types';

vi.mock('./api', /* branchApiMockFactory 提供规则动作分支测试的确定性 API 替身。 */ () => ({
  clearDefaultReplyRecords: vi.fn(), deleteDefaultReply: vi.fn(), deleteReplyRule: vi.fn(), deleteShippingRule: vi.fn(),
  getCards: vi.fn(), getDefaultReply: vi.fn(), getItems: vi.fn(), getItemSkuSpecs: vi.fn(/* emptySpecs 返回没有规格的读取结果。 */ async () => ({ multiSpec: true, skus: [] })), getShippingRules: vi.fn(),
  resolveAutomationRun: vi.fn(), resolveDeferredAutomationTask: vi.fn(),
  updateDefaultReply: vi.fn(), updateReplyRule: vi.fn(), updateShippingRule: vi.fn(),
}));

// itemFixture 是普通单规格商品。
const itemFixture = { cookie_id: 'account-1', item_id: 'item-1', item_title: '测试商品', is_multi_spec: false } as Item;
// multiItemFixture 是多规格商品，用于规格校验分支。
const multiItemFixture = { cookie_id: 'account-1', item_id: 'item-2', item_title: '多规格', is_multi_spec: true } as Item;
// templateFixture 是带一个卡密变量与一个自定义变量的发货模板。
const templateFixture = { id: 5, keys: ['card'], custom_keys: ['note'] } as unknown as DeliveryTemplate;

// harnessExtras 收集 Harness 暴露给断言的刷新替身与外部联动状态。
interface HarnessExtras {
  // loadAutomationRules 是自动化规则刷新替身。
  loadAutomationRules: ReturnType<typeof vi.fn>;
  // setActiveTab 记录外部联动切换的页签。
  setActiveTab: ReturnType<typeof vi.fn>;
  // onHandled 记录外部联动完成通知。
  onHandled: ReturnType<typeof vi.fn>;
}

// harnessOptions 允许单个用例覆盖账号、商品、模板和外部联动目标。
interface HarnessOptions {
  // account 是当前选中的账号，空串表示未选择。
  account?: string;
  // deliveryTemplates 是可选发货模板。
  deliveryTemplates?: DeliveryTemplate[];
  // initialDeliveryTarget 是商品页跳转目标。
  initialDeliveryTarget?: RuleActionsOptions['initialDeliveryTarget'];
}

// extras 保存最近一次渲染的 Harness 替身，供用例断言。
let extras: HarnessExtras;

// useHarness 创建带真实 React 状态的规则动作 Hook。
const useHarness = (config: HarnessOptions) => {
  // selectedAccountId 是测试中的当前账号。
  const [selectedAccountId, setSelectedAccountId] = useState(config.account ?? 'account-1');
  // items 是测试中的商品参考数据。
  const [items, setItems] = useState<Item[]>([itemFixture, multiItemFixture]);
  // setters 保存无需断言的外部联动写入函数。
  const [, setRules] = useState<ShippingRule[]>([]);
  // cards 占位保存外部联动写入的卡密。
  const [, setCards] = useState<Card[]>([]);
  // loading 占位保存加载指示器。
  const [, setLoading] = useState(false);
  extras = extras ?? ({} as HarnessExtras);
  // options 是 Hook 的完整依赖。
  const options: RuleActionsOptions = {
    selectedAccountId, setSelectedAccountId, setActiveTab: extras.setActiveTab as never, items, deliveryTemplates: config.deliveryTemplates,
    setAutomationRules: setRules, setCards, setItems, setLoading,
    loadAutomationRules: extras.loadAutomationRules as never, loadReferenceData: (/* refreshReference 模拟参考数据刷新。 */ async () => undefined) as never,
    loadReplyRules: (/* refreshReplies 模拟回复刷新。 */ async () => undefined) as never, loadDefaultReplies: (/* refreshDefaults 模拟默认回复刷新。 */ async () => undefined) as never,
    initialDeliveryTarget: config.initialDeliveryTarget, onDeliveryTargetHandled: extras.onHandled as never,
  };
  return useRuleActions(options);
};

// setup 渲染 Hook 并重置 extras。
const setup = (config: HarnessOptions = {}) => {
  extras = { loadAutomationRules: vi.fn(/* refreshRules 模拟规则刷新。 */ async () => undefined), setActiveTab: vi.fn(), onHandled: vi.fn() };
  return renderHook(/* 当前回调构建隔离的规则动作状态。 */ () => useHarness(config));
};

describe('useRuleActions 分支', /* 当前套件覆盖校验提示、异常路径、联动加载与轻提示计时。 */ () => {
  // alertMock 记录用户可见的原生提示。
  let alertMock: ReturnType<typeof vi.fn>;
  beforeEach(/* 当前回调重置 API 替身与全局对话框。 */ () => {
    vi.clearAllMocks();
    alertMock = vi.fn();
    vi.stubGlobal('alert', alertMock);
    vi.stubGlobal('confirm', vi.fn(/* acceptConfirm 总是确认。 */ () => true));
    vi.mocked(api.updateShippingRule).mockResolvedValue({ success: true } as never);
    vi.mocked(api.getCards).mockResolvedValue([]);
    vi.spyOn(console, 'error').mockImplementation(/* silenceConsole 屏蔽预期内的日志。 */ () => undefined);
    vi.spyOn(console, 'warn').mockImplementation(/* silenceConsole 屏蔽预期内的日志。 */ () => undefined);
  });
  afterEach(/* 当前回调还原全局替身与计时器。 */ () => { vi.unstubAllGlobals(); vi.restoreAllMocks(); vi.useRealTimers(); });

  test('未选账号可新建规则，保存仍须校验发货内容', /* 当前回调覆盖可选账号且不跳过内容校验。 */ async () => {
    // hook 是未选账号的规则动作。
    const hook = setup({ account: '' });
    act(/* 当前回调尝试新建规则。 */ () => hook.result.current.openNewAutomationRule());
    expect(hook.result.current.showAutomationModal).toBe(true);
    expect(alertMock).not.toHaveBeenCalled();
    act(/* 当前回调写入无账号草稿。 */ () => hook.result.current.setEditingAutomationRule({ trigger_type: 'order_paid', variants: [] }));
    await act(/* 当前回调保存无账号草稿。 */ async () => hook.result.current.handleSaveAutomationRule());
    expect(alertMock).toHaveBeenCalledWith('请选择发货卡密库存或发货模板');
    hook.unmount();
  });

  test('保存前校验卡密、模板绑定、自定义变量和多规格字段', /* 当前回调逐个触发发货规则校验提示。 */ async () => {
    // hook 是带模板与多规格商品的规则动作。
    const hook = setup({ deliveryTemplates: [templateFixture] });
    // save 写入草稿后执行保存。
    const save = async (/* draft 是待保存的规则草稿。 */ draft: Partial<ShippingRule>) => {
      act(/* 当前回调写入草稿。 */ () => hook.result.current.setEditingAutomationRule({ trigger_type: 'order_paid', cookie_id: 'account-1', item_id: 'item-1', ...draft }));
      await act(/* 当前回调保存草稿。 */ async () => hook.result.current.handleSaveAutomationRule());
    };
    await save({ variants: [] });
    expect(alertMock).toHaveBeenLastCalledWith('请选择发货卡密库存或发货模板');
    await save({ variants: [{ id: 'v', spec_name: '', spec_value: '', delivery_mode: 'template', delivery_count: 1, enabled: true } as never] });
    expect(alertMock).toHaveBeenLastCalledWith('请选择发货卡密库存或发货模板');
    await save({ variants: [{ id: 'v', spec_name: '', spec_value: '', delivery_mode: 'template', delivery_template_id: 99, delivery_count: 1, enabled: true } as never] });
    expect(alertMock).toHaveBeenLastCalledWith('请为发货模板的每个变量绑定卡密库存');
    await save({ variants: [{ id: 'v', spec_name: '', spec_value: '', delivery_mode: 'template', delivery_template_id: 5, template_bindings: [{ variable_key: 'card', card_id: 7 }], custom_variables: { note: ' ' }, delivery_count: 1, enabled: true } as never] });
    expect(alertMock).toHaveBeenLastCalledWith('请填写发货模板要求的全部自定义变量');
    await save({ item_id: 'item-2', variants: [{ id: 'v', spec_name: ' ', spec_value: 'x', card_id: 7, delivery_count: 1, enabled: true }] });
    expect(alertMock).toHaveBeenLastCalledWith('多规格商品必须填写每一行的规格名称和规格值');
    expect(api.updateShippingRule).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('求评价规则缺少文案时拒绝，改价目标非法时拒绝', /* 当前回调覆盖评价与改价专属校验。 */ async () => {
    // hook 是规则动作。
    const hook = setup();
    act(/* 当前回调打开评价规则。 */ () => hook.result.current.openNewAutomationRule('review_missing_timeout'));
    act(/* 当前回调清空求评价文案。 */ () => hook.result.current.setEditingAutomationRule(/* draft 是当前草稿。 */ draft => ({ ...draft, actions: [{ action_type: 'send_text', message_template: ' ', enabled: true, sort_order: 1 }] })));
    await act(/* 当前回调保存评价规则。 */ async () => hook.result.current.handleSaveAutomationRule());
    expect(alertMock).toHaveBeenLastCalledWith('请填写引导语');
    act(/* 当前回调切换到改价规则。 */ () => hook.result.current.handleTriggerChange('order_created'));
    act(/* 当前回调写入非法价格。 */ () => hook.result.current.updateAdjustPriceTarget('0'));
    await act(/* 当前回调保存非法改价。 */ async () => hook.result.current.handleSaveAutomationRule());
    expect(alertMock).toHaveBeenLastCalledWith('请填写 0.01 到 1000000 元、最多两位小数的目标价格');
    hook.unmount();
  });

  test('求评价三段消息保存时只提交启用动作并清理模板池', /* 当前回调覆盖三段消息的保存载荷与好评文案校验。 */ async () => {
    // hook 是规则动作。
    const hook = setup();
    act(/* 当前回调打开评价规则。 */ () => hook.result.current.openNewAutomationRule('review_missing_timeout'));
    // copyAction 是启用的好评文案动作，模板池含空白条目。
    const copyAction = { action_type: 'send_review_copy' as const, enabled: true, sort_order: 2, config_json: JSON.stringify({ source: 'pool', pool: [' ', '很好用'], random: true }) };
    act(/* 当前回调写入引导语与好评文案动作。 */ () => hook.result.current.setEditingAutomationRule(/* draft 是当前草稿。 */ draft => ({
      ...draft, actions: [{ action_type: 'send_text', message_template: '亲，麻烦评价', enabled: true, sort_order: 1 }, copyAction],
    })));
    await act(/* 当前回调保存三段规则。 */ async () => hook.result.current.handleSaveAutomationRule());
    // saved 是提交给接口的规则。
    const saved = vi.mocked(api.updateShippingRule).mock.calls.at(-1)?.[0];
    expect(saved?.actions?.map(/* 当前回调取动作类型。 */ action => action.action_type)).toEqual(['send_text', 'send_review_copy']);
    expect(JSON.parse(saved?.actions?.[1].config_json || '{}').pool).toEqual(['很好用']);
    expect(saved?.actions?.[1].delay_seconds).toBeGreaterThanOrEqual(0);

    act(/* 当前回调把模板池清空。 */ () => hook.result.current.setEditingAutomationRule(/* draft 是当前草稿。 */ draft => ({
      ...draft, actions: [{ ...copyAction, config_json: JSON.stringify({ source: 'pool', pool: [] }) }],
    })));
    await act(/* 当前回调再次保存。 */ async () => hook.result.current.handleSaveAutomationRule());
    expect(alertMock).toHaveBeenLastCalledWith('请至少添加一条好评模板');
    hook.unmount();
  });

  test('保存失败时提示错误并允许再次提交', /* 当前回调覆盖保存异常分支。 */ async () => {
    vi.mocked(api.updateShippingRule).mockRejectedValueOnce(new Error('boom'));
    // hook 是规则动作。
    const hook = setup();
    act(/* 当前回调打开新规则。 */ () => hook.result.current.openNewAutomationRule());
    act(/* 当前回调填入合法规格。 */ () => hook.result.current.updateVariant(0, { card_id: 7 }));
    await act(/* 当前回调保存并遇到失败。 */ async () => hook.result.current.handleSaveAutomationRule());
    expect(alertMock).toHaveBeenLastCalledWith('保存失败：boom');
    expect(hook.result.current.automationSubmitState.submitting).toBe(false);
    hook.unmount();
  });

  test('触发类型切换、商品切换与规格追加更新草稿', /* 当前回调覆盖草稿变换函数。 */ () => {
    // hook 是规则动作。
    const hook = setup();
    act(/* 当前回调在无草稿时调用变换，应被忽略。 */ () => { hook.result.current.handleTriggerChange('order_paid'); hook.result.current.handleAutomationItemChange('x'); hook.result.current.updateVariant(0, {}); hook.result.current.updateAdjustPriceTarget('1'); hook.result.current.updateAdjustPriceNotifyText('t'); hook.result.current.appendDeliveryContent(); });
    expect(hook.result.current.editingAutomationRule).toBeNull();
    act(/* 当前回调打开新规则并切到多规格商品。 */ () => hook.result.current.openNewAutomationRule());
    act(/* 当前回调选择多规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-2'));
    expect(hook.result.current.isMultiSpecRule).toBe(true);
    act(/* 当前回调写入规格后追加一行。 */ () => hook.result.current.updateVariant(0, { spec_name: '颜色', spec_value: '红', card_id: 3 }));
    act(/* 当前回调追加规格行。 */ () => hook.result.current.appendDeliveryContent());
    expect(hook.result.current.displayVariants[1]).toMatchObject({ spec_name: '颜色', spec_value: '红' });
    act(/* 当前回调切换到评价触发。 */ () => hook.result.current.handleTriggerChange('review_missing_timeout'));
    expect(hook.result.current.editingAutomationRule?.variants).toEqual([]);
    act(/* 当前回调为已有提醒动作更新文案并为缺失时追加。 */ () => hook.result.current.handleTriggerChange('order_created'));
    act(/* 当前回调首次写入提醒。 */ () => hook.result.current.updateAdjustPriceNotifyText('a'));
    act(/* 当前回调覆盖已有提醒。 */ () => hook.result.current.updateAdjustPriceNotifyText('b'));
    expect(hook.result.current.editingAutomationRule?.actions?.filter(/* action 是当前动作。 */ action => action.action_type === 'send_text')).toHaveLength(1);
    hook.unmount();
  });

  test('打开已有规则复制动作与规格，并支持切换启用状态', /* 当前回调覆盖 openAutomationRule 与 toggle。 */ async () => {
    // rule 是已有的评价规则。
    const rule = { id: 'r1', cookie_id: 'account-1', trigger_type: 'review_missing_timeout', enabled: true, config_json: '', actions: [], variants: [] } as unknown as ShippingRule;
    // hook 是规则动作。
    const hook = setup();
    act(/* 当前回调打开已有规则。 */ () => hook.result.current.openAutomationRule(rule));
    expect(hook.result.current.showAutomationModal).toBe(true);
    expect(hook.result.current.editingAutomationRule?.actions?.length).toBeGreaterThan(0);
    await act(/* 当前回调切换启用。 */ async () => hook.result.current.handleToggleAutomation(rule));
    expect(api.updateShippingRule).toHaveBeenCalledWith(expect.objectContaining({ enabled: false }));
    vi.mocked(api.updateShippingRule).mockRejectedValueOnce(new Error('x'));
    await act(/* 当前回调切换失败。 */ async () => hook.result.current.handleToggleAutomation(rule));
    expect(alertMock).toHaveBeenLastCalledWith('操作失败：x');
    hook.unmount();
  });

  test('删除与恢复动作：取消确认不请求，失败时提示', /* 当前回调覆盖 confirm 取消与异常分支。 */ async () => {
    // hook 是规则动作。
    const hook = setup();
    // confirmMock 控制确认对话框结果。
    const confirmMock = vi.fn(/* rejectConfirm 总是取消。 */ () => false);
    vi.stubGlobal('confirm', confirmMock);
    await act(/* 当前回调在取消确认下执行全部动作。 */ async () => {
      await hook.result.current.handleDeleteAutomation('r');
      await hook.result.current.handleResolveRunIssue(1, 'continue');
      await hook.result.current.handleResolveDeferredIssue(1, 'dismiss');
      await hook.result.current.handleDeleteReply('r');
      await hook.result.current.handleDeleteDefaultReply('a');
      await hook.result.current.handleClearDefaultReplyRecords('a');
    });
    expect(api.deleteShippingRule).not.toHaveBeenCalled();
    expect(api.resolveAutomationRun).not.toHaveBeenCalled();
    confirmMock.mockReturnValue(true);
    vi.mocked(api.deleteShippingRule).mockRejectedValueOnce(new Error('d'));
    vi.mocked(api.resolveAutomationRun).mockRejectedValue(new Error('r'));
    vi.mocked(api.resolveDeferredAutomationTask).mockRejectedValue(new Error('t'));
    vi.mocked(api.deleteDefaultReply).mockRejectedValue(new Error('dd'));
    vi.mocked(api.clearDefaultReplyRecords).mockRejectedValue(new Error('cc'));
    await act(/* 当前回调在确认下触发各失败分支。 */ async () => {
      await hook.result.current.handleDeleteAutomation('r');
      await hook.result.current.handleResolveRunIssue(1, 'retry');
      await hook.result.current.handleResolveRunIssue(1, 'cancel');
      await hook.result.current.handleResolveDeferredIssue(1, 'retry');
      await hook.result.current.handleDeleteDefaultReply('a');
      await hook.result.current.handleClearDefaultReplyRecords('a');
    });
    // message 是各失败分支期望出现的用户提示。
    for (const /* message 是各失败分支期望出现的用户提示。 */ message of ['删除失败：d', '处理失败：r', '处理失败：t', '删除失败：dd', '清空失败：cc']) expect(alertMock).toHaveBeenCalledWith(message);
    hook.unmount();
  });

  test('关键词回复：删除失败、图片类型校验、轻提示自动消失', /* 当前回调覆盖回复规则剩余分支与计时器。 */ async () => {
    vi.useFakeTimers();
    vi.mocked(api.deleteReplyRule).mockRejectedValueOnce(new Error('del'));
    // hook 是规则动作。
    const hook = setup();
    await act(/* 当前回调删除失败。 */ async () => hook.result.current.handleDeleteReply('r'));
    expect(hook.result.current.toast).toEqual({ type: 'error', text: '删除失败：del' });
    act(/* 当前回调再次提示以重置计时。 */ () => hook.result.current.showReplyToast('success', 'ok'));
    act(/* 当前回调推进到提示消失。 */ () => { vi.advanceTimersByTime(3000); });
    expect(hook.result.current.toast).toBeNull();
    act(/* 当前回调打开图片回复草稿且缺图。 */ () => { hook.result.current.handleAddReplyRule(); });
    act(/* 当前回调写入缺图的图片类型草稿。 */ () => hook.result.current.setEditingReplyRule({ keyword: 'k', type: 'image', image_url: ' ' }));
    await act(/* 当前回调保存缺图草稿。 */ async () => hook.result.current.handleSaveReplyRule());
    expect(api.updateReplyRule).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('默认回复：未选账号、读取失败不打开、校验与保存失败', /* 当前回调覆盖默认回复剩余分支。 */ async () => {
    // hook 是未选账号时的规则动作。
    const empty = setup({ account: '' });
    await act(/* 当前回调在未选账号时打开默认回复。 */ async () => empty.result.current.openDefaultReplyModal());
    expect(alertMock).toHaveBeenLastCalledWith('请先选择账号');
    empty.unmount();
    vi.mocked(api.getDefaultReply).mockRejectedValueOnce(new Error('x'));
    // hook 是已选账号的规则动作。
    const hook = setup();
    await act(/* 当前回调读取失败时不打开空表单。 */ async () => hook.result.current.openDefaultReplyModal());
    expect(hook.result.current.showDefaultModal).toBe(false);
    expect(alertMock).toHaveBeenLastCalledWith('读取默认回复失败：x');
    await act(/* 当前回调保存启用但无内容的配置。 */ async () => { hook.result.current.setDefaultForm({ cookie_id: 'account-1', enabled: true, reply_content: ' ', reply_once: false, reply_image_url: '', reply_library_image_id: 0 }); });
    await act(/* 当前回调保存无内容配置。 */ async () => hook.result.current.handleSaveDefaultReply());
    expect(alertMock).toHaveBeenLastCalledWith('启用默认回复时，请填写回复内容或选择/填写图片');
    act(/* 当前回调清空账号。 */ () => hook.result.current.setDefaultForm({ cookie_id: '', enabled: false, reply_content: '', reply_once: false, reply_image_url: '', reply_library_image_id: 0 }));
    await act(/* 当前回调保存无账号配置。 */ async () => hook.result.current.handleSaveDefaultReply());
    expect(alertMock).toHaveBeenLastCalledWith('请先选择账号');
    vi.mocked(api.updateDefaultReply).mockRejectedValueOnce(new Error('sv'));
    act(/* 当前回调写入合法配置。 */ () => hook.result.current.setDefaultForm({ cookie_id: 'account-1', enabled: true, reply_content: 'hi', reply_once: false, reply_image_url: '', reply_library_image_id: 0 }));
    await act(/* 当前回调保存失败。 */ async () => hook.result.current.handleSaveDefaultReply());
    expect(alertMock).toHaveBeenLastCalledWith(expect.stringContaining('sv'));
    hook.unmount();
  });

  test('商品页联动：已有规则直接打开，缺失时按商品建草稿', /* 当前回调覆盖外部跳转加载的两个分支。 */ async () => {
    // existing 是目标商品已有的订单支付规则。
    const existing = { id: 'e', cookie_id: 'account-1', item_id: 'item-1', trigger_type: 'order_paid', actions: [], variants: [] } as unknown as ShippingRule;
    vi.mocked(api.getShippingRules).mockResolvedValue([existing]);
    vi.mocked(api.getItems).mockResolvedValue([itemFixture]);
    // linked 是命中已有规则的联动渲染。
    const linked = setup({ initialDeliveryTarget: { cookieId: 'account-1', itemId: 'item-1' } as never });
    await act(/* 当前回调等待联动加载完成。 */ async () => { await Promise.resolve(); });
    await vi.waitFor(/* 当前回调等待弹窗打开。 */ () => expect(linked.result.current.showAutomationModal).toBe(true));
    expect(linked.result.current.editingAutomationRule?.id).toBe('e');
    expect(extras.onHandled).toHaveBeenCalled();
    linked.unmount();
    vi.mocked(api.getShippingRules).mockResolvedValue([]);
    vi.mocked(api.getCards).mockRejectedValue(new Error('cards'));
    // draftHook 是目标商品没有规则的联动渲染。
    const draftHook = setup({ initialDeliveryTarget: { cookieId: 'account-1', itemId: 'item-1' } as never });
    await vi.waitFor(/* 当前回调等待草稿弹窗。 */ () => expect(draftHook.result.current.showAutomationModal).toBe(true));
    expect(draftHook.result.current.editingAutomationRule).toMatchObject({ item_id: 'item-1', item_title: '测试商品' });
    draftHook.unmount();
  });

  test('商品页联动加载失败时提示并仍通知父页面', /* 当前回调覆盖联动异常分支。 */ async () => {
    vi.mocked(api.getShippingRules).mockRejectedValue(new Error('net'));
    vi.mocked(api.getItems).mockResolvedValue([]);
    // hook 是联动失败的渲染。
    const hook = setup({ initialDeliveryTarget: { cookieId: 'account-1', itemId: 'item-1' } as never });
    await vi.waitFor(/* 当前回调等待失败提示。 */ () => expect(alertMock).toHaveBeenCalledWith('无法加载该商品的自动化规则'));
    await vi.waitFor(/* 当前回调等待父页面通知。 */ () => expect(extras.onHandled).toHaveBeenCalled());
    hook.unmount();
  });

  test('商品页联动在卸载后不再写入状态', /* 当前回调覆盖 cancelled 早退。 */ async () => {
    // release 在测试中延后释放规则列表请求。
    let release: (value: ShippingRule[]) => void = () => undefined;
    vi.mocked(api.getShippingRules).mockReturnValue(new Promise<ShippingRule[]>(/* resolve 暴露给测试控制释放时机。 */ resolve => { release = resolve; }));
    vi.mocked(api.getItems).mockResolvedValue([]);
    // hook 是即将卸载的联动渲染。
    const hook = setup({ initialDeliveryTarget: { cookieId: 'account-1', itemId: 'item-1' } as never });
    hook.unmount();
    await act(/* 当前回调释放请求。 */ async () => { release([]); await Promise.resolve(); });
    expect(extras.onHandled).not.toHaveBeenCalled();
  });

  test('切换触发类型保留商品名称匹配条件', /* 当前回调验证规则范围不会被悄悄扩大到全部商品。 */ () => {
    // hook 是规则动作。
    const hook = setup();
    act(/* 打开新规则。 */ () => hook.result.current.openNewAutomationRule('order_paid'));
    act(/* 写入名称匹配条件。 */ () => hook.result.current.setEditingAutomationRule({ ...hook.result.current.editingAutomationRule, config_json: '{"product_match_mode":"name","product_name":"会员","product_spec":"multi","allow_all_items":true}' }));
    act(/* 切换触发类型。 */ () => hook.result.current.handleTriggerChange('buyer_reviewed'));
    expect(JSON.parse(hook.result.current.editingAutomationRule?.config_json || '')).toEqual({ product_match_mode: 'name', product_name: '会员', product_spec: 'multi' });
    hook.unmount();
  });

  test('默认回复连续改选账号时只采用最后一次读取', /* 当前回调验证旧账号配置不会写入新账号表单。 */ async () => {
    // releases 依次保存两次读取的完成器。
    const releases: Array<(content: string) => void> = [];
    vi.mocked(api.getDefaultReply).mockImplementation(/* 每次读取保持未完成。 */ () => new Promise(/* resolve 完成一次读取。 */ resolve => { releases.push(/* content 是返回的回复内容。 */ content => resolve({ enabled: true, reply_content: content, reply_once: false } as never)); }));
    // hook 是规则动作。
    const hook = setup();
    // tasks 是先后两个账号的读取。
    let tasks: Promise<unknown>[] = [];
    act(/* 连续选择两个账号。 */ () => { tasks = ['a', 'b'].map(/* id 是被选择的账号。 */ id => hook.result.current.openDefaultReplyModal(id)); });
    await act(/* 新账号先返回，旧账号后返回。 */ async () => { releases[1]('新'); releases[0]('旧'); await Promise.all(tasks); });
    expect(hook.result.current.defaultForm).toMatchObject({ cookie_id: 'b', reply_content: '新' });
    hook.unmount();
  });

  // twoSpecs 是多规格商品的两个平台规格。
  const twoSpecs = { multiSpec: true, skus: ['红', '蓝'].map(/* value 生成平台规格。 */ value => ({ specName: '颜色', specValue: value, label: value, priceCents: 100 })) };

  test('选中多规格商品自动预制规格，切换商品清理未配置行', /* 当前回调覆盖自动读取、清理与手动重读。 */ async () => {
    vi.mocked(api.getItemSkuSpecs).mockResolvedValue(twoSpecs);
    // hook 是规则动作渲染。
    const hook = setup();
    act(/* 当前回调新建草稿。 */ () => hook.result.current.openNewAutomationRule());
    act(/* 当前回调选中单规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-1'));
    expect(api.getItemSkuSpecs).not.toHaveBeenCalled();
    act(/* 当前回调尝试对未绑定多规格的草稿切换。 */ () => hook.result.current.handleAutomationItemChange(''));
    act(/* 当前回调在没有商品时点击重读。 */ () => hook.result.current.reloadSkuSpecs());
    expect(api.getItemSkuSpecs).not.toHaveBeenCalled();
    act(/* 当前回调选中多规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-2'));
    await vi.waitFor(/* 等待选择稳定后的读取结果。 */ () => expect(hook.result.current.skuPrefill.status).toBe('ready'), { timeout: 5000 });
    expect(api.getItemSkuSpecs).toHaveBeenCalledTimes(1);
    expect(hook.result.current.displayVariants.map(/* row 取规格值。 */ row => row.spec_value)).toEqual(['红', '蓝']);
    await act(/* 当前回调点击重新读取。 */ async () => hook.result.current.reloadSkuSpecs());
    expect(api.getItemSkuSpecs).toHaveBeenCalledTimes(2);
    expect(hook.result.current.displayVariants).toHaveLength(2);
    act(/* 当前回调切回单规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-1'));
    expect(hook.result.current.displayVariants).toHaveLength(1);
    expect(hook.result.current.displayVariants[0].spec_value).toBe('');
    hook.unmount();
  });

  test('改价规则选中多规格商品与打开已有规则都不读取平台', /* 当前回调验证请求频率边界。 */ async () => {
    // hook 是规则动作渲染。
    const hook = setup();
    act(/* 当前回调新建改价草稿。 */ () => hook.result.current.openNewAutomationRule('order_created'));
    await act(/* 当前回调选中多规格商品。 */ async () => hook.result.current.handleAutomationItemChange('item-2'));
    await act(/* 当前回调打开已有多规格规则。 */ async () => hook.result.current.openAutomationRule({ id: 'r', cookie_id: 'account-1', item_id: 'item-2', trigger_type: 'order_paid', variants: [], actions: [] } as unknown as ShippingRule));
    // 切到改价再切回：已保存的规则仍不自动读取。
    act(/* 切到改价。 */ () => hook.result.current.handleTriggerChange('order_created'));
    act(/* 切回付款发货。 */ () => hook.result.current.handleTriggerChange('order_paid'));
    expect(hook.result.current.skuPrefill.status).toBe('idle');
    await act(/* 超过自动读取的等待时间。 */ async () => { await new Promise(/* resolve 结束等待。 */ resolve => { setTimeout(resolve, AUTO_LOAD_DELAY_MS + 50); }); });
    expect(api.getItemSkuSpecs).not.toHaveBeenCalled();
    hook.unmount();
  });

  test('切换触发类型后重新补齐规格并复用已读取结果', /* 当前回调覆盖先改价后发货、往返切换和读取中切换。 */ async () => {
    vi.mocked(api.getItemSkuSpecs).mockResolvedValue(twoSpecs);
    // hook 是规则动作渲染。
    const hook = setup();
    // values 返回当前规格值。
    const values = () => hook.result.current.displayVariants.map(/* row 取规格值。 */ row => row.spec_value);
    // change 切换触发类型。
    const change = (trigger: 'order_paid' | 'order_created' | 'buyer_reviewed') => act(/* 执行切换。 */ () => hook.result.current.handleTriggerChange(trigger));
    act(/* 新建改价草稿。 */ () => hook.result.current.openNewAutomationRule('order_created'));
    act(/* 选中多规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-2'));
    expect(hook.result.current.skuPrefill.status).toBe('idle');
    change('order_paid');
    expect(hook.result.current.skuPrefill.status).toBe('loading');
    change('order_created');
    change('order_paid');
    await vi.waitFor(/* 等待读取完成。 */ () => expect(values()).toEqual(['红', '蓝']), { timeout: 5000 });
    act(/* 配置第一行。 */ () => hook.result.current.updateVariant(0, { card_id: 7 }));
    change('buyer_reviewed');
    expect(hook.result.current.displayVariants[0].card_id).toBe(7);
    change('order_created');
    expect(hook.result.current.editingAutomationRule?.variants).toEqual([]);
    change('order_paid');
    expect(values()).toEqual(['红', '蓝']);
    expect(api.getItemSkuSpecs).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('新建卡密按行标识回填最新草稿，发起行消失时不写入', /* 当前回调防止规格读取期间错配或覆盖。 */ async () => {
    vi.mocked(api.getItemSkuSpecs).mockResolvedValue(twoSpecs);
    // hook 是规则动作渲染。
    const hook = setup();
    expect(hook.result.current.fillCreatedCard('blank', 9)).toBe(false);
    act(/* 新建草稿。 */ () => hook.result.current.openNewAutomationRule());
    act(/* 选中多规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-2'));
    // blankKey 是读取完成前唯一空白行的标识。
    const blankKey = hook.result.current.displayVariants[0].row_key || '';
    // fill 是读取完成前捕获的旧回调，模拟弹窗等待期间的闭包。
    const fill = hook.result.current.fillCreatedCard;
    await vi.waitFor(/* 等待规格行。 */ () => expect(hook.result.current.displayVariants).toHaveLength(2), { timeout: 5000 });
    // filled 记录回填是否成功。
    let filled = true;
    act(/* 空白行已被规格行取代。 */ () => { filled = fill(blankKey, 9); });
    expect(filled).toBe(false);
    expect(hook.result.current.displayVariants.map(/* row 取卡密。 */ row => row.card_id)).toEqual([0, 0]);
    // blueKey 是“蓝”行的标识。
    const blueKey = hook.result.current.displayVariants[1].row_key || '';
    act(/* 删除“红”行，使“蓝”行号改变。 */ () => hook.result.current.setEditingAutomationRule(/* current 是最新草稿。 */ current => ({ ...current, variants: current?.variants?.slice(1) })));
    act(/* 用旧回调回填“蓝”。 */ () => { filled = fill(blueKey, 9); });
    expect(filled).toBe(true);
    expect(hook.result.current.displayVariants).toMatchObject([{ spec_value: '蓝', card_id: 9 }]);
    act(/* 改为模板发货。 */ () => hook.result.current.updateVariant(0, { delivery_mode: 'template', card_id: 0, template_bindings: [{ variable_key: 'card', card_id: 0, delivery_count: 1 }] }));
    act(/* 依次尝试直接回填、未知变量和正确变量。 */ () => { filled = fill(blueKey, 8); });
    expect(filled).toBe(false);
    act(/* 变量不存在。 */ () => { filled = fill(blueKey, 8, 'other'); });
    expect(filled).toBe(false);
    act(/* 回填模板变量。 */ () => { filled = fill(blueKey, 8, 'card'); });
    expect(filled).toBe(true);
    expect(hook.result.current.displayVariants[0]).toMatchObject({ card_id: 0, template_bindings: [{ variable_key: 'card', card_id: 8 }] });
    act(/* 清空全部行，界面显示占位行。 */ () => hook.result.current.setEditingAutomationRule(/* current 是最新草稿。 */ current => ({ ...current, variants: [] })));
    act(/* 回填占位行。 */ () => { filled = fill(hook.result.current.displayVariants[0].row_key || '', 7); });
    expect(filled).toBe(true);
    expect(hook.result.current.editingAutomationRule?.variants).toMatchObject([{ card_id: 7 }]);
    hook.unmount();
  });

  test('读取失败后切换触发类型不自动重试', /* 当前回调防止风控后重复请求。 */ async () => {
    vi.mocked(api.getItemSkuSpecs).mockRejectedValueOnce(new Error('需要安全验证'));
    // hook 是规则动作渲染。
    const hook = setup();
    act(/* 新建草稿。 */ () => hook.result.current.openNewAutomationRule());
    act(/* 选中多规格商品。 */ () => hook.result.current.handleAutomationItemChange('item-2'));
    await vi.waitFor(/* 等待失败。 */ () => expect(hook.result.current.skuPrefill.status).toBe('failed'), { timeout: 5000 });
    act(/* 切到改价。 */ () => hook.result.current.handleTriggerChange('order_created'));
    act(/* 切回付款发货。 */ () => hook.result.current.handleTriggerChange('order_paid'));
    expect(hook.result.current.skuPrefill.status).toBe('failed');
    expect(api.getItemSkuSpecs).toHaveBeenCalledTimes(1);
    hook.unmount();
  });

  test('商品页联动到没有规则的多规格商品时预制一次规格', /* 当前回调覆盖联动读取。 */ async () => {
    vi.mocked(api.getShippingRules).mockResolvedValue([]);
    vi.mocked(api.getItems).mockResolvedValue([itemFixture, multiItemFixture]);
    vi.mocked(api.getItemSkuSpecs).mockResolvedValue(twoSpecs);
    // target 是稳定的联动目标。
    const target = { cookieId: 'account-1', itemId: 'item-2' } as never;
    // hook 是联动渲染。
    const hook = setup({ initialDeliveryTarget: target });
    await vi.waitFor(/* 当前回调等待规格行。 */ () => expect(hook.result.current.displayVariants).toHaveLength(2), { timeout: 5000 });
    hook.unmount();
  });

  test('保存多规格规则时确认后跳过未配置行，取消则不保存', /* 当前回调覆盖确认、取消与全部未配置。 */ async () => {
    // hook 是规则动作渲染。
    const hook = setup();
    // rows 是一行已配置、一行未配置的规格。
    const rows = [{ spec_name: '颜色', spec_value: '红', card_id: 0, delivery_count: 1, enabled: true }, { spec_name: '颜色', spec_value: '蓝', card_id: 7, delivery_count: 1, enabled: true }];
    // save 写入草稿后保存。
    const save = async (/* variants 是草稿规格行。 */ variants: typeof rows) => {
      act(/* 当前回调写入草稿。 */ () => hook.result.current.setEditingAutomationRule({ trigger_type: 'order_paid', cookie_id: 'account-1', item_id: 'item-2', variants }));
      await act(/* 当前回调保存草稿。 */ async () => hook.result.current.handleSaveAutomationRule());
    };
    await save([rows[0]]);
    expect(alertMock).toHaveBeenLastCalledWith('请选择发货卡密库存或发货模板');
    expect(confirm).not.toHaveBeenCalled();
    vi.mocked(confirm).mockReturnValueOnce(false);
    await save(rows);
    expect(vi.mocked(confirm).mock.calls[0][0]).toContain('- 红');
    expect(api.updateShippingRule).not.toHaveBeenCalled();
    expect(hook.result.current.editingAutomationRule?.variants).toHaveLength(2);
    await save(rows);
    expect(api.updateShippingRule).toHaveBeenCalledTimes(1);
    expect(vi.mocked(api.updateShippingRule).mock.calls[0][0].variants?.map(/* row 取规格值。 */ row => row.spec_value)).toEqual(['蓝']);
    hook.unmount();
  });
});

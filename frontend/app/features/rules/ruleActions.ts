import { useCallback,useEffect,useMemo,useRef,useState,type Dispatch,type SetStateAction } from 'react';
import {
clearDefaultReplyRecords,
deleteDefaultReply,
deleteReplyRule,
deleteShippingRule,
getCards,
getDefaultReply,
getItems,
getShippingRules,
resolveAutomationRun,
resolveDeferredAutomationTask,
updateDefaultReply,
updateReplyRule,
updateShippingRule,
} from './api';
import { precheckRegexpExpression } from './regexpPrecheck';
import { finishRuleSubmission,idleRuleSubmitState,startRuleSubmission,type RuleSubmitState } from './interactionState';
import type { AutomationTriggerType,Card,DefaultReplyForm,DeliveryTemplate,Item,ReplyRule,RulesProps,RulesTab,ShippingRule,ShippingVariant } from './types';
import { buildReviewActions,parseReviewPlan,validateReviewPlan } from './reviewPlan';
import { adjustPriceTarget,boolFlag,buildAdjustPriceConfig,buildReviewConfig,cardActionsForTrigger,defaultRuleName,emptyVariant,hasCompleteTemplateBindings,isValidAdjustPrice,parseJSONObject,shouldReplaceGeneratedName,triggerMeta,productMatchConfig,variantPatchForCreatedCard,withAllItemsConfirmation } from './utils';
import { BLANK_ROW_KEY,isDeliveryTrigger,isVariantConfigured,ruleItemKey,skippedVariantsPrompt,withoutPrefilledVariants,withRowKeys } from './skuPrefill';
import { useItemSkuPrefill,type SkuPrefillState } from './useItemSkuPrefill';
import type { ToastValue } from './components/Toast';

// RULE_TOAST_DURATION_MS 是关键词回复操作轻提示的展示时长（毫秒）。
const RULE_TOAST_DURATION_MS = 3000;

// RuleActionsOptions 描述规则动作协调器依赖的页面数据、刷新函数和外部联动目标。
export interface RuleActionsOptions {
  // selectedAccountId 保存当前规则页面选择的账号。
  selectedAccountId: string;
  // setSelectedAccountId 更新当前规则页面选择的账号。
  setSelectedAccountId: Dispatch<SetStateAction<string>>;
  // setActiveTab 将外部联动切换到自动化页签。
  setActiveTab: Dispatch<SetStateAction<RulesTab>>;
  // items 保存规则编辑器可绑定的商品列表。
  items: Item[];
  // deliveryTemplates 保存发货模板编辑器可选的模板列表。
  deliveryTemplates?: DeliveryTemplate[];
  // setAutomationRules 写入外部联动场景加载的自动化规则。
  setAutomationRules: Dispatch<SetStateAction<ShippingRule[]>>;
  // setCards 写入外部联动场景加载的卡密库存。
  setCards: Dispatch<SetStateAction<Card[]>>;
  // setItems 写入外部联动场景加载的商品列表。
  setItems: Dispatch<SetStateAction<Item[]>>;
  // setLoading 更新规则页面的加载指示器。
  setLoading: Dispatch<SetStateAction<boolean>>;
  // loadAutomationRules 刷新自动化规则和异常任务。
  loadAutomationRules: () => Promise<void>;
  // loadReferenceData 刷新规则编辑器参考数据。
  loadReferenceData: () => Promise<void>;
  // loadReplyRules 刷新关键词回复规则。
  loadReplyRules: () => Promise<void>;
  // loadDefaultReplies 刷新账号默认回复。
  loadDefaultReplies: () => Promise<void>;
  // initialDeliveryTarget 保存商品页跳转到规则页的目标。
  initialDeliveryTarget?: RulesProps['initialDeliveryTarget'];
  // onDeliveryTargetHandled 通知父页面外部跳转已完成。
  onDeliveryTargetHandled?: () => void;
}

// RuleActionsState 暴露规则页弹窗状态、编辑草稿和业务动作。
export interface RuleActionsState {
  // showAutomationModal 表示自动化规则弹窗是否打开。
  showAutomationModal: boolean;
  // setShowAutomationModal 更新自动化规则弹窗展示状态。
  setShowAutomationModal: Dispatch<SetStateAction<boolean>>;
  // showReplyModal 表示关键词回复弹窗是否打开。
  showReplyModal: boolean;
  // setShowReplyModal 更新关键词回复弹窗展示状态。
  setShowReplyModal: Dispatch<SetStateAction<boolean>>;
  // showDefaultModal 表示默认回复弹窗是否打开。
  showDefaultModal: boolean;
  // setShowDefaultModal 更新默认回复弹窗展示状态。
  setShowDefaultModal: Dispatch<SetStateAction<boolean>>;
  // automationSubmitState 保存自动化规则提交状态。
  automationSubmitState: RuleSubmitState;
  // replySubmitState 保存关键词回复提交状态。
  replySubmitState: RuleSubmitState;
  // defaultReplySubmitState 保存默认回复提交状态。
  defaultReplySubmitState: RuleSubmitState;
  // editingAutomationRule 保存当前自动化规则草稿。
  editingAutomationRule: Partial<ShippingRule> | null;
  // setEditingAutomationRule 更新自动化规则草稿。
  setEditingAutomationRule: Dispatch<SetStateAction<Partial<ShippingRule> | null>>;
  // editingReplyRule 保存当前关键词回复草稿。
  editingReplyRule: Partial<ReplyRule> | null;
  // setEditingReplyRule 更新关键词回复草稿。
  setEditingReplyRule: Dispatch<SetStateAction<Partial<ReplyRule> | null>>;
  // defaultForm 保存当前默认回复草稿。
  defaultForm: DefaultReplyForm;
  // setDefaultForm 更新默认回复草稿。
  setDefaultForm: Dispatch<SetStateAction<DefaultReplyForm>>;
  // selectedRuleItem 保存当前规则草稿绑定的商品。
  selectedRuleItem: Item | undefined;
  // isMultiSpecRule 表示当前商品是否需要多规格字段。
  isMultiSpecRule: boolean;
  // currentTrigger 保存当前规则草稿的触发类型。
  currentTrigger: AutomationTriggerType;
  // currentMeta 保存当前触发类型的展示元数据。
  currentMeta: typeof triggerMeta[AutomationTriggerType];
  // reviewConfig 保存当前评价规则配置对象。
  reviewConfig: Record<string, unknown>;
  // displayVariants 保存至少包含一行的规格草稿。
  displayVariants: ShippingVariant[];
  // buildAutomationDraft 创建指定触发类型的规则草稿。
  buildAutomationDraft: (trigger?: AutomationTriggerType, cookieID?: string, itemID?: string) => Partial<ShippingRule>;
  // openAutomationRule 打开指定自动化规则的编辑弹窗。
  openAutomationRule: (rule: ShippingRule) => void;
  // openNewAutomationRule 打开新建自动化规则弹窗。
  openNewAutomationRule: (trigger?: AutomationTriggerType) => void;
  // handleTriggerChange 切换当前规则的触发类型。
  handleTriggerChange: (trigger: AutomationTriggerType) => void;
  // handleAutomationItemChange 切换当前规则绑定的商品。
  handleAutomationItemChange: (itemID: string) => void;
  // skuPrefill 保存当前商品的规格读取状态。
  skuPrefill: SkuPrefillState;
  // reloadSkuSpecs 由用户点击触发，重新读取当前商品规格并补齐缺少的行。
  reloadSkuSpecs: () => void;
  // dropPrefilledVariants 返回去掉当前商品未配置预制行后的发货行，供切换账号或匹配方式时使用。
  dropPrefilledVariants: () => ShippingVariant[];
  // updateVariant 更新指定发货规格的字段。
  updateVariant: (index: number, patch: Partial<ShippingVariant>) => void;
  // fillCreatedCard 把新建卡密回填到指定标识的发货行；该行已不存在或发货方式已改变时不修改草稿并返回 false。
  fillCreatedCard: (rowKey: string, cardId: number, variableKey?: string) => boolean;
  // updateAdjustPriceTarget 更新拍下改价草稿的目标价格。
  updateAdjustPriceTarget: (targetPrice: string) => void;
  // updateAdjustPriceNotifyText 更新拍下改价草稿的可选买家提醒文案。
  updateAdjustPriceNotifyText: (text: string) => void;
  // appendDeliveryContent 追加一行发货规格。
  appendDeliveryContent: () => void;
  // handleSaveAutomationRule 保存当前自动化规则。
  handleSaveAutomationRule: () => Promise<void>;
  // handleDeleteAutomation 删除指定自动化规则。
  handleDeleteAutomation: (id: string) => Promise<void>;
  // handleToggleAutomation 切换指定自动化规则启用状态。
  handleToggleAutomation: (rule: ShippingRule) => Promise<void>;
  // handleResolveRunIssue 处理暂停中的自动化运行。
  handleResolveRunIssue: (id: number, resolution: 'continue' | 'retry' | 'cancel') => Promise<void>;
  // handleResolveDeferredIssue 处理等待重试的自动化任务。
  handleResolveDeferredIssue: (id: number, resolution: 'retry' | 'dismiss') => Promise<void>;
  // handleAddReplyRule 打开新增关键词回复弹窗。
  handleAddReplyRule: () => void;
  // handleSaveReplyRule 保存当前关键词回复规则。
  handleSaveReplyRule: () => Promise<void>;
  // handleDeleteReply 删除指定关键词回复规则。
  handleDeleteReply: (id: string) => Promise<void>;
  // toast 保存关键词回复操作的轻提示内容。
  toast: ToastValue | null;
  // showReplyToast 展示关键词回复操作的轻提示。
  showReplyToast: (type: ToastValue['type'], text: string) => void;
  // openDefaultReplyModal 打开指定账号的默认回复弹窗。
  openDefaultReplyModal: (cookieID?: string) => Promise<void>;
  // handleSaveDefaultReply 保存当前默认回复配置。
  handleSaveDefaultReply: () => Promise<void>;
  // handleDeleteDefaultReply 删除指定账号的默认回复配置。
  handleDeleteDefaultReply: (cookieID: string) => Promise<void>;
  // handleClearDefaultReplyRecords 清空指定账号的默认回复记录。
  handleClearDefaultReplyRecords: (cookieID: string) => Promise<void>;
}

// useRuleActions 集中管理规则页三类规则的编辑、保存、删除和异常恢复动作。
export const useRuleActions = ({
  selectedAccountId,
  setSelectedAccountId,
  setActiveTab,
  items,
  deliveryTemplates = [],
  setAutomationRules,
  setCards,
  setItems,
  setLoading,
  loadAutomationRules,
  loadReferenceData,
  loadReplyRules,
  loadDefaultReplies,
  initialDeliveryTarget,
  onDeliveryTargetHandled,
}: RuleActionsOptions): RuleActionsState => {
  // showAutomationModal 表示自动化规则弹窗是否打开。
  const [showAutomationModal, setShowAutomationModal] = useState(false);
  // showReplyModal 表示关键词回复弹窗是否打开。
  const [showReplyModal, setShowReplyModal] = useState(false);
  // showDefaultModal 表示默认回复弹窗是否打开。
  const [showDefaultModal, setShowDefaultModal] = useState(false);
  // automationSubmitState 保存自动化规则提交状态。
  const [automationSubmitState, setAutomationSubmitState] = useState<RuleSubmitState>(idleRuleSubmitState);
  // replySubmitState 保存关键词回复提交状态。
  const [replySubmitState, setReplySubmitState] = useState<RuleSubmitState>(idleRuleSubmitState);
  // defaultReplySubmitState 保存默认回复提交状态。
  const [defaultReplySubmitState, setDefaultReplySubmitState] = useState<RuleSubmitState>(idleRuleSubmitState);
  // editingAutomationRule 保存当前自动化规则草稿。
  const [editingAutomationRule, setRawAutomationRule] = useState<Partial<ShippingRule> | null>(null);
  // setEditingAutomationRule 是草稿的唯一写入口，保证每个发货行都有稳定标识。
  const setEditingAutomationRule = useCallback(/* action 是新草稿或基于最新草稿的更新函数。 */ (action: SetStateAction<Partial<ShippingRule> | null>) => {
    setRawAutomationRule(/* current 是最新草稿。 */ current => withRowKeys(typeof action === 'function' ? action(current) : action));
  }, []);
  // latestRule 保存最近一次渲染的草稿，供异步回调判断发起行是否仍存在。
  const latestRule = useRef(editingAutomationRule);
  useEffect(/* 渲染后同步最新草稿。 */ () => { latestRule.current = editingAutomationRule; }, [editingAutomationRule]);
  // editingReplyRule 保存当前关键词回复草稿。
  const [editingReplyRule, setEditingReplyRule] = useState<Partial<ReplyRule> | null>(null);
  // defaultForm 保存当前默认回复草稿。
  const [defaultForm, setDefaultForm] = useState<DefaultReplyForm>({ cookie_id: '', enabled: false, reply_content: '', reply_once: false, reply_image_url: '', reply_library_image_id: 0 });
  // toast 保存关键词回复操作的轻提示内容。
  const [toast, setToast] = useState<ToastValue | null>(null);
  // toastTimer 保存轻提示自动消失的定时器句柄。
  const toastTimer = useRef<number | null>(null);

  // showReplyToast 展示关键词回复操作的轻提示并重置自动消失计时。
  const showReplyToast = useCallback(/* showToastAction 写入轻提示状态。 */ (type: ToastValue['type'], text: string) => {
    setToast({ type, text });
    if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(/* 当前回调在提示展示结束后清理状态。 */ () => {
      toastTimer.current = null;
      setToast(null);
    }, RULE_TOAST_DURATION_MS);
  }, []);

  useEffect(/* 当前副作用在动作协调器卸载时清理未触发的轻提示定时器。 */ () => /* 当前回调清理轻提示定时器。 */ () => {
    if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
  }, []);

  // skuPrefill 管理当前草稿商品的规格读取；弹窗关闭后目标为空，会取消请求并清空缓存。
  const skuPrefill = useItemSkuPrefill(showAutomationModal ? ruleItemKey(editingAutomationRule) : '', setEditingAutomationRule);
  // loadSkuSpecs 是稳定的规格读取动作。
  const loadSkuSpecs = skuPrefill.load;

  // selectedRuleItem 查找当前自动化规则草稿绑定的商品。
  const selectedRuleItem = useMemo(
    /* 当前回调计算规则草稿绑定的商品。 */ () => editingAutomationRule?.cookie_id && editingAutomationRule.item_id
      ? items.find(/* 当前回调查找匹配的商品。 */ item => item.cookie_id === editingAutomationRule.cookie_id && item.item_id === editingAutomationRule.item_id)
      : undefined,
    [editingAutomationRule?.cookie_id, editingAutomationRule?.item_id, items],
  );
  // isMultiSpecRule 表示当前商品是否需要填写规格名称和值。
  const isMultiSpecRule = parseJSONObject(editingAutomationRule?.config_json).product_match_mode === 'name'
    ? parseJSONObject(editingAutomationRule?.config_json).product_spec === 'multi'
    : boolFlag(selectedRuleItem?.is_multi_spec);
  // currentTrigger 保存当前规则草稿的触发类型。
  const currentTrigger = (editingAutomationRule?.trigger_type || 'order_paid') as AutomationTriggerType;
  // currentMeta 保存当前触发类型的页面展示元数据。
  const currentMeta = triggerMeta[currentTrigger];
  // reviewConfig 将当前评价规则配置解析为对象。
  const reviewConfig = parseJSONObject(editingAutomationRule?.config_json);
  // displayVariants 为编辑器提供至少一行规格数据。
  const displayVariants = editingAutomationRule?.variants?.length ? editingAutomationRule.variants : [{ ...emptyVariant(), row_key: BLANK_ROW_KEY }];

  // buildAutomationDraft 创建指定触发类型的默认规则草稿。
  const buildAutomationDraft = useCallback(/* buildDraftAction 创建规则默认草稿。 */ (trigger: AutomationTriggerType = 'order_paid', cookieID = selectedAccountId, itemID = ''): Partial<ShippingRule> => {
    // item 保存规则绑定的商品。
    const item = items.find(/* 当前回调查找规则绑定的商品。 */ candidate => candidate.cookie_id === cookieID && candidate.item_id === itemID);
    // itemLabel 保存规则名称使用的商品标签。
    const itemLabel = item?.item_title || itemID;
    return {
      name: defaultRuleName(trigger, itemLabel), trigger_type: trigger, cookie_id: cookieID, item_id: itemID,
      item_title: item?.item_title || '', item_keyword: itemLabel, card_group_id: 0, priority: 100, enabled: true,
      config_json: trigger === 'review_missing_timeout' ? buildReviewConfig() : '{}', actions: cardActionsForTrigger(trigger),
      variants: trigger === 'review_missing_timeout' || trigger === 'order_created' ? [] : [emptyVariant()],
    };
  }, [items, selectedAccountId]);

  // openAutomationRule 将已有规则复制为草稿并打开编辑弹窗。
  const openAutomationRule = useCallback(/* openRuleAction 打开已有规则草稿。 */ (rule: ShippingRule) => {
    // trigger 保存已有规则的触发类型。
    const trigger = (rule.trigger_type || 'order_paid') as AutomationTriggerType;
    setEditingAutomationRule({
      ...rule,
      trigger_type: trigger,
      config_json: trigger === 'review_missing_timeout' ? buildReviewConfig(rule.config_json) : (rule.config_json || '{}'),
      actions: rule.actions?.length ? rule.actions.map(/* 当前回调复制自动化动作。 */ action => ({ ...action })) : cardActionsForTrigger(trigger, rule.card_group_id),
      variants: rule.variants?.length ? rule.variants.map(/* 当前回调复制发货规格。 */ variant => ({ ...variant })) : (trigger === 'review_missing_timeout' || trigger === 'order_created' ? [] : [emptyVariant()]),
    });
    setShowAutomationModal(true);
  }, []);

  // useEffect 处理商品页跳转到规则页时的异步加载和取消。
  useEffect(/* 当前回调处理外部商品联动。 */ () => {
    if (!initialDeliveryTarget) return;
    // cancelled 标记外部跳转加载是否已经失效。
    let cancelled = false;
    // openLinkedRule 加载跳转目标对应的规则、商品和卡密数据。
    const openLinkedRule = async () => {
      setActiveTab('automation');
      setSelectedAccountId(initialDeliveryTarget.cookieId);
      setLoading(true);
      try {
        // ruleList 保存当前账号的自动化规则。
        const [ruleList, itemList, cardList] = await Promise.all([
          getShippingRules(), getItems(), getCards().catch(/* error 表示卡密参考数据加载异常。 */ error => {
            console.warn('加载卡密库存失败，不阻断打开自动化规则', error);
            return [];
          }),
        ]);
        if (cancelled) return;
        setAutomationRules(ruleList);
        setItems(itemList);
        setCards(cardList);
        // rule 保存跳转商品已有的订单支付规则。
        const rule = ruleList.find(/* 当前回调查找跳转目标规则。 */ candidate => candidate.cookie_id === initialDeliveryTarget.cookieId && candidate.item_id === initialDeliveryTarget.itemId && candidate.trigger_type === 'order_paid');
        if (rule) {
          openAutomationRule(rule);
        } else {
          // item 保存跳转商品的参考数据。
          const item = itemList.find(/* 当前回调查找跳转目标商品。 */ candidate => candidate.cookie_id === initialDeliveryTarget.cookieId && candidate.item_id === initialDeliveryTarget.itemId);
          setEditingAutomationRule({
            ...buildAutomationDraft('order_paid', initialDeliveryTarget.cookieId, initialDeliveryTarget.itemId),
            item_title: item?.item_title || '', item_keyword: item?.item_title || initialDeliveryTarget.itemId,
            name: defaultRuleName('order_paid', item?.item_title || initialDeliveryTarget.itemId),
          });
          setShowAutomationModal(true);
          if (boolFlag(item?.is_multi_spec)) loadSkuSpecs(initialDeliveryTarget.cookieId, initialDeliveryTarget.itemId);
        }
      } catch (/* error 表示外部联动加载异常。 */ error) {
        console.error('打开商品自动化规则失败', error);
        alert('无法加载该商品的自动化规则');
      } finally {
        if (!cancelled) {
          setLoading(false);
          onDeliveryTargetHandled?.();
        }
      }
    };
    void openLinkedRule();
    return /* 当前回调取消外部联动请求。 */ () => { cancelled = true; };
  }, [buildAutomationDraft, initialDeliveryTarget, loadSkuSpecs, onDeliveryTargetHandled, openAutomationRule, setActiveTab, setAutomationRules, setCards, setItems, setLoading, setSelectedAccountId]);

  // openNewAutomationRule 创建指定类型的规则草稿并打开弹窗。
  const openNewAutomationRule = useCallback(/* openNewAction 创建新规则草稿。 */ (trigger: AutomationTriggerType = 'order_paid') => {
    setEditingAutomationRule(buildAutomationDraft(trigger));
    setShowAutomationModal(true);
  }, [buildAutomationDraft]);

  // handleTriggerChange 切换规则触发类型并保留当前卡密组。
  const handleTriggerChange = useCallback(/* triggerAction 切换规则触发类型。 */ (trigger: AutomationTriggerType) => {
    if (!editingAutomationRule) return;
    // currentCardID 保存当前规则选中的卡密组。
    const currentCardID = editingAutomationRule.variants?.find(/* 当前回调查找当前卡密组。 */ variant => variant.card_id)?.card_id || editingAutomationRule.actions?.find(/* 当前回调查找发卡动作。 */ action => action.action_type === 'send_card')?.card_id || editingAutomationRule.card_group_id || 0;
    // itemLabel 保存当前规则商品名称。
    const itemLabel = selectedRuleItem?.item_title || editingAutomationRule.item_title || editingAutomationRule.item_id || '';
    // entersDelivery 表示从不使用规格行的触发类型切换到发货类触发类型，规格行需要重新补齐。
    const entersDelivery = !isDeliveryTrigger(currentTrigger) && isDeliveryTrigger(trigger);
    // refillsSpecs 表示由已读取、读取中或即将读取的规格补齐；已保存的规则未点过按钮时不自动读取，失败后也不自动重试。
    const refillsSpecs = entersDelivery && boolFlag(selectedRuleItem?.is_multi_spec) && (skuPrefill.status === 'ready' || skuPrefill.status === 'loading' || (skuPrefill.status === 'idle' && !editingAutomationRule.id));
    setEditingAutomationRule({
      ...editingAutomationRule, trigger_type: trigger,
      name: shouldReplaceGeneratedName(editingAutomationRule.name) ? defaultRuleName(trigger, itemLabel) : editingAutomationRule.name,
      card_group_id: currentCardID, config_json: trigger === 'review_missing_timeout' ? buildReviewConfig(editingAutomationRule.config_json) : productMatchConfig(editingAutomationRule.config_json),
      actions: cardActionsForTrigger(trigger, currentCardID),
      variants: !isDeliveryTrigger(trigger) ? [] : refillsSpecs ? [emptyVariant()] : (editingAutomationRule.variants?.length ? editingAutomationRule.variants : [{ ...emptyVariant(), card_id: currentCardID }]),
    });
    if (refillsSpecs && selectedRuleItem && skuPrefill.status !== 'loading') loadSkuSpecs(selectedRuleItem.cookie_id, selectedRuleItem.item_id);
  }, [currentTrigger, editingAutomationRule, loadSkuSpecs, selectedRuleItem, skuPrefill.status]);

  // dropPrefilledVariants 清理当前商品预制但未配置的规格行，避免旧规格带入新范围。
  const dropPrefilledVariants = useCallback(/* dropAction 只计算新列表，不写入草稿。 */ () => withoutPrefilledVariants(editingAutomationRule?.variants || [], skuPrefill.skus), [editingAutomationRule?.variants, skuPrefill.skus]);

  // handleAutomationItemChange 切换规则商品并同步商品标题和默认名称。
  const handleAutomationItemChange = useCallback(/* itemAction 切换规则绑定商品。 */ (itemID: string) => {
    if (!editingAutomationRule) return;
    // item 保存当前账号下选择的商品。
    const item = items.find(/* 当前回调以双键定位选择项；旧内部调用仅在草稿明确账号时接受裸商品 ID。 */ candidate => JSON.stringify([candidate.cookie_id, candidate.item_id]) === itemID || (!!editingAutomationRule.cookie_id && candidate.cookie_id === editingAutomationRule.cookie_id && candidate.item_id === itemID));
    // itemLabel 保存商品名称或商品 ID。
    const itemLabel = item?.item_title || item?.item_id || '';
    setEditingAutomationRule({
      ...editingAutomationRule, cookie_id: item?.cookie_id || editingAutomationRule.cookie_id || '', item_id: item?.item_id || '', item_title: item?.item_title || '', item_keyword: itemLabel,
      config_json: withAllItemsConfirmation(editingAutomationRule.config_json, false),
      name: shouldReplaceGeneratedName(editingAutomationRule.name) ? defaultRuleName(currentTrigger, itemLabel) : editingAutomationRule.name,
      variants: dropPrefilledVariants(),
    });
    if (item && boolFlag(item.is_multi_spec) && isDeliveryTrigger(currentTrigger)) loadSkuSpecs(item.cookie_id, item.item_id);
  }, [currentTrigger, dropPrefilledVariants, editingAutomationRule, items, loadSkuSpecs, selectedAccountId]);

  // reloadSkuSpecs 跳过缓存重新读取当前商品规格。
  const reloadSkuSpecs = useCallback(/* reloadAction 每次点击最多一次平台请求。 */ () => {
    if (selectedRuleItem) loadSkuSpecs(selectedRuleItem.cookie_id, selectedRuleItem.item_id, true);
  }, [loadSkuSpecs, selectedRuleItem]);

  // updateVariant 更新规则中的一行发货规格。
  const updateVariant = useCallback(/* variantAction 更新规则规格。 */ (index: number, patch: Partial<ShippingVariant>) => {
    if (!editingAutomationRule) return;
    // next 保存合并后的规格列表。
    const next = displayVariants.map(/* 当前回调合并指定规格字段。 */ (variant, variantIndex) => variantIndex === index ? { ...variant, ...patch } : variant);
    setEditingAutomationRule({ ...editingAutomationRule, variants: next, card_group_id: next[0]?.card_id || 0 });
  }, [displayVariants, editingAutomationRule]);

  // fillCreatedCard 在异步创建完成后按行标识写入最新草稿，不受期间规格读取改变行数和顺序的影响。
  const fillCreatedCard = useCallback(/* fillAction 回填新建卡密。 */ (rowKey: string, cardId: number, variableKey?: string): boolean => {
    // accepts 判断行是否就是发起行，且仍能接收该卡密。
    const accepts = (variant: ShippingVariant): boolean => variant.row_key === rowKey && (variableKey === undefined
      ? variant.delivery_mode !== 'template'
      : variant.delivery_mode === 'template' && !!variant.template_bindings?.some(/* binding 查找目标变量。 */ binding => binding.variable_key === variableKey));
    // rowsOf 返回草稿的发货行；没有任何行时使用界面显示的占位空白行。
    const rowsOf = (rule: Partial<ShippingRule>): ShippingVariant[] => rule.variants?.length ? rule.variants : [{ ...emptyVariant(), row_key: BLANK_ROW_KEY }];
    if (!latestRule.current || !rowsOf(latestRule.current).some(accepts)) return false;
    setEditingAutomationRule(/* current 是最新草稿。 */ current => {
      if (!current) return current;
      // variants 是回填后的发货行。
      const variants = rowsOf(current).map(/* variant 只更新发起行。 */ variant => accepts(variant) ? { ...variant, ...variantPatchForCreatedCard(variant, cardId, variableKey) } : variant);
      return { ...current, variants, card_group_id: variants[0]?.card_id || 0 };
    });
    return true;
  }, [setEditingAutomationRule]);

  // updateAdjustPriceTarget 更新拍下改价草稿中的目标价格。
  const updateAdjustPriceTarget = useCallback(/* adjustPriceAction 更新改价目标价格。 */ (targetPrice: string) => {
    if (!editingAutomationRule) return;
    // baseActions 保存至少包含改价动作的当前动作列表。
    const baseActions = editingAutomationRule.actions?.some(/* 当前回调查找改价动作。 */ action => action.action_type === 'adjust_price')
      ? editingAutomationRule.actions
      : cardActionsForTrigger('order_created');
    setEditingAutomationRule({
      ...editingAutomationRule,
      actions: baseActions.map(/* 当前回调把新目标价格写入改价动作配置。 */ action =>
        action.action_type === 'adjust_price' ? { ...action, config_json: buildAdjustPriceConfig(targetPrice) } : action),
    });
  }, [editingAutomationRule]);

  // updateAdjustPriceNotifyText 更新拍下改价草稿中的可选买家提醒文案。
  const updateAdjustPriceNotifyText = useCallback(/* adjustNotifyAction 更新改价提醒文案。 */ (text: string) => {
    if (!editingAutomationRule) return;
    // actions 保存当前动作列表副本。
    const actions = (editingAutomationRule.actions || []).slice();
    // textIndex 是可选提醒动作在列表中的位置。
    const textIndex = actions.findIndex(/* 当前回调查找提醒文案动作。 */ action => action.action_type === 'send_text');
    if (textIndex >= 0) {
      actions[textIndex] = { ...actions[textIndex], message_template: text };
    } else {
      actions.push({ action_type: 'send_text', message_template: text, enabled: true, sort_order: actions.length + 1 });
    }
    setEditingAutomationRule({ ...editingAutomationRule, actions });
  }, [editingAutomationRule]);

  // appendDeliveryContent 在规格编辑器末尾追加一行。
  const appendDeliveryContent = useCallback(/* appendVariantAction 追加规则规格。 */ () => {
    if (!editingAutomationRule) return;
    // previous 保存上一行规格，用于多规格商品复制规格名称和值。
    const previous = displayVariants[displayVariants.length - 1];
    setEditingAutomationRule({
      ...editingAutomationRule,
      variants: [...displayVariants, { ...emptyVariant(), spec_name: isMultiSpecRule ? previous?.spec_name || '' : '', spec_value: isMultiSpecRule ? previous?.spec_value || '' : '' }],
    });
  }, [displayVariants, editingAutomationRule, isMultiSpecRule]);

  // handleSaveAutomationRule 校验并保存当前自动化规则。
  const handleSaveAutomationRule = useCallback(/* saveRuleAction 保存自动化规则。 */ async () => {
    if (!editingAutomationRule || automationSubmitState.submitting) return;
    // trigger 保存当前规则触发类型。
    const trigger = (editingAutomationRule.trigger_type || 'order_paid') as AutomationTriggerType;
    if (parseJSONObject(editingAutomationRule.config_json).product_match_mode === 'name' && !String(parseJSONObject(editingAutomationRule.config_json).product_name || '').trim()) return alert('请填写商品名称');
    // allVariants 保存草稿中的全部规格行。
    const allVariants = editingAutomationRule.variants?.length ? editingAutomationRule.variants : [];
    // configured 保存已选择发货内容的规格行。
    const configured = allVariants.filter(isVariantConfigured);
    // variants 是实际校验和保存的规格行：多规格规则跳过未配置的行，全部未配置时保留原列表以触发校验提示。
    const variants = isMultiSpecRule && configured.length > 0 ? configured : allVariants;
    if (trigger !== 'review_missing_timeout' && trigger !== 'order_created') {
      if (!variants.length || variants.some(/* 当前回调校验卡密组或模板是否已选择。 */ variant => variant.delivery_mode === 'template' ? !variant.delivery_template_id : !variant.card_id)) return alert('请选择发货卡密库存或发货模板');
      if (variants.some(/* 当前回调校验模板变量是否绑定完整。 */ variant => {
        if (variant.delivery_mode !== 'template') return false;
        // template 保存当前变体选择的模板摘要。
        const template = deliveryTemplates.find(/* 模板候选项查找器定位当前变体模板。 */ candidate => candidate.id === variant.delivery_template_id);
        return !template || !hasCompleteTemplateBindings(template.keys, variant.template_bindings);
      })) return alert('请为发货模板的每个变量绑定卡密库存');
      if (variants.some(/* 当前回调校验模板自定义变量键值是否完整。 */ variant => {
        // template 保存当前变体选择的发货模板摘要。
        const template = deliveryTemplates.find(/* templateCandidate 定位当前模板。 */ templateCandidate => templateCandidate.id === variant.delivery_template_id);
        // customKeys 保存模板引用的自定义变量键。
        const customKeys = template?.custom_keys || [];
        return variant.delivery_mode === 'template' && customKeys.some(/* key 检查规则是否填写了对应的自定义字符串。 */ key => !variant.custom_variables?.[key]?.trim());
      })) return alert('请填写发货模板要求的全部自定义变量');
      if (isMultiSpecRule && variants.some(/* 当前回调校验多规格字段。 */ variant => !variant.spec_name.trim() || !variant.spec_value.trim())) return alert('多规格商品必须填写每一行的规格名称和规格值');
      // skippedPrompt 是跳过未配置行的确认文案；没有跳过任何行时为空。
      const skippedPrompt = variants.length < allVariants.length ? skippedVariantsPrompt(allVariants) : '';
      if (skippedPrompt && !confirm(skippedPrompt)) return;
    }
    if (trigger === 'review_missing_timeout') {
      // reviewError 保存三段消息的校验错误，空串表示通过。
      const reviewError = validateReviewPlan(parseReviewPlan(editingAutomationRule.actions?.length ? editingAutomationRule.actions : cardActionsForTrigger(trigger)));
      if (reviewError) return alert(reviewError);
    }
    // saveActions 保存实际提交的动作列表；拍下改价规则会剔除未填写文案的可选提醒动作。
    let saveActions = editingAutomationRule.actions?.length ? editingAutomationRule.actions : cardActionsForTrigger(trigger, editingAutomationRule.card_group_id || 0);
    if (trigger === 'order_created') {
      if (!isValidAdjustPrice(adjustPriceTarget(saveActions))) return alert('请填写 0.01 到 1000000 元、最多两位小数的目标价格');
      saveActions = saveActions.filter(/* 当前回调剔除空文案的可选提醒动作。 */ action => action.action_type !== 'send_text' || Boolean(action.message_template?.trim()));
    }
    // saveVariants 保存归一化后的发货规格。
    const saveVariants = trigger === 'review_missing_timeout' || trigger === 'order_created' ? [] : variants.map(/* 当前回调归一化发货规格字段。 */ variant => ({ ...variant, spec_name: isMultiSpecRule ? variant.spec_name.trim() : '', spec_value: isMultiSpecRule ? variant.spec_value.trim() : '', delivery_count: Math.max(1, Number(variant.delivery_count) || 1), enabled: variant.enabled !== false }));
    setAutomationSubmitState(startRuleSubmission(automationSubmitState));
    // succeeded 记录保存是否成功。
    let succeeded = false;
    try {
      await updateShippingRule({ ...editingAutomationRule, trigger_type: trigger, name: (editingAutomationRule.name || '').trim() || defaultRuleName(trigger, selectedRuleItem?.item_title || editingAutomationRule.item_id || ''), config_json: trigger === 'review_missing_timeout' ? buildReviewConfig(editingAutomationRule.config_json) : (editingAutomationRule.config_json || '{}'), actions: trigger === 'review_missing_timeout' ? buildReviewActions(parseReviewPlan(editingAutomationRule.actions?.length ? editingAutomationRule.actions : cardActionsForTrigger(trigger)), editingAutomationRule.actions, true) : trigger === 'order_created' ? saveActions : (editingAutomationRule.actions?.length ? editingAutomationRule.actions : cardActionsForTrigger(trigger, saveVariants[0]?.card_id || editingAutomationRule.card_group_id || 0)), variants: saveVariants });
      setShowAutomationModal(false);
      succeeded = true;
      // refreshed 表示保存后的列表刷新是否成功；规则已写入，刷新失败不能提示成保存失败，否则用户会重复创建。
      const refreshed = await Promise.all([loadAutomationRules(), loadReferenceData()]).then(/* 刷新完成。 */ () => true, /* refreshError 是刷新失败原因。 */ refreshError => { console.error('刷新自动化规则失败:', refreshError); return false; });
      alert(refreshed ? '保存成功' : '保存成功，但列表刷新失败，请手动刷新页面');
    } catch (/* error 表示自动化规则保存异常。 */ error) {
      console.error('保存自动化规则失败:', error);
      alert('保存失败：' + (error as Error).message);
    } finally {
      setAutomationSubmitState(/* current 保存自动化提交状态。 */ current => finishRuleSubmission(current, succeeded));
    }
  }, [automationSubmitState, deliveryTemplates, editingAutomationRule, isMultiSpecRule, loadAutomationRules, loadReferenceData, selectedRuleItem]);

  // handleDeleteAutomation 删除自动化规则并刷新列表。
  const handleDeleteAutomation = useCallback(/* deleteRuleAction 删除自动化规则。 */ async (id: string) => {
    if (!confirm('确定删除该自动化规则吗？')) return;
    try { await deleteShippingRule(id); await loadAutomationRules(); alert('删除成功'); } catch (/* error 表示自动化规则删除异常。 */ error) { alert('删除失败：' + (error as Error).message); }
  }, [loadAutomationRules]);

  // handleToggleAutomation 切换规则启用状态并刷新列表。
  const handleToggleAutomation = useCallback(/* toggleRuleAction 切换自动化规则状态。 */ async (rule: ShippingRule) => {
    try { await updateShippingRule({ ...rule, enabled: !rule.enabled }); await loadAutomationRules(); } catch (/* error 表示自动化规则状态更新异常。 */ error) { alert('操作失败：' + (error as Error).message); }
  }, [loadAutomationRules]);

  // handleResolveRunIssue 处理自动化运行的人工恢复决策。
  const handleResolveRunIssue = useCallback(/* resolveRunAction 处理自动化运行异常。 */ async (id: number, resolution: 'continue' | 'retry' | 'cancel') => {
    // prompt 保存当前恢复操作的确认文案。
    const prompt = resolution === 'continue' ? '确认外部动作已经执行成功，并跳到下一步吗？' : resolution === 'retry' ? '确认外部动作没有执行，可以安全重试吗？错误判断可能造成重复发送。' : '确认终止该自动化运行吗？';
    if (!confirm(prompt)) return;
    try { await resolveAutomationRun(id, resolution); await loadAutomationRules(); } catch (/* error 表示自动化运行恢复异常。 */ error) { alert('处理失败：' + (error as Error).message); }
  }, [loadAutomationRules]);

  // handleResolveDeferredIssue 处理延迟自动化任务的重试或忽略。
  const handleResolveDeferredIssue = useCallback(/* resolveDeferredAction 处理延迟任务异常。 */ async (id: number, resolution: 'retry' | 'dismiss') => {
    if (!confirm(resolution === 'retry' ? '确认重新执行该任务吗？' : '确认忽略并删除该异常任务吗？')) return;
    try { await resolveDeferredAutomationTask(id, resolution); await loadAutomationRules(); } catch (/* error 表示延迟任务恢复异常。 */ error) { alert('处理失败：' + (error as Error).message); }
  }, [loadAutomationRules]);

  // handleAddReplyRule 打开一个默认使用包含匹配的关键词回复草稿。
  const handleAddReplyRule = useCallback(/* addReplyAction 创建关键词回复草稿。 */ () => {
    if (!selectedAccountId) return showReplyToast('error', '请先选择账号');
    // expressions 保存至少一行可编辑表达式，避免新建表单丢失 OR 语义入口。
    const expressions = [''];
    setEditingReplyRule({ keyword: '', expressions, reply_content: '', image_url: '', library_image_id: 0, item_id: '', item_ids: [], type: 'text', match_type: 'contains', enabled: true, notify_manual: false });
    setShowReplyModal(true);
  }, [selectedAccountId, showReplyToast]);

  // handleSaveReplyRule 清理表达式、校验回复内容和客户端正则语法后保存规则。
  const handleSaveReplyRule = useCallback(/* saveReplyAction 保存关键词回复。 */ async () => {
    if (!editingReplyRule || !selectedAccountId || replySubmitState.submitting) return;
    // rawExpressions 保存新多表达式字段或旧 keyword 字段提供的输入。
    const rawExpressions = Array.isArray(editingReplyRule.expressions) ? editingReplyRule.expressions : [editingReplyRule.keyword || ''];
    // cleanedExpressions 保存去除首尾空白、空值和重复项后的表达式。
    const cleanedExpressions = rawExpressions
      .map(/* expression 是当前待清理的关键词或正则表达式。 */ expression => typeof expression === 'string' ? expression.trim() : '')
      .filter(/* expression 是清理后仍可提交的表达式。 */ expression => Boolean(expression));
    // legacyKeyword 保存旧草稿在默认空行场景下仍可提交的单关键词。
    const legacyKeyword = typeof editingReplyRule.keyword === 'string' ? editingReplyRule.keyword.trim() : '';
    // expressions 保存按输入顺序去重后的最终表达式集合。
    const expressions = Array.from(new Set(cleanedExpressions.length ? cleanedExpressions : (legacyKeyword ? [legacyKeyword] : [])));
    // matchType 将历史 fuzzy/exact/空值归一为当前 UI 支持的模式。
    const matchType = editingReplyRule.match_type === 'regexp' ? 'regexp' : 'contains';
    // hasReplyContent 表示当前回复是否填写了文字或图片。
    const hasReplyContent = editingReplyRule.type === 'image' ? Boolean(editingReplyRule.image_url?.trim()) || Boolean(editingReplyRule.library_image_id) : Boolean(editingReplyRule.reply_content?.trim());
    if (!expressions.length || !hasReplyContent) return showReplyToast('error', '请填写关键词和回复内容');
    // 正则模式先做尽力而为的语法预检；预检已兼容 Go/RE2 的内联标志和命名组，后端仍是最终权威。
    if (matchType === 'regexp' && !expressions.every(/* expression 是当前待预检的正则表达式。 */ expression => precheckRegexpExpression(expression))) {
      return showReplyToast('error', '正则表达式格式错误，请检查关键词');
    }
    setReplySubmitState(startRuleSubmission(replySubmitState));
    // succeeded 记录保存是否成功。
    let succeeded = false;
    try {
      await updateReplyRule({ ...editingReplyRule, keyword: expressions[0], expressions, match_type: matchType, enabled: true }, selectedAccountId);
      setShowReplyModal(false);
      await loadReplyRules();
      showReplyToast('success', '保存成功');
      succeeded = true;
    } catch (/* error 表示关键词回复保存异常。 */ error) {
      showReplyToast('error', '保存失败：' + (error as Error).message);
    } finally {
      setReplySubmitState(/* current 保存关键词提交状态。 */ current => finishRuleSubmission(current, succeeded));
    }
  }, [editingReplyRule, loadReplyRules, replySubmitState, selectedAccountId, showReplyToast]);

  // handleDeleteReply 删除指定关键词回复并刷新列表。
  const handleDeleteReply = useCallback(/* deleteReplyAction 删除关键词回复。 */ async (id: string) => {
    if (!selectedAccountId || !confirm('确定删除该回复规则吗？')) return;
    try { await deleteReplyRule(id, selectedAccountId); await loadReplyRules(); showReplyToast('success', '删除成功'); } catch (/* error 表示关键词回复删除异常。 */ error) { showReplyToast('error', '删除失败：' + (error as Error).message); }
  }, [loadReplyRules, selectedAccountId, showReplyToast]);

  // defaultReplyRequest 是默认回复读取代次，只有最近一次选择的账号可以写入表单。
  const defaultReplyRequest = useRef(0);
  // openDefaultReplyModal 加载指定账号的默认回复配置并打开弹窗。
  const openDefaultReplyModal = useCallback(/* openDefaultAction 加载默认回复草稿。 */ async (cookieID = selectedAccountId) => {
    if (!cookieID) return alert('请先选择账号');
    // request 是本次读取的代次；读取期间改选其他账号后，旧结果不得写入新账号的表单。
    const request = ++defaultReplyRequest.current;
    try {
      // data 保存服务端返回的默认回复配置。
      const data = await getDefaultReply(cookieID);
      if (request !== defaultReplyRequest.current) return;
      setDefaultForm({ cookie_id: cookieID, enabled: data.enabled, reply_content: data.reply_content, reply_once: data.reply_once, reply_image_url: data.reply_image_url || '', reply_library_image_id: data.reply_library_image_id || 0 });
    } catch (/* error 是默认回复读取失败原因。 */ error) {
      // 读取失败时不打开空表单：保存它会清空该账号已有的默认回复。
      if (request === defaultReplyRequest.current) alert('读取默认回复失败：' + (error as Error).message);
      return;
    }
    setShowDefaultModal(true);
  }, [selectedAccountId]);

  // handleSaveDefaultReply 校验并保存账号默认回复。
  const handleSaveDefaultReply = useCallback(/* saveDefaultAction 保存默认回复。 */ async () => {
    if (defaultReplySubmitState.submitting) return;
    if (!defaultForm.cookie_id) return alert('请先选择账号');
    if (defaultForm.enabled && !defaultForm.reply_content.trim() && !defaultForm.reply_image_url.trim() && !defaultForm.reply_library_image_id) return alert('启用默认回复时，请填写回复内容或选择/填写图片');
    setDefaultReplySubmitState(startRuleSubmission(defaultReplySubmitState));
    // succeeded 记录保存是否成功。
    let succeeded = false;
    try { await updateDefaultReply(defaultForm.cookie_id, { enabled: defaultForm.enabled, reply_content: defaultForm.reply_content, reply_once: defaultForm.reply_once, reply_image_url: defaultForm.reply_image_url, reply_library_image_id: defaultForm.reply_library_image_id }); setShowDefaultModal(false); await loadDefaultReplies(); alert('保存成功'); succeeded = true; } catch (/* error 表示默认回复保存异常。 */ error) { alert('保存失败：' + (error as Error).message); } finally { setDefaultReplySubmitState(/* current 保存默认回复提交状态。 */ current => finishRuleSubmission(current, succeeded)); }
  }, [defaultForm, defaultReplySubmitState, loadDefaultReplies]);

  // handleDeleteDefaultReply 删除账号默认回复配置。
  const handleDeleteDefaultReply = useCallback(/* deleteDefaultAction 删除默认回复。 */ async (cookieID: string) => {
    if (!confirm('确定删除该账号默认回复吗？')) return;
    try { await deleteDefaultReply(cookieID); await loadDefaultReplies(); alert('删除成功'); } catch (/* error 表示默认回复删除异常。 */ error) { alert('删除失败：' + (error as Error).message); }
  }, [loadDefaultReplies]);

  // handleClearDefaultReplyRecords 清空账号默认回复的会话记录。
  const handleClearDefaultReplyRecords = useCallback(/* clearDefaultRecordsAction 清空默认回复记录。 */ async (cookieID: string) => {
    if (!confirm('确定清空该账号的默认回复记录吗？清空后可重新对所有会话使用“只回复一次”。')) return;
    try { await clearDefaultReplyRecords(cookieID); alert('清空成功'); } catch (/* error 表示默认回复记录清理异常。 */ error) { alert('清空失败：' + (error as Error).message); }
  }, []);

  return {
    showAutomationModal, setShowAutomationModal, showReplyModal, setShowReplyModal, showDefaultModal, setShowDefaultModal,
    automationSubmitState, replySubmitState, defaultReplySubmitState, editingAutomationRule, setEditingAutomationRule,
    editingReplyRule, setEditingReplyRule, defaultForm, setDefaultForm, selectedRuleItem, isMultiSpecRule, currentTrigger,
    currentMeta, reviewConfig, displayVariants, buildAutomationDraft, openAutomationRule, openNewAutomationRule,
    handleTriggerChange, handleAutomationItemChange, skuPrefill, reloadSkuSpecs, dropPrefilledVariants, updateVariant, fillCreatedCard, updateAdjustPriceTarget, updateAdjustPriceNotifyText, appendDeliveryContent, handleSaveAutomationRule,
    handleDeleteAutomation, handleToggleAutomation, handleResolveRunIssue, handleResolveDeferredIssue, handleAddReplyRule,
    handleSaveReplyRule, handleDeleteReply, toast, showReplyToast,
    openDefaultReplyModal, handleSaveDefaultReply, handleDeleteDefaultReply,
    handleClearDefaultReplyRecords,
  };
};

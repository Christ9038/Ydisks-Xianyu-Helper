import { CircleDollarSign,Clock3,Gift,PackageCheck } from 'lucide-react';
import type {
AccountDetail,
AutomationAction,
AutomationTriggerType,
Card,
ShippingRule,
ShippingVariant,
} from './api';
import { summarizeReviewPlan } from './reviewPlan';
import type { TriggerMeta } from './types';

// triggerMeta 是自动化触发类型的统一展示元数据，供列表和编辑器复用。
export const triggerMeta: Record<AutomationTriggerType, TriggerMeta> = {
  order_created: {
    label: '拍下未付款自动改价',
    shortLabel: '拍下改价',
    description: '买家拍下商品未付款时，把该笔待付款订单的价格自动修改为目标价格。',
    flow: ['拍下待付款卡片', '匹配商品规则', '修改订单价格', '可选提醒买家'],
    accent: 'violet',
    icon: CircleDollarSign,
  },
  order_paid: {
    label: '付款后自动发货',
    shortLabel: '自动发货',
    description: '闲鱼付款系统卡片进入自动化中心后，先发送卡密；发送成功后，按账号“自动确认发货”开关决定是否确认发货。',
    flow: ['付款系统卡片', '匹配商品/规格', '发送卡密', '确认发货'],
    accent: 'blue',
    icon: PackageCheck,
  },
  buyer_reviewed: {
    label: '评价后发送赠品',
    shortLabel: '评价赠品',
    description: '闲鱼评价系统卡片进入自动化中心后，给买家发送赠品卡密。',
    flow: ['评价系统卡片', '匹配商品/规格', '发送赠品'],
    accent: 'emerald',
    icon: Gift,
  },
  review_missing_timeout: {
    label: '超时未评价求评价',
    shortLabel: '求评价',
    description: '计划任务扫描未评价订单（可按发货或确认收货计时），到期后依次发送引导语、好评文案和复制提示。',
    flow: ['计划任务扫描', '已发货未评价', '达到等待时间', '发送提醒'],
    accent: 'amber',
    icon: Clock3,
  },
};

// triggerOrder 固定自动化类型在创建面板和筛选器中的排序。
export const triggerOrder: AutomationTriggerType[] = ['order_paid', 'order_created', 'buyer_reviewed', 'review_missing_timeout'];

// reviewRequestText 是超时未评价规则的默认提醒文案。
export const reviewRequestText = '亲，商品使用满意的话，麻烦给个评价，谢谢～';

// emptyVariant 创建一个未选择卡密库存的发货规格草稿。
export const emptyVariant = (): ShippingVariant => ({
  spec_name: '',
  spec_value: '',
  card_id: 0,
  delivery_count: 1,
  enabled: true,
  delay_override: false,
  delay_seconds: 0,
  delivery_mode: 'card',
  delivery_template_id: 0,
  template_bindings: [],
  custom_variables: {},
});

// isDeliveryCardReady 判断卡密是否启用，并确保 API 卡密配置已达到自动化发货要求。
export const isDeliveryCardReady = (card: Card): boolean => card.enabled && (card.type !== 'api' || card.api_config?.ready === true);

// hasCompleteTemplateBindings 判断模板声明的卡密变量与当前绑定是否一一对应。
export const hasCompleteTemplateBindings = (templateKeys: string[], bindings?: ShippingVariant['template_bindings']): boolean => {
  if (templateKeys.length !== (bindings || []).length) return false;
  // expected 保存模板声明的变量键集合。
  const expected = new Set(templateKeys);
  // seen 保存已处理的绑定键，避免重复绑定通过校验。
  const seen = new Set<string>();
  for (const /* binding 表示当前模板变量到库存的绑定。 */ binding of bindings || []) {
    if (!expected.has(binding.variable_key) || seen.has(binding.variable_key) || binding.card_id <= 0) return false;
    seen.add(binding.variable_key);
  }
  return seen.size === expected.size;
};

// parseJSONObject 安全解析规则配置 JSON，异常或非对象值统一返回空对象。
export const parseJSONObject = (raw?: string): Record<string, any> => {
  if (!raw) return {};
  try {
    // value 是解析后的 JSON 值，后续会校验其对象形态。
    const value = JSON.parse(raw);
    return value && typeof value === 'object' && !Array.isArray(value) ? value : {};
  } catch {
    return {};
  }
};

// reviewWaitHours 返回求评价首次等待小时数，口径与后端 parseReviewRuleConfig 一致：显式的非负整数（含 0，表示计时起点后立即发送，
// 可用作发货后提醒收货）原样采用；缺失、空串、负数、小数或非数字回退默认 72 小时（小数不截断，避免 0.5 变成立即发送）。raw 是配置中的原始字段值。
export const reviewWaitHours = (raw: unknown) => {
  if (raw === undefined || raw === null || (typeof raw === 'string' && raw.trim() === '')) return 72;
  // value 是原始字段转换后的数字小时数。
  const value = Number(raw);
  return Number.isInteger(value) && value >= 0 ? value : 72;
};

// reviewLookbackHours 返回求评价规则实际生效的回溯窗口小时数，口径与后端 effectiveLookbackHours 一致：
// 未显式配置时为「走完全部求评流程所需时长 + 24 小时」，显式值不大于首次等待时长时按首次等待时长加 24 小时计算。
export const reviewLookbackHours = (raw?: string) => {
  // current 是求评价配置的已有字段。
  const current = parseJSONObject(raw);
  // afterShipped 是发货后首次求评的等待小时数。
  const afterShipped = reviewWaitHours(current.after_shipped_hours);
  // repeat 是再次求评的间隔小时数。
  const repeat = Number(current.repeat_interval_hours) > 0 ? Number(current.repeat_interval_hours) : 24;
  // attempts 是最多求评次数。
  const attempts = Number(current.max_attempts) > 0 ? Number(current.max_attempts) : 1;
  // explicit 是用户显式配置的回溯窗口小时数，非正值视为未配置。
  const explicit = Number(current.max_lookback_hours);
  if (!(explicit > 0)) return afterShipped + (attempts - 1) * repeat + 24;
  return explicit > afterShipped ? explicit : afterShipped + 24;
};

// buildReviewConfig 规范化求评价规则的时间参数，并应用编辑器的局部修改。
export const buildReviewConfig = (raw?: string, patch: Record<string, number | string> = {}) => {
  // current 是求评价配置的已有字段。
  const current = parseJSONObject(raw);
  // lookback 仅在用户显式配置过时写回，未配置时保持后端按其他字段推导的默认窗口。
  const lookback = Number(current.max_lookback_hours) > 0 ? { max_lookback_hours: Number(current.max_lookback_hours) } : {};
  // basis 是首次等待的计时起点：completed 为买家确认收货，其余按发货计时（缺省，兼容历史规则）。
  const basis = current.basis === 'completed' ? { basis: 'completed' } : {};
  // dailyOnce 保留“同一买家每天只发一次”开关，未开启时不写入。
  const dailyOnce = current.buyer_daily_once === true ? { buyer_daily_once: true } : {};
  return JSON.stringify({
    after_shipped_hours: reviewWaitHours(current.after_shipped_hours),
    repeat_interval_hours: Number(current.repeat_interval_hours || 24),
    max_attempts: Number(current.max_attempts || 1),
    ...lookback,
    ...basis,
    ...dailyOnce,
    ...(current.product_match_mode === 'name' ? { product_match_mode: 'name', product_name: current.product_name, product_spec: current.product_spec } : {}),
    ...patch,
  });
};

// defaultRuleName 根据触发类型和商品标签生成规则默认名称。
export const defaultRuleName = (trigger: AutomationTriggerType, itemLabel?: string) => {
  // base 是触发类型对应的默认名称。
  const base = triggerMeta[trigger]?.label || '自动化规则';
  return itemLabel ? `${base} - ${itemLabel}` : base;
};

// shouldReplaceGeneratedName 判断当前名称是否仍是系统生成的默认名称。
export const shouldReplaceGeneratedName = (name?: string) => {
  // trimmed 是去掉首尾空白后的规则名称。
  const trimmed = (name || '').trim();
  if (!trimmed) return true;
  return Object.values(triggerMeta).some(
    // 元数据匹配器判断名称是否仍由系统自动生成。
    meta => trimmed === meta.label || trimmed.startsWith(`${meta.label} -`),
  );
};

// buildAdjustPriceConfig 把目标价格文本序列化为改价动作配置 JSON。
export const buildAdjustPriceConfig = (targetPrice: string) => JSON.stringify({ target_price: targetPrice.trim() });

// adjustPriceTarget 从动作列表读取改价动作的目标价格文本。
export const adjustPriceTarget = (actions?: AutomationAction[]): string => {
  // action 是动作列表中的改价动作。
  const action = (actions || []).find(
    // 改价动作匹配器只查找订单改价类型。
    candidate => candidate.action_type === 'adjust_price',
  );
  return String(parseJSONObject(action?.config_json).target_price ?? '');
};

// isValidAdjustPrice 校验目标价格是否为 0.01 到 1000000 元、最多两位小数的金额。
export const isValidAdjustPrice = (raw: string): boolean => {
  // trimmed 是去掉首尾空白后的金额文本。
  const trimmed = raw.trim();
  if (!/^\d+(\.\d{1,2})?$/.test(trimmed)) return false;
  // cents 是金额折算出的整数分。
  const cents = Math.round(Number(trimmed) * 100);
  return cents >= 1 && cents <= 100000000;
};

// cardActionsForTrigger 根据触发类型创建默认动作链。
export const cardActionsForTrigger = (trigger: AutomationTriggerType, cardID = 0): AutomationAction[] => {
  if (trigger === 'order_created') {
    return [{
      action_type: 'adjust_price',
      config_json: buildAdjustPriceConfig(''),
      enabled: true,
      sort_order: 1,
    }];
  }
  if (trigger === 'review_missing_timeout') {
    return [{
      action_type: 'send_text',
      message_template: reviewRequestText,
      enabled: true,
      sort_order: 1,
    }];
  }

  // sendCard 是卡密发送动作的默认配置。
  const sendCard: AutomationAction = {
    action_type: 'send_card',
    card_id: cardID,
    delivery_count: 1,
    enabled: true,
    sort_order: 1,
  };

  if (trigger === 'order_paid') {
    return [sendCard, { action_type: 'confirm_shipment', enabled: true, sort_order: 2 }];
  }
  return [sendCard];
};

// actionSummary 将规则动作转换成列表中的简短摘要。
export const actionSummary = (rule: ShippingRule) => {
  if (rule.trigger_type === 'order_created') {
    // target 是规则配置的改价目标价格。
    const target = adjustPriceTarget(rule.actions);
    return target ? `拍下后改价为 ¥${target}` : '未配置目标价格';
  }
  if (rule.trigger_type === 'review_missing_timeout') {
    return summarizeReviewPlan(rule.actions);
  }
  // cards 是当前规则中的卡密或模板动作列表。
  const cards = (rule.actions || []).filter(
    // 卡密动作筛选器保留两种可发货动作。
    action => action.action_type === 'send_card' || action.action_type === 'send_template',
  );
  if (!cards.length) return '未配置卡密库存';
  return cards.map(
    // 卡密动作格式化器优先展示模板名称或库存名称。
    action => action.action_type === 'send_template' ? action.delivery_template_name || `模板 ${action.delivery_template_id}` : action.card_name || `卡密 ${action.card_id}`,
  ).join(' / ');
};

// accentClasses 将触发类型主题色映射为规则页 Tailwind 类名。
export const accentClasses = (accent: TriggerMeta['accent'], selected = false) => {
  // map 保存每种主题色在选中和未选中状态下的样式。
  const map: Record<string, string> = {
    blue: selected ? 'border-blue-500 bg-blue-50 text-blue-700' : 'border-blue-100 bg-blue-50/60 text-blue-700 hover:border-blue-300',
    emerald: selected ? 'border-emerald-500 bg-emerald-50 text-emerald-700' : 'border-emerald-100 bg-emerald-50/60 text-emerald-700 hover:border-emerald-300',
    amber: selected ? 'border-amber-500 bg-amber-50 text-amber-700' : 'border-amber-100 bg-amber-50/60 text-amber-700 hover:border-amber-300',
    violet: selected ? 'border-violet-500 bg-violet-50 text-violet-700' : 'border-violet-100 bg-violet-50/60 text-violet-700 hover:border-violet-300',
  };
  return map[accent] || map.blue;
};

// statusPill 返回自动化规则启用状态对应的标签样式。
export const statusPill = (enabled: boolean) => enabled ? 'bg-emerald-100 text-emerald-700' : 'bg-gray-200 text-gray-500';

// accountLabel 选择账号在规则页展示时最有意义的名称。
export const accountLabel = (account?: AccountDetail) => account?.nickname || account?.remark || account?.id || '未知账号';

// boolFlag 兼容后端可能返回的布尔、数字和字符串标志值。
export const boolFlag = (value: unknown): boolean => value === true || value === 1 || value === '1';

/** productMatchConfig 只保留规则 JSON 中的商品名称匹配条件，切换触发类型时使用；丢掉条件会让规则扩大到全部商品。 */
export const productMatchConfig = (raw: string | undefined): string => {
  // current 是切换前的规则配置。
  const current = parseJSONObject(raw);
  return JSON.stringify(current.product_match_mode === 'name' ? { product_match_mode: 'name', product_name: current.product_name, product_spec: current.product_spec } : {});
};

/** withAllItemsConfirmation 将用户对全部商品发货的确认写入规则 JSON，保留其他配置；raw 为旧配置，confirmed 为明确勾选状态。 */
export const withAllItemsConfirmation = (raw: string | undefined, confirmed: boolean): string =>
  JSON.stringify({ ...parseJSONObject(raw), allow_all_items: confirmed });

/** withBuyerDailyOnce 写入或清除“同一买家每天只发一次”开关并保留其他配置；raw 为旧配置，enabled 为勾选状态。 */
export const withBuyerDailyOnce = (raw: string | undefined, enabled: boolean): string =>
  JSON.stringify({ ...parseJSONObject(raw), buyer_daily_once: enabled || undefined });

/** confirmsAfterDelivery 判断付款规则是否选择“交付后再确认发货”：只有明确停用的确认动作才算，缺少动作时仍按默认确认。 */
export const confirmsAfterDelivery = (actions?: AutomationAction[]): boolean =>
  (actions || []).some(/* action 是待核对的规则动作。 */ action => action.action_type === 'confirm_shipment' && action.enabled === false);

/** withConfirmAfterDelivery 写入“交付后再确认发货”选择并保留其他动作；actions 为空时先补上付款规则的默认动作。 */
export const withConfirmAfterDelivery = (actions: AutomationAction[] | undefined, deferred: boolean): AutomationAction[] => {
  // base 是现有动作；规则尚无动作时使用付款规则默认动作，避免只剩确认动作而丢失发货配置。
  const base = actions?.length ? actions : cardActionsForTrigger('order_paid');
  // hasConfirm 表示规则已有确认发货动作，可直接改写启用状态。
  const hasConfirm = base.some(/* action 是待核对的规则动作。 */ action => action.action_type === 'confirm_shipment');
  // complete 是保证含有确认发货动作的列表。
  const complete: AutomationAction[] = hasConfirm ? base : [...base, { action_type: 'confirm_shipment', enabled: true, sort_order: base.length + 1 }];
  return complete.map(/* action 是当前动作，只改写确认发货。 */ action => action.action_type === 'confirm_shipment' ? { ...action, enabled: !deferred } : action);
};

/** needsAllItemsConfirmation 判断 rule 是否为尚未确认的账号级付款发货规则，用于列表提示和避免误认已启用。 */
export const needsAllItemsConfirmation = (rule: Partial<ShippingRule>): boolean =>
  (rule.trigger_type || 'order_paid') === 'order_paid' && !rule.item_id && parseJSONObject(rule.config_json).product_match_mode !== 'name' && parseJSONObject(rule.config_json).allow_all_items !== true;

// variantPatchForCreatedCard 生成把新建卡密回填到发货规格的字段补丁；variableKey 非空时回填模板变量绑定，否则回填卡密库存。
export const variantPatchForCreatedCard = (variant: ShippingVariant, cardId: number, variableKey?: string): Partial<ShippingVariant> => {
  if (variableKey === undefined) return { card_id: cardId };
  return { template_bindings: (variant.template_bindings || []).map(/* binding 是当前规格已有的变量绑定。 */ binding => binding.variable_key === variableKey ? { ...binding, card_id: cardId } : binding) };
};

// canUseCreatedCard 判断新建的卡密能否被发起位置使用：必须已启用且（API 卡密）配置就绪；模板变量绑定不支持图片卡密。
export const canUseCreatedCard = (card: Card | undefined, variableKey?: string): boolean => !!card && isDeliveryCardReady(card) && (variableKey === undefined || card.type !== 'image');

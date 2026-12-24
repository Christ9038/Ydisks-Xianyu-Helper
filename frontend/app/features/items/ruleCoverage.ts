import type { AutomationTriggerType, Item, ShippingRule } from './models';

/** TRADE_AUTOMATION_TRIGGERS 是商品页可筛选的四类交易自动化触发器，顺序即下拉框展示顺序。 */
export const TRADE_AUTOMATION_TRIGGERS: ReadonlyArray<{
  /** trigger 是自动化规则的触发类型标识。 */
  trigger: AutomationTriggerType;
  /** label 是筛选下拉框中展示的中文名称。 */
  label: string;
}> = [
  { trigger: 'order_paid', label: '自动发货' },
  { trigger: 'buyer_reviewed', label: '评价赠品' },
  { trigger: 'review_missing_timeout', label: '求评价' },
  { trigger: 'order_created', label: '拍下改价' },
];

/** RuleCoverageFilter 是商品页规则筛选的取值：空串表示不筛选，'any' 表示未配置任何交易自动化，其余为缺少对应触发器。 */
export type RuleCoverageFilter = '' | 'any' | AutomationTriggerType;

/**
 * ruleTakesEffect 判断规则当前是否可能被自动化中心命中，与后端 Match 的筛选条件保持一致：
 * 必须启用、规格迁移已就绪（缺省视为就绪），账号级付款发货规则还必须经用户确认适用于全部商品。
 */
const ruleTakesEffect = (rule: ShippingRule): boolean => {
  if (!rule.enabled) return false;
  if (rule.sku_migration_status && rule.sku_migration_status !== 'ready') return false;
  // scope 是规则的商品范围；配置损坏的规则不会被后端命中。
  const scope = parseRuleScope(rule);
  if (!scope) return false;
  return rule.trigger_type !== 'order_paid' || Boolean(rule.item_id) || scope.nameMatch !== null || scope.allowAllItems;
};

/** RuleScope 是规则配置中的商品范围。 */
interface RuleScope {
  /** allowAllItems 表示用户已确认账号级发货规则适用于全部商品。 */
  allowAllItems: boolean;
  /** nameMatch 是商品名称条件，为空表示不按名称匹配。 */
  nameMatch: { /** name 是标题必须包含的文本。 */ name: string; /** multi 表示只匹配多规格商品。 */ multi: boolean } | null;
}

/** parseRuleScope 解析规则的商品范围，校验条件与后端 ParseProductMatch 一致；配置无效时返回 null。 */
const parseRuleScope = (rule: ShippingRule): RuleScope | null => {
  // config 是规则配置对象。
  let config: Record<string, unknown>;
  try {
    // parsed 是解析后的配置，只接受对象。
    const parsed: unknown = JSON.parse(rule.config_json || '{}');
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
    config = parsed as Record<string, unknown>;
  } catch {
    return null;
  }
  // allowAllItems 是全部商品确认标记。
  const allowAllItems = config.allow_all_items === true;
  if (!config.product_match_mode) return { allowAllItems, nameMatch: null };
  // name 是去除首尾空白的标题条件。
  const name = typeof config.product_name === 'string' ? config.product_name.trim() : '';
  if (config.product_match_mode !== 'name' || !name || (config.product_spec !== 'single' && config.product_spec !== 'multi')) return null;
  return { allowAllItems, nameMatch: { name, multi: config.product_spec === 'multi' } };
};

/** inItemScope 按后端顺序从同类触发器规则中选出适用于商品的一组：专属规则优先，其次名称匹配规则，最后是通用规则。 */
const inItemScope = (item: Item, rules: ShippingRule[]): ShippingRule[] => {
  // owned 是属于该账号或适用于全部账号、且名称条件成立的规则。
  const owned = rules.filter(/* rule 是待判断归属与名称条件的规则。 */ rule => {
    if (rule.cookie_id && rule.cookie_id !== item.cookie_id) return false;
    // scope 是该规则的商品范围。
    const scope = parseRuleScope(rule);
    if (!scope) return false;
    return !scope.nameMatch || ((item.item_title || '').includes(scope.nameMatch.name) && Boolean(Number(item.is_multi_spec)) === scope.nameMatch.multi);
  });
  // itemLevel 是仅属于该商品的规则。
  const itemLevel = owned.filter(/* rule 判断是否为该商品的专属规则。 */ rule => rule.item_id === item.item_id);
  if (itemLevel.length > 0) return itemLevel;
  // accountLevel 是未指定商品的规则。
  const accountLevel = owned.filter(/* rule 判断是否未指定商品。 */ rule => !rule.item_id);
  // named 是名称匹配规则，优先于全部商品规则。
  const named = accountLevel.filter(/* rule 判断是否带名称条件。 */ rule => Boolean(parseRuleScope(rule)?.nameMatch));
  return named.length > 0 ? named : accountLevel;
};

/** linkedRulesForItem 返回商品卡片展示的关联规则（含未启用规则）；每类触发器分别按后端范围口径选取，互不遮盖。 */
export const linkedRulesForItem = (item: Item, rules: ShippingRule[]): ShippingRule[] => (
  TRADE_AUTOMATION_TRIGGERS.flatMap(/* entry 是一类交易自动化触发器。 */ entry => inItemScope(item, rules.filter(/* rule 保留同触发类型的规则。 */ rule => (rule.trigger_type || 'order_paid') === entry.trigger)))
);

/**
 * countTriggerRules 按后端匹配顺序统计商品在某类触发器下生效的规则条数：
 * 优先返回该商品自己的有效规则数，没有时回退到名称匹配规则，再回退到账号级或全部账号的有效规则数。
 */
export const countTriggerRules = (item: Item, trigger: AutomationTriggerType, rules: ShippingRule[]): number => {
  return inItemScope(item, rules.filter(/* rule 保留同触发类型且当前会生效的规则。 */ rule => rule.trigger_type === trigger && ruleTakesEffect(rule))).length;
};

/** itemHasTrigger 判断商品是否被某类触发器覆盖，即 countTriggerRules 大于 0。 */
export const itemHasTrigger = (item: Item, trigger: AutomationTriggerType, rules: ShippingRule[]): boolean => countTriggerRules(item, trigger, rules) > 0;

/** matchesRuleCoverageFilter 判断商品是否满足当前规则筛选；筛选值为空时全部通过。 */
export const matchesRuleCoverageFilter = (item: Item, filter: RuleCoverageFilter, rules: ShippingRule[]): boolean => {
  if (filter === '') return true;
  if (filter === 'any') return !TRADE_AUTOMATION_TRIGGERS.some(/* entry 是一类交易自动化触发器。 */ entry => itemHasTrigger(item, entry.trigger, rules));
  return !itemHasTrigger(item, filter, rules);
};

/** ITEM_LIST_PAGE_SIZE 是列表视图每页展示的商品数量。 */
export const ITEM_LIST_PAGE_SIZE = 20;

/** ItemPage 描述一次分页计算的结果。 */
export interface ItemPage<T> {
  /** rows 是当前页的数据行。 */
  rows: T[];
  /** page 是修正到合法范围后的页码，从 1 开始。 */
  page: number;
  /** totalPages 是总页数，至少为 1。 */
  totalPages: number;
}

/** paginateItems 按页码切片；页码超出范围时修正到最近的合法页，避免筛选后停留在空页。 */
export const paginateItems = <T,>(items: T[], page: number, pageSize: number = ITEM_LIST_PAGE_SIZE): ItemPage<T> => {
  // totalPages 是向上取整的总页数，空列表也保留一页。
  const totalPages = Math.max(1, Math.ceil(items.length / pageSize));
  // current 是修正后的页码。
  const current = Math.min(Math.max(1, page), totalPages);
  return { rows: items.slice((current - 1) * pageSize, current * pageSize), page: current, totalPages };
};

import type { ItemSkuSpec } from './models';
import type { AutomationTriggerType,ShippingRule,ShippingVariant } from './types';
import { emptyVariant } from './utils';

/** MAX_PREFILL_SKUS 是自动展开发货行的规格数上限；超过时只提供下拉选择，避免弹窗渲染过多编辑行。 */
export const MAX_PREFILL_SKUS = 100;

/** normalizeSpecColumn 把规格列统一为中文分号并去除各维度首尾空白，口径与后端规格匹配一致。 */
const normalizeSpecColumn = (raw: string): string => raw.replace(/;/g, '；').split('；').map(/* part 是一个规格维度。 */ part => part.trim()).join('；');

/** specKey 生成规格组合的比较键；名称或值为空时返回空串，表示规格尚未填写完整。 */
export const specKey = (specName: string, specValue: string): string => {
  // name、value 是规范化后的规格列。
  const [name, value] = [normalizeSpecColumn(specName), normalizeSpecColumn(specValue)];
  return name && value ? JSON.stringify([name, value]) : '';
};

/** variantSpecKey 返回发货行的规格比较键。 */
export const variantSpecKey = (variant: ShippingVariant): string => specKey(variant.spec_name, variant.spec_value);

/** specPairs 把规格列拆成“名称、值”对；不完整或两列维度数不同时返回空数组。 */
const specPairs = (specName: string, specValue: string): string[][] => {
  // names、values 是按位置对应的规格维度。
  const [names, values] = [normalizeSpecColumn(specName).split('；'), normalizeSpecColumn(specValue).split('；')];
  return names.length === values.length && names.every(Boolean) && values.every(Boolean) ? names.map(/* name 与同位置的值配对。 */ (name, index) => [name, values[index]]) : [];
};

/** unorderedSpecKey 生成忽略维度顺序的比较键，与后端发货匹配口径一致；含重名维度时退回区分顺序的比较键。 */
export const unorderedSpecKey = (specName: string, specValue: string): string => {
  // pairs 是规格的名称与值。
  const pairs = specPairs(specName, specValue);
  // distinct 表示维度名称互不相同，可以按名称对应。
  const distinct = new Set(pairs.map(/* pair 取维度名称。 */ pair => pair[0])).size === pairs.length;
  return pairs.length > 0 && distinct ? pairs.map(/* pair 序列化为可排序文本。 */ pair => JSON.stringify(pair)).sort().join() : specKey(specName, specValue);
};

/** variantUnorderedKey 返回发货行忽略维度顺序的规格键。 */
const variantUnorderedKey = (variant: ShippingVariant): string => unorderedSpecKey(variant.spec_name, variant.spec_value);

/** alignSkuOrder 按已有行的维度顺序改写平台规格；同一规则的规格名称顺序必须一致，否则无法保存。维度不同时原样返回。 */
export const alignSkuOrder = (sku: ItemSkuSpec, specName: string): ItemSkuSpec => {
  // names 是已有行的规格名称顺序。
  const names = normalizeSpecColumn(specName).split('；');
  // pairs 是平台规格的名称与值。
  const pairs = specPairs(sku.specName, sku.specValue);
  // values 是按已有顺序排列的规格值；缺少的维度为 undefined。
  const values = names.map(/* name 查找同名维度的值。 */ name => pairs.find(/* pair 是平台规格的一个维度。 */ pair => pair[0] === name)?.[1]);
  if (new Set(names).size !== pairs.length || values.some(/* value 判断维度是否缺失。 */ value => !value)) return sku;
  return { ...sku, specName: names.join('；'), specValue: values.join('；') };
};

/** rowKeySequence 是新行标识的页面内递增序号，只保证不重复。 */
let rowKeySequence = 0;

/** BLANK_ROW_KEY 是草稿没有任何行时占位空白行的标识。 */
export const BLANK_ROW_KEY = 'blank';

/** withRowKeys 为缺少标识的发货行补上稳定标识：已保存行使用动作 ID，新行使用序号，两者不会相同。 */
export const withRowKeys = (rule: Partial<ShippingRule> | null): Partial<ShippingRule> | null => {
  if (!rule?.variants?.some(/* variant 判断是否缺少标识。 */ variant => !variant.row_key)) return rule;
  return { ...rule, variants: rule.variants.map(/* variant 只在缺少时补标识。 */ variant => variant.row_key ? variant : { ...variant, row_key: variant.id ? `id:${variant.id}` : `new:${++rowKeySequence}` }) };
};

/** isDeliveryTrigger 判断触发类型是否按规格行发货；改价和求评价规则不使用规格行。 */
export const isDeliveryTrigger = (trigger: AutomationTriggerType): boolean => trigger === 'order_paid' || trigger === 'buyer_reviewed';

/** isVariantConfigured 判断发货行是否已选择卡密库存或发货模板。 */
export const isVariantConfigured = (variant: ShippingVariant): boolean => Boolean(variant.delivery_mode === 'template' ? variant.delivery_template_id : variant.card_id);

/** usableSkus 去掉平台数据无法可靠识别的规格和重复规格，保持平台顺序。 */
export const usableSkus = (skus: ItemSkuSpec[]): ItemSkuSpec[] => {
  // seen 保存已出现的规格键。
  const seen = new Set<string>();
  return skus.filter(/* sku 是待检查的平台规格。 */ sku => {
    // key 是当前规格的比较键。
    const key = specKey(sku.specName, sku.specValue);
    if (!key || seen.has(key)) return false;
    seen.add(key);
    return true;
  });
};

/**
 * mergeSkuVariants 为缺少的平台规格补上空白发货行。已有行的内容和顺序不变，只丢弃既无规格又未配置的空白行；
 * 仅维度顺序不同的规格视为已有，新行沿用已有行的顺序。规格数超过上限时不展开，原样返回。
 */
export const mergeSkuVariants = (variants: ShippingVariant[], skus: ItemSkuSpec[]): ShippingVariant[] => {
  // candidates 是可用于规则匹配的平台规格。
  const candidates = usableSkus(skus);
  if (candidates.length === 0 || candidates.length > MAX_PREFILL_SKUS) return variants;
  // kept 是需要保留的已有发货行。
  const kept = variants.filter(/* variant 是待判断的已有行。 */ variant => isVariantConfigured(variant) || variant.spec_name.trim() || variant.spec_value.trim());
  // existing 是已有行覆盖的规格，忽略维度顺序。
  const existing = new Set(kept.map(variantUnorderedKey));
  // orderName 是首个完整已有行的规格名称，决定新行的维度顺序；没有时使用平台顺序。
  const orderName = kept.find(variantSpecKey)?.spec_name || '';
  return [
    ...kept,
    ...candidates.filter(/* sku 判断平台规格是否还没有对应行。 */ sku => !existing.has(unorderedSpecKey(sku.specName, sku.specValue)))
      .map(/* sku 改写为已有行的维度顺序。 */ sku => alignSkuOrder(sku, orderName))
      .map(/* sku 转换为等待用户选择发货内容的新行。 */ sku => ({ ...emptyVariant(), spec_name: sku.specName, spec_value: sku.specValue })),
  ];
};

/** withoutPrefilledVariants 删除由 skus 预制且用户尚未配置的行，用于切换商品或适用范围时清理旧规格。 */
export const withoutPrefilledVariants = (variants: ShippingVariant[], skus: ItemSkuSpec[]): ShippingVariant[] => {
  // prefilled 是旧商品的规格键。
  const prefilled = new Set(usableSkus(skus).map(/* sku 生成规格键。 */ sku => unorderedSpecKey(sku.specName, sku.specValue)));
  // kept 是已配置或由用户自行填写的行。
  const kept = variants.filter(/* variant 是待判断的发货行。 */ variant => isVariantConfigured(variant) || !prefilled.has(variantUnorderedKey(variant)));
  return kept.length === 0 && variants.length > 0 ? [emptyVariant()] : kept;
};

/** ruleItemKey 返回规则草稿绑定商品的“账号 + 商品”键；未绑定具体商品时为空串。 */
export const ruleItemKey = (rule: Partial<ShippingRule> | null): string => (rule?.cookie_id && rule.item_id ? JSON.stringify([rule.cookie_id, rule.item_id]) : '');

/** MAX_LISTED_SPECS 是保存确认框中逐个列出的未配置规格数。 */
const MAX_LISTED_SPECS = 10;

/** skippedVariantsPrompt 生成保存时跳过未配置行的确认文案；没有需要跳过的行时返回空串。 */
export const skippedVariantsPrompt = (variants: ShippingVariant[]): string => {
  // skipped 是没有选择卡密库存或发货模板的行。
  const skipped = variants.filter(/* variant 是待判断的发货行。 */ variant => !isVariantConfigured(variant));
  if (skipped.length === 0) return '';
  // covered 是已有其他行负责发货的规格。
  const covered = new Set(variants.filter(isVariantConfigured).map(variantUnorderedKey));
  // missing 是保存后本规则完全不会发货的规格值，按规格去重。
  const missing = [...new Map(skipped.map(/* variant 生成规格键与展示文案。 */ variant => [variantUnorderedKey(variant), variant.spec_value.trim()] as const)
    .filter(/* entry 排除未填规格和已有发货内容的规格。 */ entry => entry[0] && !covered.has(entry[0]))).values()];
  if (missing.length === 0) return `有 ${skipped.length} 行没有选择卡密库存或发货模板，将不会保存。确定继续吗？`;
  // listed 是确认框中展示的规格清单。
  const listed = missing.slice(0, MAX_LISTED_SPECS).map(/* value 是一个未配置的规格值。 */ value => `- ${value}`).join('\n');
  // rest 是未逐个列出的规格数量。
  const rest = missing.length - MAX_LISTED_SPECS;
  return `以下规格没有选择卡密库存或发货模板，买家购买后，本规则不会自动发货：\n${listed}${rest > 0 ? `\n……另有 ${rest} 个规格` : ''}\n\n确定跳过这些规格并保存吗？`;
};

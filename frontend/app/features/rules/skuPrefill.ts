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
 * 规格数超过上限时不展开，原样返回。
 */
export const mergeSkuVariants = (variants: ShippingVariant[], skus: ItemSkuSpec[]): ShippingVariant[] => {
  // candidates 是可用于规则匹配的平台规格。
  const candidates = usableSkus(skus);
  if (candidates.length === 0 || candidates.length > MAX_PREFILL_SKUS) return variants;
  // kept 是需要保留的已有发货行。
  const kept = variants.filter(/* variant 是待判断的已有行。 */ variant => isVariantConfigured(variant) || variant.spec_name.trim() || variant.spec_value.trim());
  // existing 是已有行覆盖的规格。
  const existing = new Set(kept.map(variantSpecKey));
  return [
    ...kept,
    ...candidates.filter(/* sku 判断平台规格是否还没有对应行。 */ sku => !existing.has(specKey(sku.specName, sku.specValue)))
      .map(/* sku 转换为等待用户选择发货内容的新行。 */ sku => ({ ...emptyVariant(), spec_name: sku.specName, spec_value: sku.specValue })),
  ];
};

/** withoutPrefilledVariants 删除由 skus 预制且用户尚未配置的行，用于切换商品或适用范围时清理旧规格。 */
export const withoutPrefilledVariants = (variants: ShippingVariant[], skus: ItemSkuSpec[]): ShippingVariant[] => {
  // prefilled 是旧商品的规格键。
  const prefilled = new Set(usableSkus(skus).map(/* sku 生成规格键。 */ sku => specKey(sku.specName, sku.specValue)));
  // kept 是已配置或由用户自行填写的行。
  const kept = variants.filter(/* variant 是待判断的发货行。 */ variant => isVariantConfigured(variant) || !prefilled.has(variantSpecKey(variant)));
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
  const covered = new Set(variants.filter(isVariantConfigured).map(variantSpecKey));
  // missing 是保存后本规则完全不会发货的规格值，按规格去重。
  const missing = [...new Map(skipped.map(/* variant 生成规格键与展示文案。 */ variant => [variantSpecKey(variant), variant.spec_value.trim()] as const)
    .filter(/* entry 排除未填规格和已有发货内容的规格。 */ entry => entry[0] && !covered.has(entry[0]))).values()];
  if (missing.length === 0) return `有 ${skipped.length} 行没有选择卡密库存或发货模板，将不会保存。确定继续吗？`;
  // listed 是确认框中展示的规格清单。
  const listed = missing.slice(0, MAX_LISTED_SPECS).map(/* value 是一个未配置的规格值。 */ value => `- ${value}`).join('\n');
  // rest 是未逐个列出的规格数量。
  const rest = missing.length - MAX_LISTED_SPECS;
  return `以下规格没有选择卡密库存或发货模板，买家购买后，本规则不会自动发货：\n${listed}${rest > 0 ? `\n……另有 ${rest} 个规格` : ''}\n\n确定跳过这些规格并保存吗？`;
};

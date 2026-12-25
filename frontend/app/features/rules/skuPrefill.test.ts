import { describe,expect,test } from 'vitest';
import type { ItemSkuSpec } from './models';
import { isVariantConfigured,unorderedSpecKey,withRowKeys,MAX_PREFILL_SKUS,mergeSkuVariants,ruleItemKey,skippedVariantsPrompt,specKey,usableSkus,withoutPrefilledVariants } from './skuPrefill';
import type { ShippingVariant } from './types';
import { emptyVariant } from './utils';

// sku 构造“颜色”维度下的平台规格。
const sku = (value: string, name = '颜色'): ItemSkuSpec => ({ specName: name, specValue: value, label: value, priceCents: 100 });
// row 构造一行发货内容。
const row = (patch: Partial<ShippingVariant>): ShippingVariant => ({ ...emptyVariant(), ...patch });

describe('规格预制纯函数', /* 覆盖合并、清理与确认文案。 */ () => {
  test('规格键统一分号与空白，不完整时为空', /* 与后端匹配口径一致。 */ () => {
    expect(specKey('颜色; 尺码', ' 红；M ')).toBe(specKey('颜色；尺码', '红；M'));
    expect(specKey('颜色', ' ')).toBe('');
    expect(specKey('', '红')).toBe('');
  });

  test('忽略无法识别和重复的平台规格', /* 保持平台顺序。 */ () => {
    expect(usableSkus([sku('红'), sku('', ''), sku('红 '), sku('蓝')]).map(/* item 取规格值。 */ item => item.specValue)).toEqual(['红', '蓝']);
  });

  test('空白草稿按平台顺序展开', /* 空白行被替换。 */ () => {
    // merged 是合并结果。
    const merged = mergeSkuVariants([emptyVariant()], [sku('红；M', '颜色；尺码'), sku('蓝；M', '颜色；尺码')]);
    expect(merged.map(/* item 取规格列。 */ item => [item.spec_name, item.spec_value, item.card_id])).toEqual([['颜色；尺码', '红；M', 0], ['颜色；尺码', '蓝；M', 0]]);
  });

  test('保留已有行并只补缺少的规格', /* 同规格多行、未填规格的已配置行和手填行都不变。 */ () => {
    // existing 是用户已有的发货行。
    const existing = [row({ id: 'a', spec_name: '颜色', spec_value: '红', card_id: 1 }), row({ id: 'b', spec_name: '颜色', spec_value: '红', card_id: 2 }), row({ card_id: 3 }), row({ spec_name: '颜色', spec_value: '旧' })];
    // merged 是合并结果。
    const merged = mergeSkuVariants(existing, [sku('红'), sku('蓝')]);
    expect(merged.slice(0, 4)).toEqual(existing);
    expect(merged.slice(4).map(/* item 取规格值。 */ item => item.spec_value)).toEqual(['蓝']);
    expect(mergeSkuVariants(merged, [sku('红'), sku('蓝')])).toEqual(merged);
  });

  test('没有可用规格或超过上限时原样返回', /* 上限边界。 */ () => {
    // variants 是原始行。
    const variants = [emptyVariant()];
    // many 生成指定数量的规格。
    const many = (count: number) => Array.from({ length: count }, /* index 生成唯一规格值。 */ (_, index) => sku(`v${index}`));
    expect(mergeSkuVariants(variants, [sku('', '')])).toBe(variants);
    expect(mergeSkuVariants(variants, many(MAX_PREFILL_SKUS + 1))).toBe(variants);
    expect(mergeSkuVariants(variants, many(MAX_PREFILL_SKUS))).toHaveLength(MAX_PREFILL_SKUS);
  });

  test('切换范围时只清理未配置的预制行', /* 已配置与手填行保留。 */ () => {
    // configured 是已配置的预制行。
    const configured = row({ spec_name: '颜色', spec_value: '红', card_id: 1 });
    // manual 是用户手填的行。
    const manual = row({ spec_name: '版本', spec_value: '专业' });
    // prefilled 是未配置的预制行。
    const prefilled = row({ spec_name: '颜色', spec_value: '蓝' });
    expect(withoutPrefilledVariants([configured, manual, prefilled], [sku('红'), sku('蓝')])).toEqual([configured, manual]);
    expect(withoutPrefilledVariants([prefilled], [sku('蓝')])).toEqual([emptyVariant()]);
    expect(withoutPrefilledVariants([], [sku('蓝')])).toEqual([]);
  });

  test('仅维度顺序不同的规格视为已有，新行沿用已有顺序', /* 避免重复行和无法保存的混合顺序。 */ () => {
    // saved 是按相反顺序保存的已配置行。
    const saved = row({ spec_name: '尺码；颜色', spec_value: 'M；红', card_id: 1 });
    // platform 是平台顺序的两个规格。
    const platform = [sku('红；M', '颜色；尺码'), sku('蓝；M', '颜色；尺码')];
    // merged 是合并结果。
    const merged = mergeSkuVariants([saved], platform);
    expect(merged.map(/* item 取规格列。 */ item => [item.spec_name, item.spec_value])).toEqual([['尺码；颜色', 'M；红'], ['尺码；颜色', 'M；蓝']]);
    expect(mergeSkuVariants(merged, platform)).toEqual(merged);
    expect(withoutPrefilledVariants(merged, platform)).toEqual([saved]);
    expect(skippedVariantsPrompt([saved, row({ spec_name: '颜色；尺码', spec_value: '红；M' })])).toContain('有 1 行');
    expect(unorderedSpecKey('颜色；尺码', '红；M')).not.toBe(unorderedSpecKey('颜色；尺码', 'M；红'));
    expect(unorderedSpecKey('规格；规格', 'A；B')).not.toBe(unorderedSpecKey('规格；规格', 'B；A'));
  });

  test('已有行的维度与平台不同时新行使用平台顺序', /* 不猜测缺少的维度。 */ () => {
    // rows 覆盖维度名称不同、维度更少和两列维度数不一致。
    const rows = [row({ spec_name: '款式；尺码', spec_value: 'A；M', card_id: 1 }), row({ spec_name: '颜色', spec_value: '红', card_id: 1 }), row({ spec_name: '颜色；尺码', spec_value: '红', card_id: 1 })];
    for (const /* saved 是当前已有行。 */ saved of rows) {
      expect(mergeSkuVariants([saved], [sku('红；M', '颜色；尺码')])[1]).toMatchObject({ spec_name: '颜色；尺码', spec_value: '红；M' });
    }
  });

  test('行标识对数据库编号与新行不重复且保持稳定', /* 防止界面错行。 */ () => {
    // rule 是含一条已保存行和多条新行的草稿。
    const rule = withRowKeys({ variants: [row({ id: '3' }), row({}), row({}), row({}), row({})] });
    // keys 是全部行标识。
    const keys = rule?.variants?.map(/* item 取行标识。 */ item => item.row_key);
    expect(keys?.[0]).toBe('id:3');
    expect(new Set(keys).size).toBe(5);
    expect(withRowKeys(rule)).toBe(rule);
    expect(withRowKeys(null)).toBeNull();
  });

  test('配置判断与商品键', /* 卡密、模板和未绑定商品。 */ () => {
    expect(isVariantConfigured(row({ card_id: 1 }))).toBe(true);
    expect(isVariantConfigured(row({ delivery_mode: 'template', card_id: 1 }))).toBe(false);
    expect(isVariantConfigured(row({ delivery_mode: 'template', delivery_template_id: 2 }))).toBe(true);
    expect(ruleItemKey(null)).toBe('');
    expect(ruleItemKey({ cookie_id: 'a' })).toBe('');
    expect(ruleItemKey({ cookie_id: 'a', item_id: 'b' })).toBe('["a","b"]');
  });

  test('确认文案列出未发货规格并限制数量', /* 四种情形。 */ () => {
    // done 是已配置的红色行。
    const done = row({ spec_name: '颜色', spec_value: '红', card_id: 1 });
    expect(skippedVariantsPrompt([done])).toBe('');
    expect(skippedVariantsPrompt([done, row({ spec_name: '颜色', spec_value: '蓝' })])).toContain('- 蓝');
    // covered 只有多余行，规格本身已有发货内容。
    const covered = skippedVariantsPrompt([done, row({ spec_name: '颜色', spec_value: '红' }), emptyVariant()]);
    expect(covered).toContain('有 2 行');
    expect(covered).not.toContain('不会自动发货');
    // long 有 12 个未配置规格。
    const long = skippedVariantsPrompt([done, ...Array.from({ length: 12 }, /* index 生成规格值。 */ (_, index) => row({ spec_name: '颜色', spec_value: `v${index}` }))]);
    expect(long).toContain('- v9');
    expect(long).not.toContain('- v10');
    expect(long).toContain('另有 2 个规格');
  });
});

import { RefreshCw } from 'lucide-react';
import React,{ useState } from 'react';
import type { ItemSkuSpec } from '../models';
import { MAX_PREFILL_SKUS,specKey,unorderedSpecKey,usableSkus,variantSpecKey } from '../skuPrefill';
import type { ShippingVariant } from '../types';
import type { SkuPrefillState } from '../useItemSkuPrefill';

/** SkuPrefillBarProps 描述规格读取按钮与状态提示的输入。 */
export interface SkuPrefillBarProps {
  /** prefill 是当前商品的规格读取状态。 */
  prefill: SkuPrefillState;
  /** onLoad 由用户点击触发，重新向闲鱼读取一次规格。 */
  onLoad: () => void;
}

/** readySummary 生成读取完成后的说明，包括未展开和无法识别的规格。 */
const readySummary = (skus: ItemSkuSpec[]): string => {
  // usable 是可用于规则匹配的规格数。
  const usable = usableSkus(skus).length;
  // unusable 是需要用户手动填写的规格数。
  const unusable = skus.length - usable;
  return [
    usable > MAX_PREFILL_SKUS ? `已读取 ${usable} 个规格，数量较多，未自动添加，请在每行的下拉框中选择。` : `已读取 ${usable} 个规格，缺少的规格已添加到下方。`,
    unusable > 0 ? `另有 ${unusable} 个规格无法识别，请手动填写。` : '',
  ].join('');
};

/** SkuPrefillBar 提供“从闲鱼读取规格”按钮，并显示读取中、完成或失败的说明。 */
export const SkuPrefillBar: React.FC<SkuPrefillBarProps> = ({ prefill, onLoad }) => {
  // loading 表示读取仍在进行，用于阻止重复点击。
  const loading = prefill.status === 'loading';
  return (
    <div className="mb-3 flex flex-wrap items-center gap-3 rounded-xl bg-gray-50 px-3 py-2">
      <button type="button" disabled={loading} onClick={onLoad} className="flex items-center gap-1.5 text-xs font-bold text-brand hover:underline disabled:opacity-50">
        <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
        从闲鱼读取规格
      </button>
      <span role="status" className={`min-w-0 text-xs leading-5 ${prefill.status === 'failed' ? 'text-red-600' : 'text-gray-500'}`}>
        {prefill.status === 'loading' && '正在读取规格…'}
        {prefill.status === 'ready' && readySummary(prefill.skus)}
        {prefill.status === 'failed' && `${prefill.message}。你也可以手动填写规格。`}
        {prefill.status === 'idle' && '读取后只添加缺少的规格，不改动已有内容。'}
      </span>
    </div>
  );
};

/** VariantSpecFieldsProps 描述一行发货内容的规格编辑输入。 */
export interface VariantSpecFieldsProps {
  /** index 是当前行号。 */
  index: number;
  /** variant 是当前发货行。 */
  variant: ShippingVariant;
  /** skus 是已从闲鱼读取的规格；为空时只能手动填写。 */
  skus: ItemSkuSpec[];
  /** updateVariant 更新当前行字段。 */
  updateVariant: (index: number, patch: Partial<ShippingVariant>) => void;
}

/** MANUAL_OPTION 是下拉框中“手动填写”的选项值；规格键是 JSON 数组，不会与它相同。 */
const MANUAL_OPTION = 'manual';

/** VariantSpecFields 编辑一行的规格：已读取规格时用下拉框选择，否则手动填写名称和值。 */
export const VariantSpecFields: React.FC<VariantSpecFieldsProps> = ({ index, variant, skus, updateVariant }) => {
  // [manual, setManual] 保存用户是否在手动填写；一旦编辑输入框就保持，直到从下拉框选中平台规格，避免输入途中命中已知规格时输入框消失。
  const [manual, setManual] = useState(false);
  // options 是可选的平台规格。
  const options = usableSkus(skus);
  // currentKey 是当前行的规格键，规格不完整时为空。
  const currentKey = variantSpecKey(variant);
  // known 表示当前规格存在于平台返回的结果。
  const known = options.some(/* sku 是待比较的平台规格。 */ sku => specKey(sku.specName, sku.specValue) === currentKey);
  // reordered 表示闲鱼有同一规格，只是维度顺序不同。
  const reordered = !known && !!currentKey && options.some(/* sku 是待比较的平台规格。 */ sku => unorderedSpecKey(sku.specName, sku.specValue) === unorderedSpecKey(variant.spec_name, variant.spec_value));
  // blank 表示当前行还没有填写任何规格。
  const blank = !variant.spec_name.trim() && !variant.spec_value.trim();
  // showInputs 表示显示手动输入框：没有平台规格、用户主动选择，或当前规格不在平台结果里。
  const showInputs = options.length === 0 || manual || (!blank && !known);
  return (
    <>
      {options.length > 0 && (
        <div className={showInputs ? 'md:col-span-full' : 'md:col-span-2'}>
          <label className="block text-xs font-bold text-gray-600 mb-2">商品规格</label>
          <select
            aria-label="商品规格"
            value={showInputs ? MANUAL_OPTION : currentKey}
            onChange={/* event 是规格选择；选中平台规格时同时写入名称和值。 */ event => {
              // selected 是用户选中的平台规格。
              const selected = options.find(/* sku 按规格键匹配。 */ sku => specKey(sku.specName, sku.specValue) === event.target.value);
              setManual(event.target.value === MANUAL_OPTION);
              if (selected) updateVariant(index, { spec_name: selected.specName, spec_value: selected.specValue });
            }}
            className="w-full ios-input px-3 py-2.5 rounded-lg"
          >
            <option value="" disabled>请选择规格</option>
            {options.map(/* sku 渲染为规格与价格选项。 */ sku => <option key={specKey(sku.specName, sku.specValue)} value={specKey(sku.specName, sku.specValue)}>{sku.label}（¥{(sku.priceCents / 100).toFixed(2)}）</option>)}
            <option value={MANUAL_OPTION}>手动填写</option>
          </select>
          {currentKey && !known && <p className="mt-1.5 text-xs text-amber-700">{reordered ? '此规格的名称顺序与闲鱼返回的不同。发货时按订单中的顺序匹配，请对照订单详情核对。' : '闲鱼商品中未找到此规格，请核对。'}</p>}
        </div>
      )}
      {showInputs && (
        <>
          <div>
            <label className="block text-xs font-bold text-gray-600 mb-2">规格名称（多 SKU 用；连接）</label>
            <input
              aria-label="规格名称"
              value={variant.spec_name}
              onChange={/* event 是用户手动填写的规格名称。 */ event => { setManual(true); updateVariant(index, { spec_name: event.target.value }); }}
              className="w-full ios-input px-3 py-2.5 rounded-lg"
              placeholder="例如：颜色；尺码"
            />
          </div>
          <div>
            <label className="block text-xs font-bold text-gray-600 mb-2">规格值（按同顺序填写）</label>
            <input
              aria-label="规格值"
              value={variant.spec_value}
              onChange={/* event 是用户手动填写的规格值。 */ event => { setManual(true); updateVariant(index, { spec_value: event.target.value }); }}
              className="w-full ios-input px-3 py-2.5 rounded-lg"
              placeholder="例如：红色；M"
            />
          </div>
        </>
      )}
    </>
  );
};

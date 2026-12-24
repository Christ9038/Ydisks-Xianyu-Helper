import React,{ useState } from 'react';
import { isCardNotInStockError,recordManualSale } from '../api';
import type { Card } from '../models';
import { localDateTimeSeconds,useSaleSubmission } from '../saleCorrections';

// SaleFormProps 是补录与批量修正表单共用的属性。
export interface SaleFormProps {
  // card 是操作所属的卡密组，成本默认取它的当前成本单价。
  card: Card;
  // onSaved 在写入成功后调用，message 是给用户的结果提示。
  onSaved: (message: string) => void;
  // onCancel 关闭表单。
  onCancel: () => void;
  // onBusy 在写入开始与结束时调用，供弹窗锁定其他操作。
  onBusy: (busy: boolean) => void;
}

// ManualSaleForm 补录一条已在系统外发出的卡密；initialContent 是从未售列表选中的卡密，空文本表示手填。
export const ManualSaleForm: React.FC<SaleFormProps & { /* initialContent 是预填卡密。 */ initialContent: string }> = ({ card, initialContent, onSaved, onCancel, onBusy }) => {
  // form 保存用户输入；soldAt 为空表示当前时间。
  const [form, setForm] = useState({ content: initialContent, orderId: '', soldAt: '', unitCost: card.unit_cost ?? '0.00' });
  // submission 管理补录请求状态。
  const submission = useSaleSubmission('补录售出记录失败', onBusy);
  // needsConfirm 表示服务端提示卡密不在库存，需要用户确认只补录记录。
  const needsConfirm = isCardNotInStockError(submission.failure);
  // change 更新一个字段并清除旧错误，避免用旧确认提交新内容。
  const change = (patch: Partial<typeof form>) => {
    submission.clearError();
    setForm(/* previous 是更新前的表单。 */ previous => ({ ...previous, ...patch }));
  };
  // submit 提交补录；处于确认状态时允许缺库存。
  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    // removed 表示该卡密是否从未售库存移除。
    let removed = false;
    // saved 表示写入是否成功。
    const saved = await submission.submit(/* 提交当前表单。 */ async () => {
      removed = await recordManualSale(card.id, {
        content: form.content.trim(), orderId: form.orderId.trim(), soldAt: localDateTimeSeconds(form.soldAt), unitCost: form.unitCost.trim(), allowMissingStock: needsConfirm,
      });
    });
    if (saved) onSaved(removed ? '已标记为已售，并从未售库存移除' : '已补录售出记录，库存未变化');
  };

  return (
    <form aria-label="补录已售" onSubmit={submit} className="space-y-3 rounded-xl border border-gray-100 p-4">
      <p className="text-sm text-gray-500">用于登记已在系统外发出的卡密。只修改库存和售出记录，不会给买家发消息，也不会改变订单状态。</p>
      <label className="block text-sm font-bold text-gray-700">卡密
        <input aria-label="卡密" required readOnly={initialContent !== ''} value={form.content} onChange={/* event 是卡密输入事件。 */ event => change({ content: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 font-mono text-sm" />
      </label>
      <label className="block text-sm font-bold text-gray-700">订单号（选填）
        <input aria-label="订单号" value={form.orderId} onChange={/* event 是订单号输入事件。 */ event => change({ orderId: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 text-sm" />
        <span className="mt-1 block text-xs font-normal text-gray-500">只能关联已发货或已完成的订单。不填时只补录卡密记录，不计入销售统计的成本。</span>
      </label>
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="block text-sm font-bold text-gray-700">售出时间（留空为现在）
          <input aria-label="售出时间" type="datetime-local" value={form.soldAt} onChange={/* event 是时间输入事件。 */ event => change({ soldAt: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 text-sm" />
        </label>
        <label className="block text-sm font-bold text-gray-700">成本单价（元）
          <input aria-label="成本单价" inputMode="decimal" value={form.unitCost} onChange={/* event 是成本输入事件。 */ event => change({ unitCost: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 text-sm" />
        </label>
      </div>
      {submission.error && <p role="alert" className="text-sm text-red-600">{submission.error}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" onClick={onCancel} disabled={submission.submitting} className="rounded-xl bg-gray-100 px-4 py-2 text-sm font-bold disabled:opacity-50">取消</button>
        <button type="submit" disabled={submission.submitting || !form.content.trim()} className="ios-btn-primary rounded-xl px-4 py-2 text-sm font-bold disabled:opacity-50">
          {submission.submitting ? '提交中…' : needsConfirm ? '确认只补录记录' : '标记已售'}
        </button>
      </div>
    </form>
  );
};

import React,{ useState } from 'react';
import { localDaySeconds,useCostBackfill } from '../saleCorrections';
import type { SaleFormProps } from './ManualSaleForm';

// CostBackfillForm 按售出时间范围批量修正成本；必须先预览，确认影响范围后才能提交。
export const CostBackfillForm: React.FC<SaleFormProps> = ({ card, onSaved, onCancel, onBusy }) => {
  // form 保存修正条件；日期为空表示不限。
  const [form, setForm] = useState({ from: '', to: '', includeCosted: false, unitCost: card.unit_cost ?? '0.00' });
  // backfill 管理预览与提交。
  const backfill = useCostBackfill(card.id, onBusy);
  // busy 表示有请求进行中。
  const busy = backfill.previewing || backfill.applying;
  // change 更新条件并丢弃旧预览。
  const change = (patch: Partial<typeof form>) => {
    backfill.reset();
    setForm(/* previous 是更新前的条件。 */ previous => ({ ...previous, ...patch }));
  };
  // preview 按当前条件请求预览，结束日期当天包含在内。
  const preview = (event: React.FormEvent) => {
    event.preventDefault();
    void backfill.runPreview({ soldFrom: localDaySeconds(form.from), soldBefore: localDaySeconds(form.to, 1), includeCosted: form.includeCosted, unitCost: form.unitCost.trim() });
  };
  // apply 提交预览并把结果交给弹窗。
  const apply = async () => {
    // updated 是修正条数；失败时为 null，错误留在表单内。
    const updated = await backfill.apply();
    if (updated !== null) onSaved(`已修正 ${updated} 条售出记录的成本`);
  };

  return (
    <form aria-label="批量修正成本" onSubmit={preview} className="space-y-3 rounded-xl border border-gray-100 p-4">
      <p className="text-sm text-gray-500">只处理关联订单为已发货或已完成的售出记录，会改变销售统计的总成本和毛利。不影响卡密组的成本单价和之后的发货。</p>
      <fieldset disabled={backfill.applying} className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-3">
          <label className="block text-sm font-bold text-gray-700">售出开始日期
            <input aria-label="售出开始日期" type="date" value={form.from} onChange={/* event 是开始日期事件。 */ event => change({ from: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 text-sm" />
          </label>
          <label className="block text-sm font-bold text-gray-700">售出结束日期
            <input aria-label="售出结束日期" type="date" value={form.to} onChange={/* event 是结束日期事件。 */ event => change({ to: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 text-sm" />
          </label>
          <label className="block text-sm font-bold text-gray-700">成本单价（元）
            <input aria-label="成本单价" inputMode="decimal" value={form.unitCost} onChange={/* event 是成本输入事件。 */ event => change({ unitCost: event.target.value })} className="ios-input mt-1 w-full rounded-xl px-3 py-2 text-sm" />
          </label>
        </div>
        <label className="flex items-center gap-2 text-sm text-gray-700">
          <input type="checkbox" checked={form.includeCosted} onChange={/* event 是勾选事件。 */ event => change({ includeCosted: event.target.checked })} />
          同时覆盖已有成本的记录（默认只处理成本为 0 的记录）
        </label>
      </fieldset>
      {backfill.error && <p role="alert" className="text-sm text-red-600">{backfill.error}</p>}
      {backfill.preview && (
        <p role="status" className="rounded-xl bg-amber-50 px-3 py-2 text-sm text-amber-700">
          {backfill.preview.records === 0
            ? '没有符合条件的售出记录。'
            : `将把 ${backfill.preview.records} 条记录（${backfill.preview.orders} 个订单）的成本设为 ¥${backfill.preview.unitCost}，成本合计由 ¥${backfill.preview.oldCost} 变为 ¥${backfill.preview.newCost}。`}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <button type="button" onClick={onCancel} disabled={backfill.applying} className="rounded-xl bg-gray-100 px-4 py-2 text-sm font-bold disabled:opacity-50">取消</button>
        <button type="submit" disabled={busy} className="rounded-xl bg-gray-100 px-4 py-2 text-sm font-bold disabled:opacity-50">{backfill.previewing ? '预览中…' : '预览'}</button>
        {backfill.preview !== null && backfill.preview.records > 0 && (
          <button type="button" onClick={/* 提交已预览的修正。 */ () => void apply()} disabled={busy} className="ios-btn-primary rounded-xl px-4 py-2 text-sm font-bold disabled:opacity-50">{backfill.applying ? '提交中…' : '确认修正'}</button>
        )}
      </div>
    </form>
  );
};

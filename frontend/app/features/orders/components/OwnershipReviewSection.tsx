import React,{ useState } from 'react';
import { formatLocalDateTime } from '../../../../dateTime';
import type { AccountDetail } from '../models';
import { useOrderOwnershipApproval } from '../ownershipApproval';

// OwnershipReviewSectionProps 描述归属复核区块需要的订单与账号信息。
export interface OwnershipReviewSectionProps {
  // orderId 是被查看的订单号；组件以它作为 key 挂载，切换订单会重新加载并丢弃旧请求。
  orderId: string;
  // currentCookieId 是订单当前归属账号，不能作为改挂目标。
  currentCookieId: string;
  // accounts 是当前用户的全部账号，用于选择真实卖家账号。
  accounts: AccountDetail[];
  // accountLabel 把账号标识转换为展示名称。
  accountLabel: (cookieId: string) => string;
}

// confirmText 是确认改挂前的二次确认说明，强调迁移时机和不会重复自动发货。
const confirmText = (label: string) =>
  `确认这笔订单属于账号“${label}”？\n\n` +
  '确认后不会立即迁移：需要在该账号执行一次“一键同步订单”，平台已售列表确认这笔订单属于它之后才会改挂。\n' +
  '订单已有的发货标记会保留，迁移后不会再自动发货；如需补发，请使用“立即发货”并再次确认。';

// OwnershipReviewSection 在订单详情中提供“改挂到真实卖家账号”的确认与撤销。只记录确认，不请求平台。
export const OwnershipReviewSection: React.FC<OwnershipReviewSectionProps> = ({ orderId, currentCookieId, accounts, accountLabel }) => {
  // state 是该订单的改挂确认状态。
  const state = useOrderOwnershipApproval(orderId);
  // candidates 是可作为改挂目标的其他账号。
  const candidates = accounts.filter(/* account 是当前用户的一个账号。 */ account => account.id !== currentCookieId);
  // target 是下拉框中选择的目标账号，属于瞬时表单状态。
  const [target, setTarget] = useState('');

  if (candidates.length === 0 && !state.approval) return null;

  // submitApprove 二次确认后提交改挂确认。
  const submitApprove = () => {
    if (!target || !window.confirm(confirmText(accountLabel(target)))) return;
    void state.approve(target);
  };

  return (
    <div className="space-y-3">
      <h4 className="text-lg font-bold text-gray-800">归属复核</h4>
      <p className="text-xs text-gray-500">订单被记到了错误的账号、同步时提示“订单归属待核验”时，可在这里确认它的真实卖家账号。</p>
      {state.loading && <p role="status" className="text-sm text-gray-500">加载中…</p>}
      {state.error && (
        <div role="alert" className="text-sm text-red-600">
          {state.error} <button type="button" className="underline" onClick={state.reload}>重新读取</button>
        </div>
      )}
      {!state.loading && state.approval && (
        <div className="rounded-xl bg-blue-50 p-3 text-sm text-blue-800">
          已确认改挂到 <span className="font-bold">{accountLabel(state.approval.targetCookieId)}</span>（{formatLocalDateTime(state.approval.approvedAtMs)}），
          在该账号执行“一键同步订单”后生效。
          <button type="button" disabled={state.busy} onClick={/* 点击撤销确认。 */ () => void state.revoke()}
            className="ml-2 font-bold underline disabled:opacity-50">撤销</button>
        </div>
      )}
      {!state.loading && !state.approval && (
        <div className="flex gap-2">
          <select aria-label="真实卖家账号" value={target} onChange={/* 选择目标账号。 */ event => setTarget(event.target.value)}
            className="min-w-0 flex-1 rounded-xl border border-gray-200 px-3 py-2 text-sm">
            <option value="">选择真实卖家账号</option>
            {candidates.map(/* account 是一个可选目标账号。 */ account => (
              <option key={account.id} value={account.id}>{accountLabel(account.id)}</option>
            ))}
          </select>
          <button type="button" disabled={!target || state.busy} onClick={submitApprove}
            className="shrink-0 rounded-xl bg-gray-900 px-4 py-2 text-sm font-bold text-white disabled:opacity-40">确认改挂到该账号</button>
        </div>
      )}
    </div>
  );
};

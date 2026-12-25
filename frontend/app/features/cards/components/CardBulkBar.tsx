import { Trash2,X } from 'lucide-react';
import React from 'react';
import type { CardBulkState } from '../cardBulkActions';

// buttonClass 是操作条普通按钮的统一样式。
const buttonClass = 'rounded-lg bg-white px-3 py-1.5 text-sm font-bold text-gray-700 shadow-sm transition-colors hover:bg-gray-100 disabled:opacity-50';

// CardBulkBarProps 描述批量操作条需要的多选状态。
export interface CardBulkBarProps {
  // bulk 是卡密组多选状态与批量动作。
  bulk: CardBulkState;
}

// CardBulkBar 在有选中项时展示批量启停与删除，并在操作结束后展示结果；两者都没有时不占位置。
export const CardBulkBar: React.FC<CardBulkBarProps> = ({ bulk }) => (
  <>
    {bulk.selectedIds.length > 0 && (
      <div role="toolbar" aria-label="卡密组批量操作" className="flex flex-wrap items-center gap-2 border-b border-blue-100 bg-blue-50 px-4 py-3">
        <span className="w-full text-sm font-bold text-blue-900 sm:mr-auto sm:w-auto">
          {bulk.busy ? '处理中…' : `已选 ${bulk.selectedIds.length} 组${bulk.hiddenCount > 0 ? `（其中 ${bulk.hiddenCount} 组被筛选隐藏）` : ''}`}
        </span>
        <button type="button" disabled={bulk.busy} onClick={/* 批量启用。 */ () => void bulk.setSelectedEnabled(true)} className={buttonClass}>启用</button>
        <button type="button" disabled={bulk.busy} onClick={/* 批量停用。 */ () => void bulk.setSelectedEnabled(false)} className={buttonClass}>停用</button>
        <button type="button" disabled={bulk.busy} onClick={/* 确认后批量删除。 */ () => void bulk.removeSelected()}
          className="inline-flex items-center gap-1.5 rounded-lg bg-red-500 px-3 py-1.5 text-sm font-bold text-white transition-colors hover:bg-red-600 disabled:opacity-50">
          <Trash2 className="h-4 w-4" />删除
        </button>
        <button type="button" disabled={bulk.busy} onClick={bulk.clear} className="px-2 py-1.5 text-sm font-bold text-gray-500 hover:text-gray-700 disabled:opacity-50">取消选择</button>
      </div>
    )}
    {bulk.notice && (
      <div role="status" className={`flex items-start justify-between gap-3 border-b px-4 py-3 text-sm ${bulk.notice.tone === 'ok' ? 'border-green-100 bg-green-50 text-green-700' : 'border-amber-200 bg-amber-50 text-amber-800'}`}>
        <span className="min-w-0 break-words">{bulk.notice.text}</span>
        <button type="button" aria-label="关闭批量操作结果" onClick={bulk.dismissNotice} className="shrink-0 rounded p-0.5 hover:opacity-70"><X className="h-4 w-4" /></button>
      </div>
    )}
  </>
);

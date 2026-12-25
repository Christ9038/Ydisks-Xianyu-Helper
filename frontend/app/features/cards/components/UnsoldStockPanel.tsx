import { ClipboardPaste,Download,Search,Trash2 } from 'lucide-react';
import React,{ useState } from 'react';
import { SelectAllCheckbox } from '../../../../shared/selection/SelectAllCheckbox';
import type { CardExportResult } from '../saleRecords';
import type { PasteMatch,UnsoldSelectionState } from '../unsoldSelection';

// unsoldPreviewLimit 限制未售页签一次渲染的行数，避免超大库存拖慢页面；完整内容通过搜索或导出获取。
const unsoldPreviewLimit = 200;

// UnsoldStockPanelProps 描述未售页签需要的多选状态、导出状态与补录入口。
export interface UnsoldStockPanelProps {
  // selection 是未售卡密的搜索、多选与删除状态。
  selection: UnsoldSelectionState;
  // exporter 是导出请求状态。
  exporter: CardExportResult;
  // onMarkSold 以指定卡密打开“标记已售”表单。
  onMarkSold: (content: string) => void;
}

// UnsoldStockPanel 展示未售卡密，支持搜索、粘贴匹配、跨预览范围全选与批量删除。
export const UnsoldStockPanel: React.FC<UnsoldStockPanelProps> = ({ selection, exporter, onMarkSold }) => {
  // pasting 表示粘贴输入框已展开。
  const [pasting, setPasting] = useState(false);
  // pasted 是粘贴框中的卡密，匹配后立即清空。
  const [pasted, setPasted] = useState('');
  // match 是最近一次粘贴匹配结果；null 表示尚未匹配。
  const [match, setMatch] = useState<PasteMatch | null>(null);
  // selectedCount 是已选条数。
  const selectedCount = selection.selected.size;
  // applyPaste 按粘贴内容勾选；全部未命中时保留输入便于修改。
  const applyPaste = () => {
    // result 是本次匹配结果。
    const result = selection.selectPasted(pasted);
    setMatch(result);
    if (result.keys.length > 0) { setPasted(''); setPasting(false); }
  };

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-gray-500">当前库存 {selection.total} 条，发货时按顺序取用。</p>
        <button onClick={/* 点击导出未售 TXT。 */ () => void exporter.runExport('unsold')} disabled={exporter.exporting !== null || selection.total === 0}
          className="px-4 py-2 rounded-xl bg-gray-100 hover:bg-gray-200 font-bold text-sm flex items-center gap-2 disabled:opacity-50">
          <Download className="w-4 h-4" />{exporter.exporting === 'unsold' ? '导出中…' : '导出未售 TXT'}
        </button>
      </div>
      {selection.error && <p role="alert" className="rounded-xl bg-red-50 px-3 py-2 text-sm text-red-700">{selection.error}。部分卡密可能已删除，请按刷新后的库存重新选择。</p>}
      {selection.total === 0 ? (
        <p className="py-8 text-center text-gray-400">暂无未售卡密</p>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[12rem] flex-1">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" />
              <input type="search" aria-label="搜索未售卡密" placeholder="搜索卡密内容" value={selection.search} onChange={/* event 是搜索输入事件。 */ event => selection.setSearch(event.target.value)}
                className="ios-input w-full rounded-xl py-2 pl-9 pr-3 text-sm" />
            </div>
            <button type="button" aria-expanded={pasting} onClick={/* 展开或收起粘贴框。 */ () => { setMatch(null); setPasting(/* open 是当前展开状态。 */ open => !open); }}
              className="flex items-center gap-1.5 rounded-xl bg-gray-100 px-3 py-2 text-sm font-bold text-gray-700 hover:bg-gray-200"><ClipboardPaste className="h-4 w-4" />粘贴选中</button>
          </div>
          {pasting && (
            <div className="space-y-2 rounded-xl border border-gray-200 bg-gray-50 p-3">
              <textarea aria-label="粘贴要选中的卡密" value={pasted} onChange={/* event 是粘贴框输入事件。 */ event => setPasted(event.target.value)} placeholder="粘贴导错的那批卡密，每行一条"
                className="ios-input h-28 w-full resize-y rounded-xl px-3 py-2 font-mono text-xs" />
              <div className="flex items-center justify-between gap-3">
                <p className="text-xs text-gray-500">导入时因已在库存而跳过的卡密也会被选中，删除前请核对。</p>
                <button type="button" disabled={!pasted.trim()} onClick={applyPaste} className="ios-btn-primary shrink-0 rounded-lg px-3 py-1.5 text-sm font-bold disabled:opacity-50">匹配并选中</button>
              </div>
            </div>
          )}
          {match && (match.keys.length === 0 || selection.onlySelected) && <p role="status" className="text-xs text-gray-600">粘贴内容匹配到 {match.keys.length} 条{match.missing > 0 ? `，${match.missing} 条不在未售库存` : ''}。</p>}
          <div className="flex min-h-9 flex-wrap items-center gap-x-4 gap-y-2">
            <SelectAllCheckbox label={`全选当前结果（${selection.visibleRows.length} 条）`} state={selection.allState} disabled={selection.visibleRows.length === 0} onToggle={selection.toggleAll} />
            {selectedCount > 0 && (
              <>
                <label className="inline-flex cursor-pointer items-center gap-2 text-sm text-gray-600">
                  <input type="checkbox" checked={selection.onlySelected} onChange={/* event 是只看已选的切换事件。 */ event => selection.setOnlySelected(event.target.checked)} />只看已选
                </label>
                {selection.hiddenCount > 0 && <span className="text-xs text-amber-700">另有 {selection.hiddenCount} 条已选不在当前结果中</span>}
                <div className="ml-auto flex items-center gap-2">
                  <button type="button" onClick={selection.clear} className="px-2 py-1.5 text-sm font-bold text-gray-500 hover:text-gray-700">取消选择</button>
                  <button type="button" onClick={/* 确认后删除所选卡密。 */ () => void selection.removeSelected()}
                    className="flex items-center gap-1.5 rounded-lg bg-red-500 px-3 py-1.5 text-sm font-bold text-white hover:bg-red-600 disabled:opacity-50"><Trash2 className="h-4 w-4" />删除所选 {selectedCount} 条</button>
                </div>
              </>
            )}
          </div>
          {selection.visibleRows.length === 0 ? <p className="py-8 text-center text-gray-400">没有匹配的未售卡密</p> : (
            <ul className="max-h-80 overflow-y-auto rounded-xl border border-gray-100 divide-y divide-gray-50">
              {selection.visibleRows.slice(0, unsoldPreviewLimit).map(/* row 是一条未售卡密。 */ row => (
                <li key={row.key} className={`flex items-center justify-between gap-3 px-3 py-2 ${selection.selected.has(row.key) ? 'bg-blue-50' : ''}`}>
                  <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-3">
                    <input type="checkbox" className="shrink-0" checked={selection.selected.has(row.key)} onChange={/* 切换该行选择。 */ () => selection.toggle(row.key)} />
                    <span className="min-w-0 break-all font-mono text-xs">{row.content}</span>
                  </label>
                  <button type="button" onClick={/* 以该行卡密打开补录表单。 */ () => onMarkSold(row.content)} aria-label={`标记已售 ${row.content}`}
                    className="shrink-0 rounded-lg bg-gray-100 px-2 py-1 text-xs font-bold text-gray-600 hover:bg-gray-200">标记已售</button>
                </li>
              ))}
              {selection.visibleRows.length > unsoldPreviewLimit && (
                <li className="px-3 py-2 text-xs text-gray-400">仅预览前 {unsoldPreviewLimit} 条；“全选当前结果”包含未显示的卡密，完整内容请导出。</li>
              )}
            </ul>
          )}
        </>
      )}
    </div>
  );
};

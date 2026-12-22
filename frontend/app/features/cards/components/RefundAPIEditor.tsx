import { ChevronDown, ChevronUp, Eye, EyeOff, RotateCcw } from 'lucide-react';
import React from 'react';
import type { RefundDraft } from '../refundDraft';

/** 退款 API 编辑器的输入。 */
export interface RefundAPIEditorProps {
  /** 当前退款草稿。 */ value: RefundDraft;
  /** 草稿变化回调。 */ onChange: (value: RefundDraft) => void;
}

/** 编辑 API 卡的退款回调：买家发起退款时请求用户服务器，服务器返回是否可以退款及可选的回复买家文案。 */
export const RefundAPIEditor: React.FC<RefundAPIEditorProps> = ({ value, onChange }) => {
  // open/setOpen 表示高级模板区域是否展开；默认收起，避免打开编辑器时直接露出鉴权信息。
  const [open, setOpen] = React.useState(false);
  // revealHeaders/setRevealHeaders 表示是否明文显示请求头；请求头常含 Token，已有内容时默认遮挡，用户输入时自动显示。
  const [revealHeaders, setRevealHeaders] = React.useState(false);
  // headersVisible 表示请求头输入框当前是否可见：没有内容或用户主动显示时可见。
  const headersVisible = revealHeaders || !value.headers.trim();
  /** update 合并单个字段到草稿。 */
  const update = <K extends keyof RefundDraft>(field: K, fieldValue: RefundDraft[K]): void => onChange({ ...value, [field]: fieldValue });
  return (
    <div className="mt-4 rounded-xl border border-amber-200 bg-amber-50/40 p-4">
      <div className="flex items-center justify-between gap-3">
        <h3 className="flex items-center gap-2 font-bold text-gray-900"><RotateCcw className="h-4 w-4 text-amber-600" />退款 API（可选）</h3>
        <label className="flex items-center gap-2 text-sm font-bold text-gray-700">
          <input type="checkbox" checked={value.enabled} onChange={/* 切换是否启用退款回调。 */ event => update('enabled', event.target.checked)} className="h-4 w-4" />启用
        </label>
      </div>
      <p className="mt-1 text-xs leading-5 text-gray-500">
        买家在聊天中发起退款时，系统会带上订单号、卡密组和已发卡密请求这个地址。接口返回 <code>true</code>/<code>false</code>，或
        <code>{'{"refundable": true, "message": "回复买家的话"}'}</code>；有 message 时会自动回复买家。超时、出错或格式不符只显示“无法判断”。
      </p>
      <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-[120px_1fr_110px]">
        <select aria-label="退款请求方法" value={value.method} onChange={/* 修改请求方法。 */ event => update('method', event.target.value === 'GET' ? 'GET' : 'POST')} className="ios-input rounded-xl px-3 py-2 text-sm">
          <option value="POST">POST</option>
          <option value="GET">GET</option>
        </select>
        <input aria-label="退款接口地址" value={value.url} onChange={/* 修改退款接口地址。 */ event => update('url', event.target.value)} placeholder="https://your-server.example/refund-check" className="ios-input rounded-xl px-3 py-2 font-mono text-sm" />
        <input aria-label="退款超时秒数" type="number" min={1} max={60} value={value.timeout} onChange={/* 修改超时秒数。 */ event => update('timeout', Number(event.target.value) || 10)} className="ios-input rounded-xl px-3 py-2 text-sm" />
      </div>
      <button type="button" onClick={/* 展开或收起高级模板。 */ () => setOpen(/* current 是切换前的展开状态。 */ current => !current)} className="mt-3 inline-flex items-center gap-1 text-xs font-bold text-amber-700">
        {open ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}请求头、参数与正文模板
      </button>
      {open && <div className="mt-2 space-y-2">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs font-bold text-gray-600">请求头 JSON</span>
          {value.headers.trim() && <button type="button" onClick={/* 切换请求头明文显示。 */ () => setRevealHeaders(/* current 是切换前的显示状态。 */ current => !current)} className="inline-flex items-center gap-1 text-xs font-bold text-amber-700">
            {revealHeaders ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}{revealHeaders ? '隐藏请求头' : '显示请求头'}
          </button>}
        </div>
        {headersVisible
          ? <textarea aria-label="退款请求头 JSON" value={value.headers} onChange={/* 修改请求头模板；输入期间保持明文，避免输入框中途隐藏。 */ event => { setRevealHeaders(true); update('headers', event.target.value); }} placeholder='{"Authorization": "Bearer ..."}' className="h-16 w-full resize-y rounded-xl ios-input px-3 py-2 font-mono text-xs" />
          : <div className="rounded-xl border border-dashed border-amber-200 bg-white px-3 py-2 text-xs text-gray-500">已填写请求头，内容已隐藏，点击“显示请求头”查看或修改。</div>}
        <textarea aria-label="退款查询参数 JSON" value={value.params} onChange={/* 修改查询参数模板。 */ event => update('params', event.target.value)} placeholder='{"order_id": "{order_id}"}' className="h-16 w-full resize-y rounded-xl ios-input px-3 py-2 font-mono text-xs" />
        {value.method === 'POST' && <>
          <input aria-label="退款正文类型" value={value.contentType} onChange={/* 修改正文编码类型。 */ event => update('contentType', event.target.value)} className="w-full ios-input rounded-xl px-3 py-2 font-mono text-xs" />
          <textarea aria-label="退款正文 JSON" value={value.body} onChange={/* 修改正文模板。 */ event => update('body', event.target.value)} placeholder='{"order_id": "{order_id}", "cards": "{delivered_content}"}' className="h-20 w-full resize-y rounded-xl ios-input px-3 py-2 font-mono text-xs" />
        </>}
        <p className="text-[11px] leading-5 text-gray-500">可用占位符与发货相同，另有 {'{card_id}'} 和 {'{delivered_content}'}（本单已发卡密，多条换行分隔）。参数和正文都留空时，会发送包含 order_id 等字段的默认 JSON。</p>
      </div>}
    </div>
  );
};

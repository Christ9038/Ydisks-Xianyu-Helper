import { createPortal } from 'react-dom';
import type { useProductClone } from '../useProductClone';

/** ProductCloneDialog 只展示克隆确认表单，草稿和请求生命周期由所属 Hook 独占。 */
export const ProductCloneDialog = ({ clone }: { /** clone 是独占草稿和提交状态的控制器。 */ clone: ReturnType<typeof useProductClone> }) => {
  if (!clone.target) return null;
  return createPortal(<div className="modal-overlay-centered">
    <form role="dialog" aria-modal="true" aria-labelledby="product-clone-title" className="modal-container max-w-lg" onSubmit={/* event 是确认表单提交，只创建本地模板。 */ event => { event.preventDefault(); void clone.submit(); }}>
      <div className="modal-header"><h3 id="product-clone-title" className="text-lg font-extrabold">存为资源库模板</h3></div>
      <div className="modal-body space-y-3">
        <p className="truncate text-sm text-gray-500">{clone.target.item_title}</p>
        <label className="block text-sm font-bold">模板名称<input autoFocus aria-label="模板名称" maxLength={100} required value={clone.name} disabled={clone.busy} onChange={/* event 更新资源库备注草稿，不改变源商品标题。 */ event => clone.setName(event.target.value)} className="ios-input mt-2 w-full rounded-xl px-4 py-3" /></label>
        <p className="text-xs text-gray-400">仅保存到本地资源库，不会发布或修改原商品。</p>
        {clone.error && <p role="alert" className="text-sm text-red-600">{clone.error}</p>}
      </div>
      <div className="modal-footer flex justify-end gap-3">
        <button type="button" onClick={clone.close} className="rounded-xl px-4 py-2">取消</button>
        <button type="submit" disabled={clone.busy || !clone.name.trim()} className="ios-btn-primary rounded-xl px-4 py-2 disabled:opacity-50">{clone.busy ? '保存中…' : '保存模板'}</button>
      </div>
    </form>
  </div>, document.body);
};

import { useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import type { useProductClone } from '../useProductClone';

/** ProductCloneDialog 只展示克隆确认表单，草稿和请求生命周期由所属 Hook 独占。 */
export const ProductCloneDialog = ({ clone }: { /** clone 是独占草稿和提交状态的控制器。 */ clone: ReturnType<typeof useProductClone> }) => {
  /** formRef 指向对话框表单，用于 Tab 键在对话框内循环。 */
  const formRef = useRef<HTMLFormElement>(null);
  /** isOpen 表示对话框是否展示。 */
  const isOpen = clone.target !== null;
  /** triggerRef 保存打开前持有焦点的元素；必须在 autoFocus 抢走焦点之前的渲染阶段记录。 */
  const triggerRef = useRef<HTMLElement | null>(null);
  if (isOpen && triggerRef.current === null) triggerRef.current = document.activeElement as HTMLElement | null;
  useEffect(/* 对话框关闭后把焦点还给触发元素，键盘用户不会丢失位置。 */ () => {
    if (isOpen) return;
    /** trigger 是待恢复焦点的元素，取出后清空以便下次打开重新记录。 */
    const trigger = triggerRef.current;
    triggerRef.current = null;
    trigger?.focus?.();
  }, [isOpen]);
  /** busy 与 close 取自控制器；键盘监听依赖它们以便提交中禁止 Esc 关闭。 */
  const { busy, close } = clone;
  useEffect(/* 对话框打开期间在 document 上处理 Esc 关闭与 Tab 焦点循环，焦点落在标题等不可聚焦区域时同样有效。 */ () => {
    if (!isOpen) return undefined;
    /** handleKeyDown 处理 Esc 关闭（提交中不可关闭）和 Tab 焦点循环。 */
    const handleKeyDown = (event /* event 是文档级键盘事件，用于 Esc 关闭和 Tab 焦点循环。 */: KeyboardEvent): void => {
      // 输入法组词期间的按键（含取消候选词的 Esc）属于输入法，不能关闭对话框丢失草稿；229 兼容不上报 isComposing 的浏览器。
      if (event.isComposing || event.keyCode === 229) return;
      if (event.key === 'Escape' && !busy) {
        event.stopPropagation();
        close();
        return;
      }
      if (event.key !== 'Tab' || !formRef.current) return;
      /** focusable 是对话框内当前可聚焦的控件，按文档顺序排列。 */
      const focusable = Array.from(formRef.current.querySelectorAll<HTMLElement>('input, button')).filter(/* control 排除被禁用的控件。 */ control => !(control as HTMLInputElement).disabled);
      if (focusable.length === 0) return;
      /** first 是焦点循环的起点。 */
      const first = focusable[0];
      /** last 是对话框内最后一个可聚焦控件。 */
      const last = focusable[focusable.length - 1];
      /** active 是当前持有焦点的元素；落在对话框外（如点击标题后落到 body）时把焦点拉回对话框内。 */
      const active = document.activeElement;
      if (!formRef.current.contains(active)) { event.preventDefault(); (event.shiftKey ? last : first).focus(); }
      else if (event.shiftKey && active === first) { event.preventDefault(); last.focus(); }
      else if (!event.shiftKey && active === last) { event.preventDefault(); first.focus(); }
    };
    document.addEventListener('keydown', handleKeyDown);
    return /* 对话框关闭或依赖变化时移除文档级键盘监听，避免泄漏。 */ () => document.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, busy, close]);
  if (!clone.target) return null;
  return createPortal(<div className="modal-overlay-centered" onMouseDown={/* event 仅在点击遮罩本身且未提交时关闭。 */ event => { if (event.target === event.currentTarget && !clone.busy) clone.close(); }}>
    <form ref={formRef} role="dialog" aria-modal="true" aria-labelledby="product-clone-title" className="modal-container max-w-lg" onSubmit={/* event 是确认表单提交，只创建本地模板。 */ event => { event.preventDefault(); void clone.submit(); }}>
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

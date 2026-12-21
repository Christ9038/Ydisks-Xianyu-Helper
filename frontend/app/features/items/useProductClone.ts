import { useEffect, useRef, useState } from 'react';
import { cloneProductTemplate, itemErrorMessage, type Item } from './api';

/** useProductClone 独占克隆草稿、提交及结果状态；关闭、切换商品或卸载时取消旧请求，迟到响应不得覆盖新草稿。 */
export const useProductClone = () => {
  /** target、setTarget 保存本次待克隆源商品，和商品列表筛选状态独立。 */
  const [target, setTarget] = useState<Item | null>(null);
  /** name、setName 保存资源库备注草稿，不写回源商品。 */
  const [name, setName] = useState('');
  /** busy、setBusy 防止同一次确认重复提交。 */
  const [busy, setBusy] = useState(false);
  /** error、setError 只展示当前草稿的提交错误。 */
  const [error, setError] = useState('');
  /** createdId、setCreatedId 标识最近成功创建的本地模板，仅用于成功反馈。 */
  const [createdId, setCreatedId] = useState<number | null>(null);
  /** generation 隔离关闭和商品切换后的旧响应。 */
  const generation = useRef(0);
  /** controller 持有本 Hook 唯一正在提交的请求，卸载时释放。 */
  const controller = useRef<AbortController | null>(null);
  useEffect(/* 卸载时取消克隆请求，不保留页面外的状态写入。 */ () => /* cleanup 中止当前网络生命周期。 */ () => controller.current?.abort(), []);

  /** close 关闭确认框，丢弃草稿并取消旧请求；迟到结果由 generation 拦截。 */
  const close = (): void => {
    generation.current++;
    controller.current?.abort();
    controller.current = null;
    setTarget(null);
    setName('');
    setError('');
    setBusy(false);
  };
  /** open 用 item 初始化独立模板名称，切换源商品时先取消上一请求。 */
  const open = (item: Item): void => {
    close();
    setTarget(item);
    setName(Array.from(item.item_title || item.item_id).slice(0, 100).join(''));
    setCreatedId(null);
  };
  /** submit 由用户确认触发；成功后关闭草稿并保留模板 ID，失败时允许原草稿再次手动提交。 */
  const submit = async (): Promise<void> => {
    if (!target || (controller.current && !controller.current.signal.aborted) || !name.trim()) return;
    /** sequence、request 固定本次提交的版本和取消控制器，不跟随后续目标切换。 */
    const sequence = ++generation.current;
    /** request 是本次提交独占的取消控制器。 */
    const request = new AbortController();
    controller.current = request;
    setBusy(true);
    setError('');
    try {
      /** created 只包含新模板身份；实际源账号始终来自 target，不取当前列表筛选账号。 */
      const created = await cloneProductTemplate(target.cookie_id, target.item_id, name.trim(), { signal: request.signal });
      if (sequence !== generation.current || request.signal.aborted) return;
      setCreatedId(created.id);
      close();
    } catch (/* cloneError 是当前提交的受控错误，取消和旧响应不显示。 */ cloneError) {
      if (sequence === generation.current && !request.signal.aborted) setError(itemErrorMessage(cloneError, '创建商品模板失败'));
    } finally {
      if (sequence === generation.current) {
        controller.current = null;
        if (!request.signal.aborted) setBusy(false);
      }
    }
  };
  /** dismissCreated 由用户关闭成功提示，只清除反馈，不影响已创建的模板。 */
  const dismissCreated = (): void => setCreatedId(null);
  return { target, name, setName, busy, error, createdId, open, close, submit, dismissCreated };
};

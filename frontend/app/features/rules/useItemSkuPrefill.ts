import { useCallback,useEffect,useRef,useState,type Dispatch,type SetStateAction } from 'react';
import { getItemSkuSpecs } from './api';
import { SkuReadBlockedError,type ItemSkuSpec,type ItemSkuSpecs } from './models';
import { isDeliveryTrigger,mergeSkuVariants,ruleItemKey } from './skuPrefill';
import type { ShippingRule } from './types';

/** SkuPrefillStatus 是商品规格读取的阶段。 */
export type SkuPrefillStatus = 'idle' | 'loading' | 'ready' | 'failed';

/** SkuPrefillState 是规则编辑器可见的规格读取状态，只对应当前草稿绑定的商品。 */
export interface SkuPrefillState {
  /** status 是当前读取阶段。 */
  status: SkuPrefillStatus;
  /** skus 是闲鱼返回的规格组合，读取完成前为空。 */
  skus: ItemSkuSpec[];
  /** message 是读取失败的用户可见原因。 */
  message: string;
}

/** ItemSkuPrefill 是规格预制状态与唯一的读取动作。 */
export interface ItemSkuPrefill extends SkuPrefillState {
  /** load 读取指定商品的规格并补齐草稿；force 为真时跳过本次弹窗内的缓存并立即读取，否则等待选择稳定后才请求。 */
  load: (cookieId: string, itemId: string, force?: boolean) => void;
}

/** AUTO_LOAD_DELAY_MS 是自动读取前等待选择稳定的毫秒数；快速翻过的商品不会发出请求，也就不占用账号级节流时隙。 */
export const AUTO_LOAD_DELAY_MS = 500;

/** idleState 是没有读取过当前商品时的状态。 */
const idleState: SkuPrefillState = { status: 'idle', skus: [], message: '' };

/**
 * useItemSkuPrefill 管理规则编辑器的商品规格读取。每次 load 最多一次平台请求，失败不重试；
 * targetKey 是当前草稿绑定的商品键，弹窗关闭时为空串。目标变化或卸载会取消在途请求，
 * 账号遇到安全验证或登录失效后，自动读取停止，直到用户点击按钮读取成功。
 * 迟到的响应既不更新状态，也不写入其他商品的草稿。
 */
export const useItemSkuPrefill = (targetKey: string, setRule: Dispatch<SetStateAction<Partial<ShippingRule> | null>>): ItemSkuPrefill => {
  // [state, setState] 保存最近一次读取的状态及其所属商品键。
  const [state, setState] = useState<SkuPrefillState & { /** key 是状态所属的商品键。 */ key: string }>({ ...idleState, key: '' });
  // request 保存在途请求的商品键和取消控制器，没有在途请求时为空。
  const request = useRef<{ /** key 是请求的商品键。 */ key: string; /** controller 取消该请求。 */ controller: AbortController } | null>(null);
  // cache 保存本次弹窗内已读取的规格，关闭弹窗即清空。
  const cache = useRef(new Map<string, ItemSkuSpecs>());

  // blockedAccounts 保存停止自动读取的账号及原因；关闭弹窗不清除，避免重新打开后继续请求。
  const blockedAccounts = useRef(new Map<string, string>());

  useEffect(/* 目标商品变化时取消旧商品的请求；弹窗关闭时同时清空缓存。 */ () => {
    if (request.current && request.current.key !== targetKey) {
      request.current.controller.abort();
      request.current = null;
    }
    if (!targetKey) {
      cache.current.clear();
      setState({ ...idleState, key: '' });
    }
  }, [targetKey]);

  useEffect(/* 卸载时取消在途请求。 */ () => /* 释放网络请求。 */ () => {
    request.current?.controller.abort();
    request.current = null;
  }, []);

  // load 由选中商品或点击按钮触发。
  const load = useCallback(/* loadCallback 读取规格并合并到草稿。 */ (cookieId: string, itemId: string, force = false) => {
    // key 是本次读取的商品键。
    const key = ruleItemKey({ cookie_id: cookieId, item_id: itemId });
    if (!key) return;
    request.current?.controller.abort();
    request.current = null;
    // apply 写入读取结果，并只在草稿仍绑定同一商品且仍是发货类规则时补齐规格行。
    const apply = (result: ItemSkuSpecs) => {
      if (!result.multiSpec) {
        setState({ key, status: 'failed', skus: [], message: '闲鱼显示该商品没有多规格，请先在商品管理中同步商品' });
        return;
      }
      setState({ key, status: 'ready', skus: result.skus, message: '' });
      setRule(/* current 是最新草稿，保留读取期间的用户编辑。 */ current => {
        if (!current || ruleItemKey(current) !== key || !isDeliveryTrigger(current.trigger_type || 'order_paid')) return current;
        // variants 是补齐后的发货行。
        const variants = mergeSkuVariants(current.variants || [], result.skus);
        return { ...current, variants, card_group_id: variants[0]?.card_id || 0 };
      });
    };
    // cached 是本次弹窗内已读取的结果。
    const cached = cache.current.get(key);
    if (cached && !force) {
      apply(cached);
      return;
    }
    // blockedMessage 是该账号停止自动读取的原因；用户主动点击时仍可读取一次。
    const blockedMessage = blockedAccounts.current.get(cookieId);
    if (blockedMessage && !force) {
      setState({ key, status: 'failed', skus: [], message: blockedMessage });
      return;
    }
    // controller 取消本次读取，同时作为判断响应是否迟到的代次标识。
    const controller = new AbortController();
    request.current = { key, controller };
    // 重新读取同一商品时保留已有规格，读取期间和失败后下拉选择仍可用。
    setState(/* previous 是上一次读取状态。 */ previous => ({ key, status: 'loading', skus: previous.key === key ? previous.skus : [], message: '' }));
    // selectionStable 在选择稳定后完成；等待期间被取消时清除计时器并拒绝，不会发出请求。
    const selectionStable = force ? Promise.resolve() : new Promise<void>(/* resolve、reject 分别表示可以读取和已取消。 */ (resolve, reject) => {
      // timer 是一次性等待计时器。
      const timer = setTimeout(resolve, AUTO_LOAD_DELAY_MS);
      controller.signal.addEventListener('abort', /* 取消等待。 */ () => { clearTimeout(timer); reject(new Error('读取已取消')); }, { once: true });
    });
    void selectionStable
      .then(/* 发出唯一一次读取请求；等待刚结束就被取消时不再请求。 */ () => {
        controller.signal.throwIfAborted();
        return getItemSkuSpecs(cookieId, itemId, { signal: controller.signal });
      })
      .then(/* result 是平台返回的商品规格。 */ result => {
        if (controller.signal.aborted) return;
        blockedAccounts.current.delete(cookieId);
        cache.current.set(key, result);
        apply(result);
      })
      .catch(/* error 是读取失败原因；主动取消不提示。 */ (error: unknown) => {
        if (controller.signal.aborted) return;
        // reason 是平台或网络返回的失败原因。
        const reason = error instanceof Error && error.message ? error.message : '读取商品规格失败，请稍后重试';
        // blocked 表示失败影响整个账号，需要停止自动读取。
        const blocked = error instanceof SkuReadBlockedError;
        // message 是用户可见说明。
        const message = blocked ? `${reason}。已停止自动读取该账号的商品规格，处理后请点击“从闲鱼读取规格”` : reason;
        if (blocked) blockedAccounts.current.set(cookieId, message);
        setState(/* previous 是读取前的状态。 */ previous => ({ key, status: 'failed', skus: previous.key === key ? previous.skus : [], message }));
      })
      .finally(/* 只清理本次请求的登记。 */ () => {
        if (request.current?.controller === controller) request.current = null;
      });
  }, [setRule]);

  // visible 只暴露属于当前商品的状态，切换商品的瞬间不会显示旧规格。
  const visible = targetKey && state.key === targetKey ? state : idleState;
  return { status: visible.status, skus: visible.skus, message: visible.message, load };
};

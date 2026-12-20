import { useCallback,useEffect,useRef,useState } from 'react';
import { getItemGroups,itemErrorMessage } from './api';
import type { ItemGroupSummary } from './models';

/**
 * useItemGroups 持有商品页的分组列表。每次本地写入或重新读取都推进版本号，
 * 读取期间版本已变化的响应会被丢弃，避免旧数据覆盖刚完成的改组。
 */
export const useItemGroups = () => {
  // groups 是当前展示的分组列表。
  const [groups, setGroups] = useState<ItemGroupSummary[]>([]);
  // error 是分组读取失败提示，非空时分组列可能不准确。
  const [error, setError] = useState('');
  // version 在每次写入或发起读取时递增，用于识别过期响应。
  const version = useRef(0);

  // updateGroups 应用服务端已确认的本地变更，并使在途读取过期。
  const updateGroups = useCallback(/* 写入本地变更。 */ (next: React.SetStateAction<ItemGroupSummary[]>) => {
    version.current += 1;
    setGroups(next);
  }, []);

  // refreshGroups 重新读取分组；响应过期时重读，最多三次，只读本地数据。失败时抛出且不改展示。
  const refreshGroups = useCallback(/* 读取最新分组。 */ async (signal?: AbortSignal): Promise<void> => {
    for (let /* attempt 是当前读取次数。 */ attempt = 0; attempt < 3; attempt += 1) {
      // requested 是本次读取对应的版本号。
      const requested = ++version.current;
      // latest 是服务端返回的分组列表。
      const latest = await getItemGroups({ signal });
      if (signal?.aborted) return;
      if (requested !== version.current) continue;
      setGroups(latest);
      setError('');
      return;
    }
  }, []);

  useEffect(/* 首屏读取商品分组，卸载时取消在途请求。 */ () => {
    // controller 取消组件卸载前仍在执行的分组读取。
    const controller = new AbortController();
    void refreshGroups(controller.signal).catch(/* failure 是分组读取失败原因；只提示不阻断商品列表。 */ failure => {
      if (!controller.signal.aborted) setError(itemErrorMessage(failure, '读取商品分组失败，分组列可能不准确'));
    });
    return /* 清理时取消未完成的分组读取。 */ () => controller.abort();
  }, [refreshGroups]);

  return { groups, error, updateGroups, refreshGroups };
};

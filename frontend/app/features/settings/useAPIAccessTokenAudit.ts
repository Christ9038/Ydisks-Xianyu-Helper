import { useCallback, useEffect, useRef, useState } from 'react';
import { listAPIAccessTokenAudit, type APIAccessTokenAuditEntry } from './api';

// useAPIAccessTokenAudit 管理“当前展开令牌”的写请求审计：切换或收起时取消旧请求，晚到响应不覆盖新状态。
export const useAPIAccessTokenAudit = () => {
  // openId 是当前展开审计的令牌标识；空串表示全部收起。
  const [openId, setOpenId] = useState('');
  // entries 保存当前展开令牌的审计记录。
  const [entries, setEntries] = useState<APIAccessTokenAuditEntry[]>([]);
  // loading 表示当前展开令牌的读取尚未返回。
  const [loading, setLoading] = useState(false);
  // error 是当前展开令牌的读取错误提示。
  const [error, setError] = useState('');
  // controller 持有在途请求的取消器，切换、收起和卸载时中止。
  const controller = useRef<AbortController | null>(null);

  // toggle 展开指定令牌并读取审计；再次点击同一令牌则收起。
  const toggle = useCallback(/* switchAuditTarget 切换审计目标。 */ async (tokenId: string) => {
    controller.current?.abort();
    setEntries([]);
    setError('');
    if (tokenId === openId) {
      setOpenId('');
      setLoading(false);
      return;
    }
    // current 是本次读取专属的取消器，同时用于判断结果是否过期。
    const current = new AbortController();
    controller.current = current;
    setOpenId(tokenId);
    setLoading(true);
    try {
      // response 是按时间倒序的审计记录。
      const response = await listAPIAccessTokenAudit(tokenId, current.signal);
      if (!current.signal.aborted) setEntries(response.data);
    } catch {
      if (!current.signal.aborted) setError('读取操作记录失败，请稍后重试。');
    } finally {
      if (!current.signal.aborted) setLoading(false);
    }
  }, [openId]);

  // 页面卸载时中止在途读取。
  useEffect(/* registerAbortOnUnmount 登记卸载清理。 */ () => /* abortPendingAudit 中止在途请求。 */ () => controller.current?.abort(), []);

  return { openId, entries, loading, error, toggle };
};

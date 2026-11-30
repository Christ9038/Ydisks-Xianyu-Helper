import { useCallback, useEffect, useRef, useState } from 'react';
import { getNetworkAccess, updateNetworkAccess, type NetworkAccessState } from './api';

// useNetworkAccess 管理局域网访问开关：挂载时读取，切换时立即保存；卸载或发起新请求时取消旧请求。
export const useNetworkAccess = () => {
  // state 是服务端返回的开关状态；读取成功前为 null，界面不展示开关。
  const [state, setState] = useState<NetworkAccessState | null>(null);
  // saving 表示保存请求尚未返回。
  const [saving, setSaving] = useState(false);
  // error 是最近一次保存失败的提示。
  const [error, setError] = useState('');
  // controller 持有在途请求的取消器。
  const controller = useRef<AbortController | null>(null);

  useEffect(/* loadNetworkAccess 读取一次当前状态。 */ () => {
    // current 是本次读取专属的取消器。
    const current = new AbortController();
    controller.current = current;
    void getNetworkAccess({ signal: current.signal }).then(
      /* applyState 只接收未过期的读取结果。 */ next => { if (!current.signal.aborted) setState(next); },
      // 读取失败时无法确认部署方式，保持隐藏，避免在不支持的部署上露出开关。
      /* keepHidden 忽略读取错误。 */ () => {},
    );
    return /* abortPending 卸载时中止在途请求。 */ () => controller.current?.abort();
  }, []);

  // toggle 保存目标开关值；失败时保留原值并给出提示。
  const toggle = useCallback(/* saveNetworkAccess 保存开关。 */ async (allow: boolean) => {
    controller.current?.abort();
    // current 是本次保存专属的取消器。
    const current = new AbortController();
    controller.current = current;
    setSaving(true);
    setError('');
    try {
      // next 是保存后的服务端状态。
      const next = await updateNetworkAccess(allow, { signal: current.signal });
      if (!current.signal.aborted) setState(next);
    } catch {
      if (!current.signal.aborted) setError('保存失败，请稍后重试。');
    } finally {
      if (!current.signal.aborted) setSaving(false);
    }
  }, []);

  return { state, saving, error, toggle };
};

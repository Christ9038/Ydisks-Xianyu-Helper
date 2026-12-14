import { useCallback,useEffect,useRef,useState } from 'react';
import { assignAccountsToProxy,createAccountProxy,deleteAccountProxy,listAccountProxies,testAccountProxy,updateAccountProxy } from '../api';
import type { AccountProxy,AccountProxyInput,ProxyChangeResult } from './models';

// AccountProxiesState 暴露代理列表、加载状态和各类变更动作。
export interface AccountProxiesState {
  // proxies 是当前用户的代理列表（含绑定账号 ID）。
  proxies: AccountProxy[];
  // loading 表示首次加载是否仍在进行。
  loading: boolean;
  // error 是最近一次列表加载失败的提示，成功后清空。
  error: string;
  // reload 重新读取代理列表，旧请求结果会被丢弃。
  reload: () => Promise<void>;
  // create 新建代理（可同时转入账号）并刷新列表。
  create: (input: AccountProxyInput) => Promise<ProxyChangeResult>;
  // update 更新代理并刷新列表。
  update: (id: number, input: AccountProxyInput) => Promise<ProxyChangeResult>;
  // remove 删除空代理并刷新列表。
  remove: (id: number) => Promise<void>;
  // test 检测代理连通性并把结果合并进列表。
  test: (id: number) => Promise<AccountProxy>;
  // assign 批量转移账号（proxyId 为 null 表示直连）并刷新列表。
  assign: (accountIds: string[], proxyId: number | null) => Promise<ProxyChangeResult>;
}

// useAccountProxies 管理代理列表：加载使用最新代次保护，卸载时取消在途请求，避免过期响应覆盖当前状态。
export const useAccountProxies = (): AccountProxiesState => {
  // proxies 保存服务端代理列表（服务端数据）。
  const [proxies, setProxies] = useState<AccountProxy[]>([]);
  // loading 表示首次加载状态。
  const [loading, setLoading] = useState(true);
  // error 保存最近一次加载错误。
  const [error, setError] = useState('');
  // generationRef 是最新加载代次，只有代次一致的响应才能写入状态。
  const generationRef = useRef(0);
  // controllerRef 控制当前在途加载请求的取消。
  const controllerRef = useRef<AbortController | null>(null);

  // reload 读取代理列表；新的加载会取消并作废上一次加载。
  const reload = useCallback(/* 读取代理列表并按代次丢弃过期响应。 */ async (): Promise<void> => {
    controllerRef.current?.abort();
    // controller 控制本次加载的取消。
    const controller = new AbortController();
    controllerRef.current = controller;
    // generation 标识本次加载代次。
    const generation = ++generationRef.current;
    try {
      // items 是本次读取到的代理列表。
      const items = await listAccountProxies({ signal: controller.signal });
      if (generation !== generationRef.current) return;
      setProxies(items);
      setError('');
    } catch (/* failure 是列表加载错误，仅转换为提示文本。 */ failure) {
      if (generation !== generationRef.current || controller.signal.aborted) return;
      setError(failure instanceof Error ? failure.message : '读取代理列表失败');
    } finally {
      if (generation === generationRef.current) setLoading(false);
    }
  }, []);

  useEffect(/* 挂载时加载代理列表，卸载时作废在途请求。 */ () => {
    void reload();
    return /* 卸载时取消在途请求并让其结果失效。 */ () => {
      generationRef.current += 1;
      controllerRef.current?.abort();
    };
  }, [reload]);

  // create 新建代理并刷新列表；刷新失败不影响已成功的创建结果。
  const create = useCallback(/* 新建代理并刷新列表。 */ async (input: AccountProxyInput): Promise<ProxyChangeResult> => {
    // result 是创建结果（含重启失败的账号）。
    const result = await createAccountProxy(input);
    await reload();
    return result;
  }, [reload]);

  // update 更新代理并刷新列表。
  const update = useCallback(/* 更新代理并刷新列表。 */ async (id: number, input: AccountProxyInput): Promise<ProxyChangeResult> => {
    // result 是更新结果。
    const result = await updateAccountProxy(id, input);
    await reload();
    return result;
  }, [reload]);

  // remove 删除代理并刷新列表。
  const remove = useCallback(/* 删除代理并刷新列表。 */ async (id: number): Promise<void> => {
    await deleteAccountProxy(id);
    await reload();
  }, [reload]);

  // test 检测连通性，并用返回的代理替换列表中的同 ID 项（函数式更新避免覆盖并发变更）。
  const test = useCallback(/* 检测代理连通性并合并结果。 */ async (id: number): Promise<AccountProxy> => {
    // tested 是带最新检测结果的代理。
    const tested = await testAccountProxy(id);
    setProxies(/* previous 是更新前的代理列表。 */ previous => previous.map(/* item 是当前代理。 */ item => (item.id === tested.id ? { ...item, lastCheck: tested.lastCheck } : item)));
    return tested;
  }, []);

  // assign 批量转移账号并刷新列表。
  const assign = useCallback(/* 批量转移账号并刷新列表。 */ async (accountIds: string[], proxyId: number | null): Promise<ProxyChangeResult> => {
    // result 是转移结果。
    const result = await assignAccountsToProxy(accountIds, proxyId);
    await reload();
    return result;
  }, [reload]);

  return { proxies, loading, error, reload, create, update, remove, test, assign };
};

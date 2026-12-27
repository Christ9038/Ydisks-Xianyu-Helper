import React, { useEffect, useMemo, useRef, useState } from 'react';
import { fetchSecurityViolationDetail, fetchSecurityViolations, fetchAccounts, isAccountBlockedError, VIOLATION_STATUS_TABS, type AccountOption, type SecurityViolationList } from '../api';
import { SECURITY_PAUSED_HINT, toViolationRow, type ViolationItemDetailState, type ViolationRow } from '../types';

/** ViolationItemCellProps 是违规商品名称列与手机卡片共用的属性。 */
interface ViolationItemCellProps {
  /** punishId 是平台违规编号。 */
  punishId: string;
  /** state 是该行违规商品详情的加载状态。 */
  state?: ViolationItemDetailState;
  /** onLoad 在用户点击查看或重试时读取该行关联商品。 */
  onLoad: (punishId: string) => void;
  /** busy 表示列表或其他违规商品正在读取；同账号的查询逐个执行，此时禁用按钮。 */
  busy: boolean;
}

/** ViolationItemIDCellProps 是违规商品 ID 列的属性。 */
interface ViolationItemIDCellProps {
  /** state 是该行违规商品详情的加载状态。 */
  state?: ViolationItemDetailState;
}

/** ViolationItemTitleCell 渲染违规商品名称列，未查看时提供按需读取按钮。 */
const ViolationItemTitleCell: React.FC<ViolationItemCellProps> = ({ punishId, state, onLoad, busy }) => {
  if (!state) {
    return <button type="button" onClick={/* 查看当前违规关联商品。 */ () => onLoad(punishId)} disabled={busy} className="text-xs font-bold text-brand underline disabled:opacity-50">查看商品</button>;
  }
  if (state.loading) {
    return <span className="text-xs text-slate-400">加载中…</span>;
  }
  if (state.error) {
    return (
      <div className="space-y-1 text-xs text-red-600">
        <div className="break-words">{state.error}{state.blocked && `。${SECURITY_PAUSED_HINT}`}</div>
        {!state.blocked && (
          <button type="button" onClick={/* 重新读取当前违规关联商品。 */ () => onLoad(punishId)} disabled={busy} className="underline disabled:opacity-50">重试</button>
        )}
      </div>
    );
  }
  // hasItem 表示该违规是否关联到具体商品。
  const hasItem = Boolean(state.detail && (state.detail.item_id || state.detail.item_title));
  return <div className="break-words text-slate-700">{hasItem ? (state.detail?.item_title || '—') : '无关联商品'}</div>;
};

/** ViolationItemIDCell 渲染违规商品 ID 列，未读取或没有关联商品时显示占位符。 */
const ViolationItemIDCell: React.FC<ViolationItemIDCellProps> = ({ state }) => (
  <span className="font-mono text-xs text-slate-600">{state?.detail?.item_id || '—'}</span>
);

/** ViolationItemMobileBlock 渲染手机卡片中的违规商品名称、商品 ID 与按需读取状态。 */
const ViolationItemMobileBlock: React.FC<ViolationItemCellProps> = ({ punishId, state, onLoad, busy }) => (
  <div className="mt-3">
    <div className="text-xs font-bold text-slate-400">违规商品</div>
    {!state && (
      <button type="button" onClick={/* 查看当前违规关联商品。 */ () => onLoad(punishId)} disabled={busy} className="mt-1 text-xs font-bold text-brand underline disabled:opacity-50">查看商品</button>
    )}
    {state?.loading && <div className="mt-1 text-xs text-slate-400">加载中…</div>}
    {state?.error && (
      <div className="mt-1 space-y-1 text-xs text-red-600">
        <div className="break-words">{state.error}{state.blocked && `。${SECURITY_PAUSED_HINT}`}</div>
        {!state.blocked && (
          <button type="button" onClick={/* 重新读取当前违规关联商品。 */ () => onLoad(punishId)} disabled={busy} className="underline disabled:opacity-50">重试</button>
        )}
      </div>
    )}
    {state?.detail && (
      <div className="mt-1 space-y-1">
        <div className="break-words text-sm text-slate-700">
          <span className="text-xs font-bold text-slate-400">商品名称：</span>
          {state.detail.item_id || state.detail.item_title ? (state.detail.item_title || '—') : '无关联商品'}
        </div>
        <div className="text-sm text-slate-600">
          <span className="text-xs font-bold text-slate-400">商品 ID：</span>
          <span className="font-mono">{state.detail.item_id || '—'}</span>
        </div>
      </div>
    )}
  </div>
);

// SecurityCenter 展示当前选中账号的闲气值与违规记录。
const SecurityCenter: React.FC = () => {
  // accounts 保存可选账号列表。
  const [accounts, setAccounts] = useState<AccountOption[]>([]);
  // cookieId 是当前选中的账号标识。
  const [cookieId, setCookieId] = useState<string>('');
  // status 是当前处罚状态筛选（''=全部，'0'=处罚中，'10'=待处罚）。
  const [status, setStatus] = useState<string>('');
  // page 是当前页码。
  const [page, setPage] = useState<number>(1);
  // result 保存最近一次查询结果。
  const [result, setResult] = useState<SecurityViolationList | null>(null);
  // loading 与 error 保存查询进行中与失败状态。
  const [loading, setLoading] = useState<boolean>(false);
  const [error, setError] = useState<string>('');
  // blocked 表示账号因风控或登录失效被暂停查询，此时不提供重试。
  const [blocked, setBlocked] = useState<boolean>(false);
  // itemDetails 保存按违规编号索引的商品详情加载状态，仅在用户点击查看时填充。
  const [itemDetails, setItemDetails] = useState<Record<string, ViolationItemDetailState>>({});
  // detailControllers 保存每条违规在途详情请求的取消控制器。
  const detailControllers = useRef<Record<string, AbortController>>({});

  // retryCount 在用户点击重试时递增，用于以相同条件重新查询。
  const [retryCount, setRetryCount] = useState<number>(0);

  /** effect 在挂载时加载账号列表，并默认选中第一个账号。 */
  useEffect(/* 加载账号列表的回调。 */ () => {
    // controller 取消页面卸载后仍在途的账号读取。
    const controller = new AbortController();
    fetchAccounts({ signal: controller.signal })
      .then(/* 保存账号列表并默认选中第一个账号。 */ (list) => {
        if (controller.signal.aborted) return;
        setAccounts(list);
        if (list.length > 0 && !cookieId) setCookieId(list[0].id);
      })
      .catch(/* 处理账号读取失败。 */ () => {
        // 共享请求层取消时抛出普通 Error，只能以本次请求自己的信号判断是否已取消。
        if (controller.signal.aborted) return;
        setError('账号列表加载失败');
      });
    return /* 清理在途账号读取。 */ () => controller.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  /** effect 在账号、筛选、页码变化或用户重试时重新查询违规列表。 */
  useEffect(/* 查询违规列表的回调。 */ () => {
    if (!cookieId) return;
    // controller 取消上一轮尚未完成的查询。
    const controller = new AbortController();
    setLoading(true);
    setError('');
    setBlocked(false);
    setItemDetails({});
    fetchSecurityViolations({ cookie_id: cookieId, page, page_size: 20, status }, { signal: controller.signal })
      .then(/* 保存查询结果；已取消的旧请求不得覆盖新结果。 */ (data) => {
        if (!controller.signal.aborted) setResult(data);
      })
      .catch(/* 处理查询失败。 */ (err: unknown) => {
        // 共享请求层取消时抛出普通 Error，只能以本次请求自己的信号判断是否已取消。
        if (controller.signal.aborted) return;
        // 清空上一页结果，避免页码与列表内容不一致。
        setResult(null);
        setBlocked(isAccountBlockedError(err));
        setError(err instanceof Error ? err.message : '违规记录查询失败');
      })
      .finally(/* 结束加载态（被取消的旧请求不覆盖新请求的加载态）。 */ () => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return /* 清理在途查询与详情请求。 */ () => {
      controller.abort();
      // pendingDetails 是切换条件时需要取消的在途详情请求控制器列表。
      const pendingDetails = Object.values(detailControllers.current);
      detailControllers.current = {};
      pendingDetails.forEach(/* pending 是当前待取消的详情请求控制器。 */ (pending) => pending.abort());
    };
  }, [cookieId, page, status, retryCount]);

  /** rows 保存当前结果转换后的表格行。 */
  const rows: ViolationRow[] = useMemo(/* 转换表格行。 */ () => (result ? result.data.map(toViolationRow) : []), [result]);

  // detailBusy 表示有违规商品正在读取，此时不允许发起另一条。
  const detailBusy = Object.values(itemDetails).some(/* state 是单条违规的读取状态。 */ (state) => state.loading);

  /** handleLoadItemDetail 按需读取一条违规关联的商品名称与商品 ID，不自动为列表逐行发起请求。 */
  const handleLoadItemDetail = (punishId: string): void => {
    if (!cookieId || loading || detailBusy) return;
    // numericId 是详情接口要求的正整数违规编号。
    const numericId = Number(punishId);
    if (!Number.isSafeInteger(numericId) || numericId <= 0) {
      setItemDetails(/* previous 是当前详情状态映射。 */ (previous) => ({
        ...previous,
        [punishId]: { loading: false, error: '违规编号无效，无法查询商品' },
      }));
      return;
    }
    // previousController 是同一行上一次尚未完成的详情请求，先取消避免旧结果覆盖。
    const previousController = detailControllers.current[punishId];
    previousController?.abort();
    // controller 取消本次详情请求在页面切换或卸载后的状态写入。
    const controller = new AbortController();
    detailControllers.current[punishId] = controller;
    setItemDetails(/* previous 是当前详情状态映射。 */ (previous) => ({
      ...previous,
      [punishId]: { loading: true },
    }));
    fetchSecurityViolationDetail({ cookie_id: cookieId, punish_id: numericId }, { signal: controller.signal })
      .then(/* 保存详情读取结果；已取消的旧请求不得覆盖新状态。 */ (detail) => {
        if (controller.signal.aborted) return;
        setItemDetails(/* previous 是当前详情状态映射。 */ (previous) => ({ ...previous, [punishId]: { loading: false, detail } }));
      })
      .catch(/* 处理详情读取失败；阻断类错误不提供重试。 */ (err: unknown) => {
        if (controller.signal.aborted) return;
        setItemDetails(/* previous 是当前详情状态映射。 */ (previous) => ({
          ...previous,
          [punishId]: {
            loading: false,
            error: err instanceof Error ? err.message : '违规商品查询失败',
            blocked: isAccountBlockedError(err),
          },
        }));
      });
  };

  /** handleAccountChange 切换账号并重置页码，同时清掉上一账号的查询结果，避免新结果返回前展示旧数据。 */
  const handleAccountChange = (value: string): void => {
    setCookieId(value);
    setPage(1);
    setResult(null);
  };

  /** handleStatusChange 切换状态筛选并重置页码，同时清掉旧筛选的查询结果。 */
  const handleStatusChange = (value: string): void => {
    setStatus(value);
    setPage(1);
    setResult(null);
  };

  return (
    <div className="space-y-6">
      {/* 标题与账号选择 */}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-black tracking-tight text-slate-950">安全中心</h1>
          <p className="mt-1 text-sm text-slate-500">查看账号闲气值与违规记录</p>
        </div>
        <div className="flex items-center gap-2">
          <label htmlFor="security-account" className="text-sm font-bold text-slate-600">账号</label>
          <select
            id="security-account"
            value={cookieId}
            onChange={/* 切换账号并重置页码。 */ (event) => handleAccountChange(event.target.value)}
            className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm font-semibold text-slate-800 shadow-sm focus:border-brand focus:outline-none"
          >
            {accounts.map(/* 渲染账号选项。 */ (account) => (
              <option key={account.id} value={account.id}>{account.nickname || account.id}</option>
            ))}
          </select>
        </div>
      </div>

      {/* 闲气值卡片 */}
      {result && (
        <div className="flex items-center gap-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-sm">
          <div className="flex h-14 w-14 items-center justify-center rounded-full bg-sky-100 text-sky-700">
            <span className="text-lg font-black">{result.score === null ? '—' : result.score}</span>
          </div>
          <div>
            <div className="text-sm font-bold text-slate-500">当前闲气值</div>
            <div className="text-xs text-slate-400">{result.score === null ? '闲气值读取失败' : '闲气值越高账号越健康，违规会扣分'}</div>
          </div>
        </div>
      )}

      {/* 状态筛选 */}
      <div className="flex gap-2" role="tablist" aria-label="处罚状态筛选">
        {VIOLATION_STATUS_TABS.map(/* 渲染状态筛选标签。 */ (tab) => (
          <button
            key={tab.value}
            type="button"
            role="tab"
            aria-selected={status === tab.value}
            onClick={/* 切换状态筛选。 */ () => handleStatusChange(tab.value)}
            className={`rounded-full px-4 py-1.5 text-sm font-bold transition-colors ${status === tab.value ? 'bg-brand text-white' : 'bg-slate-100 text-slate-600 hover:bg-slate-200'}`}
          >
            {tab.label}
          </button>
        ))}
      </div>

      {/* 状态提示 */}
      {error && (
        <div className="flex items-center justify-between gap-3 rounded-lg bg-red-50 px-4 py-3 text-sm font-semibold text-red-700">
          <span>{error}{blocked && `。${SECURITY_PAUSED_HINT}`}</span>
          {cookieId && !blocked && (
            <button type="button" onClick={/* 以当前条件重新查询。 */ () => setRetryCount(/* count 是已重试次数。 */ (count) => count + 1)} className="shrink-0 underline">重试</button>
          )}
        </div>
      )}
      {loading && !result && <div className="py-12 text-center text-sm text-slate-400">加载中…</div>}

      {/* 违规列表：桌面表格 + 手机卡片两套独立布局，长文本允许换行避免溢出。 */}
      {result && (
        <div className="space-y-4">
          {/* 桌面表格（lg 及以上） */}
          <div className="hidden overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-sm lg:block">
            <table className="w-full text-left text-sm">
              <thead className="border-b border-slate-200 bg-slate-50 text-xs font-bold uppercase tracking-wide text-slate-500">
                <tr>
                  <th className="px-4 py-3">违规名称</th>
                  <th className="px-4 py-3">违规编号</th>
                  <th className="px-4 py-3">商品名称</th>
                  <th className="px-4 py-3">商品ID</th>
                  <th className="px-4 py-3">违规原因</th>
                  <th className="px-4 py-3">违规影响</th>
                  <th className="px-4 py-3">闲气值扣分</th>
                  <th className="px-4 py-3">违规时间</th>
                  <th className="px-4 py-3">处罚状态</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {rows.length === 0 ? (
                  <tr>
                    <td colSpan={9} className="px-4 py-12 text-center text-slate-400">暂无违规记录</td>
                  </tr>
                ) : rows.map(/* 渲染桌面违规行。 */ (row) => (
                  <tr key={row.punish_id} className="hover:bg-slate-50">
                    <td className="px-4 py-3 font-semibold text-slate-800">{row.title}</td>
                    <td className="px-4 py-3 font-mono text-slate-600">{row.punish_id}</td>
                    <td className="max-w-[12rem] px-4 py-3 align-top">
                      <ViolationItemTitleCell punishId={row.punish_id} state={itemDetails[row.punish_id]} onLoad={handleLoadItemDetail} busy={detailBusy || loading} />
                    </td>
                    <td className="px-4 py-3 align-top">
                      <ViolationItemIDCell state={itemDetails[row.punish_id]} />
                    </td>
                    <td className="max-w-xs px-4 py-3 text-slate-600">
                      <div className="line-clamp-3 break-words" title={row.reason}>{row.reason}</div>
                    </td>
                    <td className="max-w-xs px-4 py-3 text-slate-600">
                      <div className="line-clamp-2 break-words" title={row.impact}>{row.impact}</div>
                    </td>
                    <td className="px-4 py-3 font-semibold text-red-600">扣 {row.point} 分</td>
                    <td className="px-4 py-3 text-slate-600">{row.timeText}</td>
                    <td className="px-4 py-3">
                      <span className={`rounded-full px-2.5 py-0.5 text-xs font-bold ${row.status === 1 ? 'bg-slate-100 text-slate-600' : 'bg-amber-100 text-amber-700'}`}>
                        {row.status_text}
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          {/* 手机卡片（lg 以下） */}
          <div className="space-y-3 lg:hidden">
            {rows.length === 0 ? (
              <div className="rounded-2xl border border-slate-200 bg-white py-12 text-center text-slate-400">暂无违规记录</div>
            ) : rows.map(/* 渲染手机违规卡片。 */ (row) => (
              <div key={row.punish_id} className="rounded-2xl border border-slate-200 bg-white p-4 shadow-sm">
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0 font-semibold text-slate-800">{row.title}</div>
                  <span className={`shrink-0 rounded-full px-2.5 py-0.5 text-xs font-bold ${row.status === 1 ? 'bg-slate-100 text-slate-600' : 'bg-amber-100 text-amber-700'}`}>
                    {row.status_text}
                  </span>
                </div>
                <div className="mt-2 font-mono text-xs text-slate-500">编号 {row.punish_id}</div>
                <ViolationItemMobileBlock punishId={row.punish_id} state={itemDetails[row.punish_id]} onLoad={handleLoadItemDetail} busy={detailBusy || loading} />
                <div className="mt-3">
                  <div className="text-xs font-bold text-slate-400">违规原因</div>
                  <div className="mt-0.5 break-words text-sm leading-relaxed text-slate-600">{row.reason}</div>
                </div>
                <div className="mt-3">
                  <div className="text-xs font-bold text-slate-400">违规影响</div>
                  <div className="mt-0.5 break-words text-sm leading-relaxed text-slate-600">{row.impact}</div>
                </div>
                <div className="mt-3 flex items-center justify-between border-t border-slate-100 pt-3 text-sm">
                  <span className="font-semibold text-red-600">扣 {row.point} 分</span>
                  <span className="text-slate-500">{row.timeText}</span>
                </div>
              </div>
            ))}
          </div>

          {/* 分页 */}
          <div className="flex items-center justify-between rounded-2xl border border-slate-200 bg-white px-4 py-3 text-sm">
            <span className="text-slate-500">共 {result.total} 项数据</span>
            <div className="flex items-center gap-2">
              <button
                type="button"
                disabled={loading || page <= 1}
                onClick={/* 上一页。 */ () => setPage(Math.max(1, page - 1))}
                className="rounded-lg border border-slate-300 px-3 py-1.5 font-semibold text-slate-600 disabled:cursor-not-allowed disabled:opacity-40"
              >
                上一页
              </button>
              <span className="font-semibold text-slate-700">{page}</span>
              <button
                type="button"
                disabled={loading || !result.has_next}
                onClick={/* 下一页。 */ () => setPage(page + 1)}
                className="rounded-lg border border-slate-300 px-3 py-1.5 font-semibold text-slate-600 disabled:cursor-not-allowed disabled:opacity-40"
              >
                下一页
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

export default SecurityCenter;

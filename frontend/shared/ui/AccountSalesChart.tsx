import { useState } from 'react';
import { CartesianGrid, Dot, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis, type DotItemDotProps, type LineDrawShapeProps } from 'recharts';
import type { AccountSalesSeries } from '../api-contract/analytics';

/** 把 YYYY-MM-DD 转成 UTC 日期坐标，避免夏令时造成日期间距不等。 */
const dateCoordinate = (date: string): number => Date.parse(date + 'T00:00:00Z') / 86_400_000;

/** 把坐标转回用户选中的自然日，用于横轴及提示。 */
const axisDate = (day: number): string => new Date(day * 86_400_000).toISOString().slice(0, 10);

/** 比较两个日期坐标，以较早日期优先排列。 */
const compareDays = (left: number, right: number): number => left - right;

/** 日期轴只展示月和日，提示框保留完整日期。 */
const formatDateTick = (day: number): string => axisDate(day).slice(5);

/** 金额轴按人民币元显示，使用千分位。 */
const formatAmountTick = (amount: number): string => `¥${amount.toLocaleString('zh-CN')}`;

/** 金额提示保留两位小数。 */
const formatAmountTooltip = (amount: unknown): string => `¥${Number(amount).toFixed(2)}`;

/** 提示框标签展示完整的订单归属日期。 */
const formatDateTooltip = (day: unknown): string => axisDate(Number(day));

/** 将日销售额映射到时间轴。销售日期前后补零，避免跨无订单日期插值。 */
export const accountSalesPoints = (accounts: AccountSalesSeries[], startDate = '', endDate = '') => {
  // range 包含各账号的销售日期。
  const dates = new Set<number>();
  // amounts 以账号和日期查找当天销售额，无订单时金额为零。
  const amounts = accounts.map(
    // account 是当前曲线所属的账号。
    account => new Map(account.days.map(
      // entry 是该账号一个自然日的销售额。
      entry => {
        // day 是当前销售日期的横轴坐标。
        const day = dateCoordinate(entry.date);
        dates.add(day);
        return [day, entry.amount];
      },
    )),
  );
  // soldDays 是有销售数据的日期坐标，起止使用预设或自定义范围。
  const soldDays = [...dates].sort(compareDays);
  if (soldDays.length === 0) return [];
  // first 是图表覆盖的首日。不限日期时取最早的销售日期。
  const first = startDate ? dateCoordinate(startDate) : soldDays[0];
  // last 是图表覆盖的末日。不限日期时取最晚的销售日期。
  const last = endDate ? dateCoordinate(endDate) : soldDays[soldDays.length - 1];
  dates.add(first);
  dates.add(last);
  // day 是一条曲线可能离开零值的日期。
  soldDays.forEach(
    // day 是需补齐前后零值的销售日期。
    day => {
      if (day > first) dates.add(day - 1);
      if (day < last) dates.add(day + 1);
    },
  );
  return [...dates].sort(compareDays).map(
    // day 对应同一天各账号的销售额。
    day => ({ day, amounts: amounts.map(
      // values 保存一个账号按日期索引的销售额。
      values => values.get(day) ?? 0,
    ) }),
  );
};

/** 将相邻日期间重叠的零值段交给第一个可见账号绘制，与图例选择同步。 */
export const sharedZeroOwners = (points: ReturnType<typeof accountSalesPoints>, visibleIndexes: number[]) =>
  points.map(
    // point 与 index 共同定位结束在该日期的线段。
    (point, index) => {
      if (index === 0) return undefined;
      // zeroIndexes 是该段起止金额均为零的可见账号下标。
      const zeroIndexes = visibleIndexes.filter(
        // accountIndex 对应两端使用的同一账号列。
        accountIndex => point.amounts[accountIndex] === 0 && points[index - 1].amounts[accountIndex] === 0,
      );
      return zeroIndexes.length > 1 ? zeroIndexes[0] : undefined;
    },
  );

/** 根据图表坐标绘制账号曲线。重叠的零值只由归属账号画成浅灰色。 */
const accountLine = (owners: ReturnType<typeof sharedZeroOwners>, accountIndex: number, data: ReturnType<typeof accountSalesPoints>) =>
  // 曲线属性含 Recharts 计算的坐标及账号颜色。
  ({ points = [], stroke, strokeWidth, clipPath }: LineDrawShapeProps) => {
    // colored 保存用账号颜色描边的路径。
    let colored = '';
    // gray 保存该账号负责绘制的共享零值路径。
    let gray = '';
    points.forEach(
      // point 是当前线段终点坐标，index 与金额数组顺序一致。
      (point, index) => {
        if (index === 0) return;
        // previous 是当前线段起点坐标。
        const previous = points[index - 1];
        // owner 是共享零值段的绘制账号下标。
        const owner = owners[index];
        // segment 使用图表坐标连接相邻日期。
        const segment = `M${previous.x},${previous.y}L${point.x},${point.y}`;
        if (owner === accountIndex) gray += segment;
        else if (owner === undefined || data[index - 1].amounts[accountIndex] !== 0 || data[index].amounts[accountIndex] !== 0) colored += segment;
      },
    );
    return <g clipPath={clipPath} fill="none" strokeLinecap="round" strokeWidth={strokeWidth}>
      {gray && <path d={gray} stroke="rgb(var(--color-neutral-400))" />}
      {colored && <path d={colored} stroke={stroke} />}
    </g>;
  };

/** 有金额时标出数据点，零值处仅保留线段。 */
const salesDot = ({ cx, cy, fill, stroke, value }: DotItemDotProps) =>
  Number(value) > 0 ? <Dot cx={cx} cy={cy} r={3} fill={fill} stroke={stroke} /> : null;

/** 两个统计页面共用的折线图参数。 */
type AccountSalesChartProps = {
  /** 所选范围内有销售记录的账号。 */
  accounts?: AccountSalesSeries[];
  /** 选中的首日，为横轴补齐日期范围。 */
  startDate?: string;
  /** 选中的末日，包含该日。 */
  endDate?: string;
  /** 请求进行中时显示加载状态。 */
  loading: boolean;
  /** 当前范围的请求是否失败。 */
  error?: boolean;
  /** 失败提示的重试动作。 */
  retry?: () => void;
};

/** 比较各账号在所选范围内的日销售额，可点按账号名称隐藏曲线。 */
export const AccountSalesChart = ({ accounts = [], startDate, endDate, loading, error, retry }: AccountSalesChartProps) => {
  // hiddenIDs 和 setHiddenIDs 保存当前页面手动隐藏的账号。
  const [hiddenIDs, setHiddenIDs] = useState<Set<string>>(() => new Set());
  // points 是对齐到同一时间轴的销售金额。
  const points = accountSalesPoints(accounts, startDate, endDate);
  // visibleIndexes 是图例当前启用的账号在金额数组中的下标。
  const visibleIndexes = accounts.flatMap(
    // account、index 用于筛出未隐藏的账号下标。
    (account, index) => hiddenIDs.has(account.id) ? [] : [index],
  );
  // owners 将每段共享零值交给单个可见账号绘制。
  const owners = sharedZeroOwners(points, visibleIndexes);
  // toggleAccount 由点击账号图例触发，切换一条曲线的可见性。
  const toggleAccount = (id: string) => {
    setHiddenIDs(
      // current 是上一轮已隐藏的账号集合。
      current => {
        // next 是本次操作产生的集合。
        const next = new Set(current);
        if (!next.delete(id)) next.add(id);
        return next;
      },
    );
  };
  // colorFor 按稳定图例顺序生成可区分的曲线颜色。
  const colorFor = (index: number) => `hsl(${Math.round(index * 137.5) % 360} 69% 42%)`;
  return (
    <section className="ios-card min-w-0 rounded-xl p-4 sm:p-8">
      <h3 className="text-xl font-bold text-gray-900">各账号销售趋势</h3>
      <p className="mb-4 mt-1 text-sm text-gray-500">按订单创建日统计已发货和已完成订单的销售额。浅灰线表示多个账号同时为零。</p>
      {loading ? <p role="status" className="py-8 text-center text-sm text-gray-500">正在加载账号销售数据…</p> :
        error ? <p role="alert" className="py-8 text-center text-sm text-red-600">账号销售趋势加载失败 {retry && <button type="button" className="font-bold underline" onClick={retry}>重试趋势</button>}</p> :
          points.length === 0 ? <p className="py-8 text-center text-sm text-gray-500">所选时间范围内暂无账号销售数据</p> : (
            <>
              <div className="mb-2 flex flex-wrap gap-2">
                {accounts.map(
                  // account 和 index 分别提供图例名称与系列颜色。
                  (account, index) => (
                    <button key={account.id} type="button" title={account.id}
                      aria-pressed={!hiddenIDs.has(account.id)}
                      className="inline-flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-1.5 text-sm aria-pressed:bg-gray-50 aria-[pressed=false]:opacity-50"
                      onClick={/* 点击图例改变当前账号曲线的可见性。 */ () => toggleAccount(account.id)}>
                      <span className="size-2.5 rounded-full" style={{ backgroundColor: colorFor(index) }} />
                      {account.name}
                    </button>
                  ),
                )}
              </div>
              <div className="h-64 w-full sm:h-80">
                <ResponsiveContainer width="100%" height="100%">
                  <LineChart data={points} margin={{ top: 12, right: 12, bottom: 8, left: 0 }}>
                    <CartesianGrid vertical={false} stroke="rgb(var(--color-neutral-200))" strokeDasharray="3 3" />
                    <XAxis type="number" dataKey="day" domain={['dataMin', 'dataMax']} allowDecimals={false}
                      axisLine={false} tickLine={false} tickMargin={8} minTickGap={24}
                      tickFormatter={formatDateTick} />
                    <YAxis width={64} axisLine={false} tickLine={false} domain={[0, 'auto']}
                      tickFormatter={formatAmountTick} />
                    <Tooltip labelFormatter={formatDateTooltip} formatter={formatAmountTooltip} />
                    {accounts.map(
                      // account 和 index 决定曲线标识、金额列与提示名称。
                      (account, index) => <Line key={account.id} dataKey={`amounts[${index}]`} name={account.name}
                        hide={hiddenIDs.has(account.id)} stroke={colorFor(index)} strokeWidth={2}
                        shape={accountLine(owners, index, points)} dot={salesDot} activeDot={false} isAnimationActive={false} />,
                    )}
                  </LineChart>
                </ResponsiveContainer>
              </div>
            </>
          )}
    </section>
  );
};

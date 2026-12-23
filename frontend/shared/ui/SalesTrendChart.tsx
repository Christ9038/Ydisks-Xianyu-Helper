import { useState, type ReactNode } from 'react';
import { CartesianGrid, ComposedChart, ResponsiveContainer, Tooltip, XAxis, YAxis, type XAxisProps } from 'recharts';

/** 用人民币元显示金额。窄图用简写刻度，提示框始终保留分。 */
const compactAmount = new Intl.NumberFormat('zh-CN', { notation: 'compact', maximumFractionDigits: 2 });

/** 日期轴只需展示月日，提示框读取原始完整日期。 */
export const salesDateTick = (date: string) => date.slice(5);

/** 光标所在日期的金额，保留两位小数及系列名称。 */
const tooltipAmount = (amount: unknown, name: string | number | undefined): [string, string] =>
  [`¥${Number(amount).toFixed(2)}`, String(name ?? '')];

/** 两类销售趋势共用的绘图区域。 */
type SalesTrendChartProps = {
  /** 以日期为横轴的销售金额数据。 */
  data: object[];
  /** 调用方按原始日期类型配置横轴。 */
  dateAxis: Pick<XAxisProps, 'dataKey' | 'type' | 'domain' | 'allowDecimals' | 'tickFormatter'>;
  /** 数字日期转为完整日期，字符串日期直接显示。 */
  formatDateLabel?: (value: unknown) => string;
  /** 面积图或按账号绘制的线条。 */
  children: ReactNode;
};

/** 共用按日趋势的网格、刻度和提示框，依据实际绘图区宽度调整间距。 */
export const SalesTrendChart = ({ data, dateAxis, formatDateLabel, children }: SalesTrendChartProps) => {
  // compact 和 setCompact 保存实际绘图区是否需要窄屏刻度。
  const [compact, setCompact] = useState(true);
  // formatAmountTick 缩短窄屏的大数字刻度，金额提示仍显示完整数值。
  const formatAmountTick = (amount: number) => `¥${compact ? compactAmount.format(amount) : amount.toLocaleString('zh-CN')}`;
  // tick 统一两张图的刻度颜色和字号。
  const tick = { fill: 'rgb(var(--color-neutral-500))', fontSize: compact ? 11 : 13, fontWeight: 500 };

  return (
    <div className="h-64 min-w-0 w-full sm:h-[350px]">
      <ResponsiveContainer width="100%" height="100%" minWidth={0}
        onResize={/* width 是容器实际宽度，包含横竖屏切换和侧栏占用的影响。 */ width => setCompact(width < 480)}>
        <ComposedChart data={data} margin={{ top: 10, right: compact ? 6 : 12, bottom: 4, left: 0 }}>
          <CartesianGrid vertical={false} stroke="rgb(var(--color-neutral-200))" strokeDasharray="3 3" />
          <XAxis {...dateAxis} axisLine={false} tickLine={false} tick={tick} tickMargin={8}
            height={28} interval="preserveStartEnd" minTickGap={compact ? 14 : 24}
            padding={{ left: 8, right: 14 }} />
          <YAxis width={compact ? 48 : 76} axisLine={false} tickLine={false} tick={tick}
            domain={[0, 'auto']} tickCount={compact ? 4 : 5} tickFormatter={formatAmountTick} />
          <Tooltip labelFormatter={formatDateLabel} formatter={tooltipAmount} isAnimationActive={false}
            contentStyle={{ background: 'rgb(var(--color-surface))', borderRadius: 8,
              border: '1px solid rgb(var(--color-neutral-200))', boxShadow: 'var(--shadow-xl)',
              padding: compact ? '6px 10px' : '12px 16px', maxWidth: 'min(15rem, 70vw)',
              whiteSpace: 'normal', overflowWrap: 'anywhere', fontSize: compact ? 12 : 14 }}
            labelStyle={{ color: 'rgb(var(--color-neutral-500))', fontWeight: 500 }}
            itemStyle={{ fontWeight: 600 }}
            cursor={{ stroke: 'rgb(var(--color-brand))', strokeWidth: 1, strokeDasharray: '4 4' }} />
          {children}
        </ComposedChart>
      </ResponsiveContainer>
    </div>
  );
};

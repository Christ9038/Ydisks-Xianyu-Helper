// @vitest-environment jsdom
import { fireEvent, render, screen } from '@testing-library/react';
import { expect, test, vi } from 'vitest';
import { accountSalesPoints, AccountSalesChart, sharedZeroOwners } from './AccountSalesChart';

vi.mock('recharts',
  // 测试替身省略依赖浏览器尺寸的图层，页面仍渲染交互图例。
  () => Object.fromEntries(['Area', 'CartesianGrid', 'Curve', 'Line', 'ComposedChart', 'ResponsiveContainer', 'Tooltip', 'XAxis', 'YAxis'].map(
    // component 是不参与此测试绘制的图表组件名。
    component => [component, /* 替身不创建依赖布局的图表节点。 */ () => null],
  )),
);

// accounts 模拟两条曲线，其中两个日期各只有一个账号产生销售。
const accounts = [
  { id: 'a', name: '主账号', days: [
    { date: '2026-12-01', amount: 12.5, receivedAmount: 8, refundedAmount: 0 },
    { date: '2026-12-02', amount: 0, receivedAmount: 0, refundedAmount: 3 },
  ] },
  { id: 'b', name: '课程号', days: [{ date: '2026-12-05', amount: 7, receivedAmount: 2, refundedAmount: 0 }] },
];

test('时间轴保留日期间距，无订单日期补零',
  // 验证全量、所选范围和无销售记录分别如何生成图表数据。
  () => {
    // points 是按所选起止日期对齐后的折线数据。
    const points = accountSalesPoints(accounts, '2026-11-30', '2026-12-06');
    expect(points.map(
      // point 持有绘制当天各账号所需的金额。
      point => point.amounts,
    )).toEqual([[0, 0], [12.5, 0], [0, 0], [0, 0], [0, 0], [0, 7], [0, 0]]);
    expect(accountSalesPoints(accounts)).toHaveLength(5);
    expect(accountSalesPoints(accounts, '', '', 'receivedAmount')[0].amounts).toEqual([8, 0]);
    expect(accountSalesPoints(accounts, '', '', 'refundedAmount')[1].amounts).toEqual([3, 0]);
    expect(accountSalesPoints([])).toEqual([]);
  },
);

test('只有可见账号的零值线段重叠时才合并',
  // 验证零值线段的归属会随图例开关改变。
  () => {
    // points 包含三个账号，前两段有不同的零值重叠组合。
    const points = [
      { day: 1, amounts: [0, 0, 4] },
      { day: 2, amounts: [0, 0, 0] },
      { day: 3, amounts: [6, 0, 0] },
      { day: 4, amounts: [6, 8, 0] },
    ];
    expect(sharedZeroOwners(points, [0, 1, 2])).toEqual([undefined, 0, 1, undefined]);
    expect(sharedZeroOwners(points, [1, 2])).toEqual([undefined, undefined, 1, undefined]);
    expect(sharedZeroOwners(points, [2])).toEqual([undefined, undefined, undefined, undefined]);
  },
);

test('按账号独立隐藏和恢复折线，并提示加载失败',
  // 验证图例按钮不会同时切换其他账号，失败可重试。
  () => {
    // retry 记录点击失败提示的重试按钮。
    const retry = vi.fn();
    // chart 用于切换图表的请求状态。
    const chart = render(<AccountSalesChart accounts={accounts} loading={true} />);
    expect(screen.getByRole('status').textContent).toContain('加载');
    chart.rerender(<AccountSalesChart accounts={accounts} loading={false} />);
    // first 是主账号的图例按钮。
    const first = screen.getByRole('button', { name: '主账号' });
    // second 是另一个账号的图例按钮。
    const second = screen.getByRole('button', { name: '课程号' });
    fireEvent.click(first);
    expect(first.getAttribute('aria-pressed')).toBe('false');
    expect(second.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(screen.getByRole('button', { name: '退货货款' }));
    expect(screen.getByRole('button', { name: '销售额' }).getAttribute('aria-pressed')).toBe('false');
    expect(screen.getByRole('button', { name: '退货货款' }).getAttribute('aria-pressed')).toBe('true');
    expect(first.getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(first);
    expect(first.getAttribute('aria-pressed')).toBe('true');
    chart.rerender(<AccountSalesChart loading={false} error={true} retry={retry} />);
    fireEvent.click(screen.getByRole('button', { name: '重试趋势' }));
    expect(retry).toHaveBeenCalledOnce();
  },
);

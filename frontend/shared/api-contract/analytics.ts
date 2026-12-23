import { contractClient, runContractRequest } from './client';
import type { components } from './generated/schema';
import type { RequestControlOptions } from '../http/client';

/** 销售额按浏览器本地自然日查询。日期为空时沿用接口的不限日期行为。 */
export type SalesDateRange = {
  /** 起始日期，格式为 YYYY-MM-DD。 */
  start_date: string;
  /** 结束日期，包含当天。 */
  end_date: string;
};

/** 销售接口的传输结构，供共享图表和销售页面适配。 */
type SalesReport = components['schemas']['SalesStatsResponse'];

/** 一个账号的日销售额、已收货款和退货货款。 */
export type AccountSalesSeries = {
  /** 稳定标识用于隐藏或恢复同一曲线。 */
  id: string;
  /** 用户备注优先的账号显示名称。 */
  name: string;
  /** 订单归属日期及其三项日金额。 */
  days: {
    /** 订单所归属的本地自然日。 */
    date: string;
    /** 当天的销售额，单位为元。 */
    amount: number;
    /** 已完成订单的金额，单位为元。 */
    receivedAmount: number;
    /** 已取消订单的金额，单位为元。 */
    refundedAmount: number;
  }[];
};

/** 用现有销售统计接口读取本地日期范围，调用者可在切换范围时取消。 */
export const readSalesReport = (range: SalesDateRange, options?: RequestControlOptions): Promise<SalesReport> =>
  runContractRequest(
    // signal 控制该统计请求的取消和超时。
    signal => contractClient.GET('/api/v1/analytics/sales', {
      params: { query: { ...range, timezone_offset_minutes: -new Date().getTimezoneOffset() } },
      signal,
    }),
    options,
  );

/** 将可选的账号明细转换为图表模型，兼容缺少该字段的旧服务端。 */
export const toAccountSalesSeries = (report: SalesReport): AccountSalesSeries[] =>
  (report.accounts ?? []).map(
    // account 是某个卖家在本次日期范围内的销售统计。
    account => ({
      id: account.account_id,
      name: account.name || account.account_id,
      days: account.daily.map(
        // day 是账号在一个自然日的三项金额，旧响应缺少的新增字段按零展示。
        day => ({
          date: day.date, amount: day.amount,
          receivedAmount: day.received_amount ?? 0, refundedAmount: day.refunded_amount ?? 0,
        }),
      ),
    }),
  );

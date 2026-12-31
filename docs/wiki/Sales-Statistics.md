# Sales Statistics

[中文](销售统计.zh-CN) | English

**Sales Statistics** (`/app/sales`) summarises revenue over a period. It aggregates the orders of accounts owned by the signed-in user; the sidebar entry is shown to every signed-in user, not only administrators.

## Time range

Today, Yesterday, Last 3 days, Last 7 days, Last 30 days, All, or a custom date range (start and end dates, then *Apply*). Orders are attributed by their **creation time** in the browser's local time zone. "Last 30 days" is labelled "一个月内" in the UI, and Last 7 days is selected by default. **全部** (All) shows every order in the database with no date limit. When you open the custom range, the end date defaults to today; change it if needed.

## Metrics

Three figures are shown side by side:

| Metric | Definition |
| --- | --- |
| Sales amount (CNY) | Orders with status shipped + completed, less any amount refunded on them |
| Received payment (CNY) | Orders with status completed, less any amount refunded on them |
| Refunded payment (CNY) | Orders with status cancelled (a cancelled order is treated as refunded), plus the amount refunded on other orders |

An order refunded after completion is split by the refunded amount. For example, with ¥100 paid and ¥35.50 refunded, sales and received payment each count ¥64.50 and refunded payment counts ¥35.50. A fully refunded order counts only as refunded payment and is not counted as a sale. When the refunded amount is unknown nothing is deducted; click Sync Order on that order in [Orders](Orders) to get it.

A second row shows **Total cost (CNY)** and **Gross profit (CNY)**. Total cost adds up the cost of the cards sent for orders counted in sales, using each card group's **unit cost at the time the card was sent** (see [Card Inventory](Card-Inventory#unit-cost)); cancelled and fully refunded orders are not included. Only batch-data and API cards record a cost; text and image cards and orders without a cost count as zero cost. Missing or wrong costs can be added or corrected in the inventory records of [Card Inventory](Card-Inventory), and the statistics follow. Gross profit = sales amount − total cost. The hint under Total cost shows how many orders carried a cost.

Below the cards you get a **daily trend chart** and a **daily detail table** (order count, sales, received, refunded). The empty state means no shipped, completed or cancelled orders exist in the range.

The daily trend and account trend share smooth curves, gradient fills, responsive axes and tooltips. On narrow screens the axes use compact labels, and the tooltip shows the full date and amount.

**Sales by account** compares daily sales, received payments or refunded payments over the same date range. Choose one metric to compare accounts. Overlapping zero-value segments share a gray line. The tooltip shows the account, metric and amount. Select an account in the legend to hide or restore its line.

## How amounts are calculated

- Amounts are summed in integer **cents** (no floating-point accumulation) and only converted to yuan for display, so totals and the daily table always agree to the cent. A third decimal place, if the platform ever sends one, is rounded half-up to the cent.
- A single order amount must be between 0 and **¥10,000,000**. Orders whose stored amount is malformed or above that limit (for example a bad value written by an older version) are **left out of every figure** and are not counted as orders, so one corrupt record can no longer inflate "Refunded payment". New amounts above the limit are rejected when an order is edited, imported or synced.

For revenue, status and product distribution use the [Dashboard](Dashboard).

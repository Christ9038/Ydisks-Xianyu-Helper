# Orders Guide

[中文](订单管理.zh-CN) | English

## View and filter orders

1. Open Orders in the sidebar (the page title is “订单中心”, Order Center).
2. Use status tabs for All, Processing, Shipped, Pending Shipment, Completed, Cancelled, or Refunding.
3. Filter by a specific Xianyu account.
4. Search in the search box (placeholder “搜索订单号/商品/买家...”). Besides order ID, product, and buyer, it also matches product ID, receiver name, and phone number.
5. The list shows 20 orders per page. The icons on each row are, in order: view on Xianyu (opens the Xianyu order page), view details, edit order, sync order, and delete order; a refresh-list button sits at the top right. Pending-shipment orders also show Deliver Now, and unpaid (Processing) orders also show Change Price. Orders whose paid amount has not been fetched yet show “待获取” (pending).

## Sync orders

Click Sync All Orders to fetch Xianyu orders. It reads the Xianyu sold-order list for the account chosen in the account drop-down (all enabled accounts of the current user when none is chosen; disabled accounts are skipped automatically without calling the platform); the status tabs do not narrow it. If a sync for the same scope is still running, clicking again joins it instead of starting another. Bulk sync does not read each order’s details; information the list does not provide, such as the specification, is filled in by Sync Order or on demand when automatic delivery is prepared. Sync only handles orders placed in the last 60 days, because Xianyu’s seller order list does not return full history. After a complete successful sync, local orders from that period that no longer exist on Xianyu are marked deleted; older local orders are neither updated nor deleted by sync, so delete them manually if you no longer need them. When a personal account without seller-workbench access receives an explicit permission-denied error, the helper falls back to the standard sold-order interface and remembers that account in memory (subsequent syncs skip the denied merchant endpoint, read at most 10 pages per run (reaching the cap ends the run normally), and stop immediately on risk control); because the standard list does not return full order history, the fallback path skips missing-order soft deletion so older local orders are preserved. When an order that was locally awaiting shipment or shipped turns out to be successful during a sync and was confirmed within the last 72 hours, the confirmation time is recorded (same rule for both order interfaces) so features such as auto rating can act on it; historical orders seen for the first time are not backfilled. Review the message (for example “订单列表同步完成，发现 N 个新订单”, with “恢复 X 单，修正 Y 单” appended when orders were restored or corrected) and any partial failures — the message lists the failed accounts or orders with reasons; handle them by checking account login state, network, and order data. The page waits about 90 seconds; after that it reports that the sync is still running in the background, already-synced orders are shown, and you should refresh later.

When two accounts in the same system trade with each other, the order belongs to the seller account only. Receipt-confirmation and review reminders received by the buyer account do not create an order record, and an order previously recorded under the buyer account is reclaimed when the seller account syncs. It is not moved automatically when it has an unresolved reconciliation record, is already marked as shipped by the system or as review-requested, or the seller account already has execution records for it; those stay in the failure list.

## Reassigning a mis-attributed order

When an order was recorded under the wrong account of the same user (for example, it was already delivered by that account), the seller account's sync keeps reporting “订单归属待核验……未自动迁移” and deleting the order does not clear the conflict. Fix it from the order details instead of editing the database:

1. Open the order's details. In the **归属复核** (ownership review) section, choose the real seller account and click **确认改挂到该账号** (confirm reassignment), then confirm the dialog. This only records your confirmation; it sends no platform request and does not move the order yet.
2. Run **Sync All Orders** for that seller account. Only when Xianyu's sold-order list for that account returns the order is it moved; the sync message counts it among the corrected orders and the row reads “已按人工确认改挂到本账号”. The confirmation is used once. Sync only reads orders placed in the last 60 days, so an older misassigned order cannot be moved (nor reclaimed automatically between accounts); delete it manually if you no longer need it.
3. The order keeps its system-shipped mark, shipping times, and review-request count, and its old chat is cleared. Automatic delivery and the pending-shipment fallback do not deliver it again, and the old account's unfinished runs are stopped. Cards the old account sent stay in the order's delivered-cards list, labelled with the sending account.
4. If cards were in fact never received, use Deliver Now → full delivery; because the order was delivered before, you must confirm a second time.

The reassignment is still refused while the order has an unresolved reconciliation record or the seller account already has execution records for it. If the order changes after you confirm (for example, it is synced or edited again), the failure list shows “改挂确认已失效，请在订单详情重新确认”; confirm again. You can revoke a pending confirmation from the same section. Deleting either account removes the confirmation. Endpoints: `POST`/`DELETE /api/v1/orders/{order_id}/ownership-approval` with body `{"target_cookie_id": "..."}` for `POST`.

Use Sync Order on one order to fetch it again through the order-detail interface (quantity, specification, amount, status, and so on). Sync does not replace paid-delivery rules; rules still match by account, product, and specification.

## Completed orders with a refund

When a buyer is refunded after confirming receipt, Xianyu keeps the order as completed and only labels it “交易成功，有退款” (completed, with a refund) in the order details. This system also keeps it Completed and shows “已退款 ¥amount” (refunded) below the status, or “有退款” (has a refund) when Xianyu gives no clear amount.

- The label and amount come from the order details, so click Sync Order on that order to get them. Sync All Orders does not read each order's details: it neither fills in the amount nor clears an existing label.
- Once an order has the label, syncs keep the paid amount already recorded so the refund is not deducted twice; you can still change it in Edit Order. If a later sync cannot find one clear refunded amount, the label changes to “有退款”.
- [Sales Statistics](Sales-Statistics) and the [Dashboard](Dashboard) deduct the refunded amount; an unknown amount is not deducted.
- If you change an order that has the refund label to Cancelled, later syncs keep Cancelled, even if Xianyu reports it as Refunding. A Cancelled status written by a sync, and orders without the label, still follow Xianyu and change back to Completed.
- The first time the label is found, a [Refund notification](Notification-Events) is sent. Labelled orders, including partial refunds, no longer get automatic red-flower or review requests.

## Manual delivery

Only orders in Pending Shipment status can be shipped manually (Deliver Now is on the list row, in the order details, and on the order card at the top of a chat). Click it and choose one method:

- **Change Xianyu shipping status only:** sends no card and deducts no inventory; it only marks the Xianyu order as shipped. Use this when delivery happened elsewhere and the platform status was forgotten.
- **Full delivery (match and send cards):** matches automation, obtains cards, sends them to the buyer, and changes the shipping status; this confirm-shipment is not limited by the account’s auto-confirm-shipment switch or by the rule option that confirms shipment after delivery by an agent or the API. The order’s account must be running online, not paused, and enabled, and the order needs a product ID, chat_id, and buyer ID. Use it only when no content has been sent and the status has not been changed.

If you are unsure whether a card was already sent, inspect chat history, inventory changes, and automation exceptions before choosing full delivery. When the order is already marked as shipped by the system or has delivered-card records (including cards sent by another account before a reassignment), full delivery first asks you to confirm again and does nothing if you cancel. Manual shipping through the API accepts at most 20 orders per request; once an account hits platform verification or its login expires, its remaining orders are skipped, so fix the account and submit them again. If the order already has a successful delivery-content snapshot but the Xianyu status was not synced, the system tells you to choose “change Xianyu shipping status only”.

When an external system has already delivered the content, it can call `POST /api/v1/orders/{order_id}/confirm-shipment` to queue the confirmation instead of using the page. It respects the account's Automatic Shipping Confirmation switch and never sends cards. See [Admin API](Admin-API).

## Resending a missed review gift

Review gifts are sent when the seller account receives Xianyu's "有新交易评价" (new review) system card. If the buyer has reviewed but the rule log has no Buyer Review entry and the gift was not sent, the card was not received or not recognized (for example the account was offline when the buyer reviewed). Check the runtime log first:

- "收到买家评价系统事件" (review system event received) means the card arrived; look at the rule log for why it was skipped.
- "收到疑似评价卡片但未识别为买家评价" (suspected review card not recognized) means a card arrived but did not match the known protocol. The line includes `reason` (`missing_review_key`: no review marker, `other_rate_key`: a different rating marker, `not_system_message`: flagged as ordinary chat, `buyer_role_copy`: this account is the buyer, `role_conflict`: contradictory roles) and `update_key_shape` with chat and order numbers removed; include them when reporting an issue.
- Neither line means the card never reached the account.

When reporting a missing or very late gift, include these log lines around the order number:

- "评价赠品未执行" (gift not executed): `stage` and `reason` show where it was skipped (no matching rule, event already handled, account paused, and so on). `no_matching_spec` means the rule has no gift for the order's specification; `order_has_spec=false` means the local order has no specification, so sync that order first.
- "评价赠品开始执行", "评价赠品动作已延期", "评价赠品动作执行完成": the gift actually running (started, delayed, action done).
- "评价赠品延迟动作开始执行": `lag_seconds` is how late the delayed action ran; more than 60 seconds is logged as a warning.
- "自动评价本轮开始/结束" and "自动评价订单处理完成": compare auto-rating timing with the gift.

To send the gift anyway, open the order's details. Completed and shipped orders have a **评价赠品** (review gift) section; click **补发评价赠品** (resend review gift) and confirm. It runs the account's enabled Review Gift rules once for the order and records the review time, so timed review reminders stop for that order. It shares duplicate protection with the review card: the same rule never sends twice for the same order, even if the review card arrives later. If the rule has no gift for the order's specification, the reason is shown and nothing is sent or recorded; add the gift or sync the order, then resend. If the last attempt failed because it was definitely not sent, the system retries it automatically and the button reports that instead of sending again.

The order must be completed or marked as shipped by the system, belong to an online, enabled, unpaused account, and have a product ID, chat_id, and buyer ID. No Xianyu platform request is made except the chat messages that deliver the gift. Endpoint: `POST /api/v1/orders/{order_id}/review-gift` (no body); 409 means already sent, retry pending, or not eligible, and 422 means no enabled Review Gift rule matches.

## Changing the price of an unpaid order

Only orders the buyer has not yet paid for (status Processing in the list) can be repriced. Click **改价** (Change Price) on the row, enter the new **order total in yuan**, and confirm; the app then calls Xianyu's seller price-change endpoint.

- The amount must be greater than 0 with at most two decimals (for example `8.8` or `8.80`; a leading `¥` is accepted). Shipping is fixed at 0; it cannot be changed separately.
- The order must belong to one of your accounts. Paid, shipped, cancelled, and other non-unpaid orders are refused with "仅未付款订单可以改价" (only unpaid orders can be repriced). The local status can lag behind Xianyu: if the buyer just paid and the list has not synced yet, the platform rejects the change, the dialog shows the platform's reason, and the local amount is left unchanged.
- A submitted price change cannot be undone from the page; reprice the same order again to adjust further. Each click on 确认改价 (Confirm) sends exactly one platform request, failures are never retried automatically, and the page blocks duplicate submits until the request finishes.
- On success the order amount is updated to the new price and the list refreshes. If Xianyu accepted the change but writing the local amount failed, the dialog says "请勿重复改价，同步该订单即可校正" (do not reprice again; sync the order to correct it) — use the per-order Sync button to pull the real amount back from Xianyu.
- Repricing does not trigger automatic delivery, bargain-free-group, or confirm-shipment; after the buyer pays, delivery is still driven by the original WebSocket payment message. If the account login is expired or risk control interrupts, the change fails with a reason; restore the account login first, then retry.

The endpoint is `POST /api/v1/orders/{order_id}/adjust-price` with body `{"price": "8.80"}`.

## Edit and delete

Edit Order can correct status (Processing, Pending Shipment, Shipped, Completed, Cancelled, Refunding), buyer ID, paid amount (a non-negative number up to ¥10,000,000; larger values are rejected, and the same limit applies to order imports and sync), receiver name, phone number, shipping address, and product title. Order IDs cannot be changed in the page. Deleting asks for confirmation and is a logical delete (order history is kept for automation audit); before deleting, confirm the record is not needed by automation, statistics, or after-sales handling.

## Delivered cards

Order details include a **Delivered cards** section listing the cards sent for that order (from the card sales ledger), shown in plain text with a copy button; records whose delivery result is uncertain are tagged “待核对” (to verify), and cards sent by another account before the order was reassigned are labelled with that account. Content is read on demand and returned with `no-store` caching; only the owner can see it. With no records it shows “暂无自动发货卡密记录” (orders from before the upgrade, manual delivery, or non-card delivery produce no records — the UI hint text). See [Card Inventory](Card-Inventory).

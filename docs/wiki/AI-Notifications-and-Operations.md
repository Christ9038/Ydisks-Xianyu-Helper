# AI, Notifications and Operations Guide

[中文](AI、通知与运维.zh-CN) | English

## Configure the AI service

The system-level connection is configured under System and AI and can be changed only by an administrator:

1. Choose the interface protocol (OpenAI-compatible or Anthropic, see [System and AI](System-and-AI)). For OpenAI-compatible, enter the API base URL, such as `https://api.openai.com/v1` or the Qwen-compatible endpoint `https://dashscope.aliyuncs.com/compatible-mode/v1` (used when the field is empty). Enter the version root, not `/chat/completions`.
2. Enter the API key and click Read Models. If the service does not support model listing, enter the model name manually.
3. Click Save All Configuration. The API key is stored as a sensitive field; still restrict database and administrator access. You can also click Test connection first to verify the URL, key and model.
4. Open Account Management and click the AI Settings icon on the target account to open the AI Assistant Settings dialog.
5. Enable automatic AI replies and choose the working mode: Bargaining Only (default), or Full Service, which also answers consultation, shipping, and after-sales messages. Under Bargaining Strategy set the maximum discount percentage (0–100%), maximum discount amount (yuan, not below 0), maximum bargaining rounds (1–10), and the custom prompt (shop rules in Full Service mode), then save.
6. Test with a realistic but low-risk bargaining conversation. Confirm amount limits and wording before enabling a production account.

In Bargaining Only mode AI handles buyer bargaining messages; in Full Service mode it also answers other messages, but discount, refund, and compensation promises are still forbidden outside the bargaining flow and the buyer is referred to a person. Shipping or postage amounts are not treated as bargaining. Each product can override the account switch (Inherit, Force Enable, or Force Disable) and carry up to 12,000 characters of product-specific reference material; open it from the AI Customer Service entry in Product List (a table column or a card button). That material is treated as facts only and cannot override shop rules or price limits. A maximum discount percentage or amount of `0` forbids that type of discount; once a buyer exceeds the maximum bargaining rounds the AI stops discounting and only politely says the price will not go lower; if the AI names a price below the floor derived from the discount percentage and amount, the system replaces the reply with a safe one; keep bargaining rounds conservative. Prompts should define product boundaries, forbidden promises, tone, and when to hand off to a person. Do not put Cookies, passwords, complete private order data, or other secrets in prompts.

There is also an "auto-apply AI quote price change" switch (it requires automatic AI replies to be enabled and is turned off together with it): once the AI has named a clear price and that reply has been sent to the buyer, an order for that product placed within 30 minutes has its pending-payment price changed automatically; only valid quotes already sent to the buyer are used. Quotes are per unit and are multiplied by the purchased quantity; if the quantity is not known locally the order details are fetched once (and once more about 2 minutes later after a temporary failure), and if it still cannot be confirmed the price is left unchanged and a manual-intervention notification is sent. While automatic AI replies are enabled, the fixed price-change rules under Automation Rules cannot be enabled at the same time, and saving reports the conflict. Keyword replies still take priority over AI.

The “向 AI 提供买家订单阶段” (provide the buyer's order stage to AI) switch is off by default and requires automatic AI replies. When on, the AI knows whether the buyer has no order for the current item, has ordered without confirmed payment, has paid, or whether the order is shipped, completed, in refund, or cancelled, so shop rules can say things like “only give the usage tutorial after the buyer has paid”. Only local order records are read (up to the 3 most recent); no platform request is made for this, so the stage may lag. Order numbers, amounts and shipping details are never given to the AI. If the lookup fails the AI still replies and is told the stage could not be determined and that it must not assume payment. A prompt rule is not a hard gate and the model can still get it wrong; content that must only be released after payment (card codes, tutorial links) should keep using paid automatic delivery. With the switch off the AI prompt is unchanged.

## Configure notifications

On phones, each channel card shows the name and subscriptions above its actions. The editor keeps its save controls visible while the form scrolls.

1. Open Notification Settings. Configure system SMTP when using email. Email inherits system SMTP by default; enable Use Independent SMTP when another sender is required and fill in the complete independent configuration.
2. Click New Channel and choose Bark, DingTalk bot, Feishu bot, WeCom bot, Telegram, email, custom Webhook, or Agent event (Agent 事件). Enter the address or token required by that channel; the fields of each channel are listed in [Notification Events](Notification-Events).
3. Select events. Selecting none means all events. The four automation categories—拍下改价 (price adjustment after order creation), 付款发货 (paid-order delivery), 评价赠品 (review gifts), and 求评价 (review requests)—can now be disabled independently. Other options are 掉线通知 (offline), 恢复通知 (recovered), 禁用通知 (disabled), 风控验证 (security verification), 续期通知 (renewal), 手动发货结果 (manual delivery result), 需要人工处理 (manual intervention required), 退款通知 (refund), 人工客服 (human agent requested by a buyer keyword), 新消息 (new buyer message), 违规通知 (violation detected), and 系统错误 (system error); when each fires is described in [Notification Events](Notification-Events). Two further categories, 未回复消息 (unanswered message) and 批量发布 (bulk-listing batch), are delivered only to "Agent 事件" channels; see [AI Agent access](AI-Agent-CLI).
4. Save and click Test on the channel row. Confirm delivery in the target channel.
5. In the same dialog, below Enable channel, tick the accounts to bind under **Bound accounts** (all accounts are pre-ticked for a new channel). Only bound accounts send notifications through this channel; the selection is the same data as Account Management → Edit → notification channel binding, so changing either side updates the other. If the accounts fail to load, saving leaves the existing bindings untouched and you can retry.

When editing an existing channel (Bark, DingTalk, Feishu Webhook, WeCom, custom Webhook, Agent events or Telegram), you can change its notification events, name, or enabled state and save without re-entering anything: the saved addresses, keys and tokens stay on the server and are never sent to the browser. To replace the settings, choose **Reconfigure <channel type>** and enter the full new configuration; **Keep existing configuration** switches back. Changing a channel's type always requires entering the new type's configuration. Email channels keep their own rule: the saved SMTP settings are retained and only the recipient is edited.

After choosing Feishu bot in New Channel, the name, notification content and enabled state are identical to every other channel; only the **connection method** differs: **Webhook link** (enter the custom bot Webhook address, the default) or **QR authorization** (scan with Feishu to create a Feishu app bot automatically; the app bot sends notifications to the authorizing user as a direct message, no keys to type). Once the QR code is generated the name and notification content are locked, and after a failure or expiry you can adjust them and retry. The Bound accounts selection is shared by both connection methods and is applied when the QR authorization succeeds. A channel created by QR is edited from the list like any other channel (name, notification content, enabled state); the app credentials stay on the server, are never shown and are never overwritten by an edit. To switch the authorizing account, create a new channel with QR authorization again, which updates this channel. Leaving the notification content empty means all events.

A test notification verifies only channel configuration. Automated task notifications additionally require the account binding and the corresponding automation event filter. Automation results send when a task reaches completed, failed, or manual-review status (manual review sends a "manual handling required" notification, which channels subscribed only to the matching automation category also receive).

The system SMTP is saved by an administrator under "SMTP mail settings" at the bottom of the Notification Settings page. SMTP authentication prefers `PLAIN` and selects `LOGIN` when the server offers only `LOGIN`. For SendCloud, use `API_USER` as the SMTP username and its `API_KEY` as the password; set the sender email address separately. Use STARTTLS on port `587`, with implicit SSL/TLS disabled (the two options are mutually exclusive in the UI).

Webhook URLs and bot tokens are equivalent to passwords. Do not paste them into screenshots, Issues, or chat. Update and retest a channel immediately after rotating a token.

## Daily checks

Check the following every day or before a major promotion:

- active accounts / total, order count, and remaining card stock on Dashboard (Operations Overview);
- whether "Automation tasks needing manual handling" on the Automation Rules page has pending items;
- whether batch-card inventory is below its safety line;
- whether the latest notification is reachable;
- whether login renewal or security verification needs manual action.

## Troubleshooting order

1. **Account offline:** check whether it is paused, whether its Cookie expired, and whether QR login or security verification is required. Confirm the recovery notification afterward.
2. **Delivery did not run:** check account ownership, product/specification match, enabled rules, card inventory, and automation exceptions. First confirm whether content was already sent.
3. **AI did not reply:** verify the system API URL, key, and model; then verify AI is enabled for the account (and not forced off for the product) and that the message suits the mode: in Bargaining Only mode it must be a bargaining message.
4. **Notification did not arrive:** click Test on the channel, then check the matching automation event filter and account binding. Paid delivery requires the Paid Delivery event; email also requires valid SMTP. If it still fails, inspect logs for notification trigger, queue insertion, and send result.
5. **Database cannot connect:** check `DATABASE_URL`, network/TLS, database permissions, and service logs. Do not delete the database as a repair step.

## Backup and recovery

Back up at least the database, `.env` (especially `XIANYU_DATA_KEY`), and required uploaded resources. To restore on a new machine, restore the database and the same key before starting the service. A different key makes encrypted Cookies, AI settings, and notification configuration unreadable. Disable high-risk automation after recovery and verify each flow with test orders.

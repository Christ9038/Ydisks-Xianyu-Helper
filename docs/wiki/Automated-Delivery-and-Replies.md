# Automated Delivery and Replies Guide

[中文](自动化发货与回复.zh-CN) | English

## Four automation triggers

| Trigger | When it runs | Standard flow |
| --- | --- | --- |
| Price change for unpaid order | A buyer’s unpaid order card arrives | Match product/specification → change to target price → optionally send a reminder. |
| Paid delivery | A payment system card arrives | Match product/specification → send cards → confirm shipment only when the account setting enables it. |
| Review gift | A review system card arrives | Match product/specification → send gift cards. |
| Review reminder | A scheduled scan finds an unreviewed order (timed from shipment or receipt confirmation) | Wait until the threshold → send the enabled review messages in order. |

System notification cards enter automation decisions only. ordinary buyer messages go through keyword replies, Agent replies (enabled in the Agent Reply tab), AI replies, and default replies in that order.

Payment reminders, successful bargaining cards awaiting shipment, and review reminders can use different system-message formats. The system recognizes their transaction semantics. Ordinary buyer chat does not trigger transaction automation. Result notifications are sent when the account has a bound channel whose event filters include the corresponding automation category, and the automation reaches completed, failed, or manual-review status.

Account-level automatic reviews and daily refresh are separate from the order rules above. Configure them under Account Management → Automatic Reviews and Daily Refresh; see [Chat and Account Automation](Chat-and-Account-Automation).

The Automation page (自动化规则) has five tabs: Trade Automation (交易自动化), Keyword Replies (关键词回复), Account Default Reply (账号默认回复), Item First Reply (商品首次回复) and Rule Log (规则日志). The four triggers above are created on the Trade Automation tab with “New automation” (新建自动化). The form also has a Priority field (a smaller number wins; for the same account, product and trigger only the highest-priority rule runs, and when a product-level rule exists the account-level rule does not apply) and an Enable rule switch.

## Configure unpaid-order price changes

1. Click New automation, choose Unpaid Order Price Change, select the account and linked product, and enter the target price (CNY, 0.01–1000000, at most two decimals).
2. Optionally enter the “remind buyer after price change” text; blank means only change the price.
3. Save and enable the rule. It applies only before payment. Paid or closed orders and platform-rejected changes are recorded as failures.

## Configure paid delivery

Prerequisites: the account is online, Automatic Delivery is enabled for the account, the product is synced, and an enabled card group has sufficient inventory. The separate Automatic Shipping Confirmation setting controls whether the platform order is marked shipped.

When the synced conversation confirms your account is the buyer for that product, the helper skips the WebSocket payment event before matching delivery rules. The automation audit records the buyer-role check.

1. Open Automation → Trade Automation, click New automation and choose Paid Delivery.
2. Set a rule name and select the target account and product. For products with specifications (the multi-spec status comes from the Xianyu item and cannot be changed here), fill in the spec names and spec values (multiple SKUs joined with “；”, with values in the same order as the names; every row of a rule must use the same name order, but it does not have to match the order shown in the order, as long as every name and value is the same) for each specification that needs delivery. The account can also be left empty: such a rule applies to every account you own and can match products by “product name contains” (case-sensitive, surrounding whitespace ignored) plus an explicit single-spec or multi-spec condition, or keep selecting specific products. Precedence is: rules for a specific product > name-matching rules > confirmed all-products fallback rules; within one scope the priority number and rule ID still decide. Matching uses only local product and order facts; missing facts are never guessed and no platform request is made. An account-less “auto price change for unpaid orders” rule is mutually exclusive with the account’s AI bargaining, just like an account-bound one. If you leave the product empty to create an account-level rule, you must tick “I confirm this delivery content applies to all products of this account”; without it the rule is not used as a fallback when a product has no rule.
   - When you select a multi-spec product in a paid delivery or review gift rule, the helper reads that product's specifications from Xianyu once and adds one row per specification, so you only choose the delivery content. With more than 100 specifications no rows are added; pick one from the “商品规格” (product specification) drop-down in each row instead. You can always switch to manual entry. A specification whose name or value contains symbols such as colons or commas that could make it differ from the order is not filled in; enter it manually as shown in the order details.
   - Opening a saved rule does not read from Xianyu. Click “从闲鱼读取规格” (read specifications from Xianyu) to read once more; it only adds missing specifications and leaves existing content unchanged. If the category cannot be edited on the web, a security check is required, or the login has expired, the reason is shown and you can enter the specifications manually. After a security check or an expired login, automatic reads stop for that account until a read started from the button succeeds. If an existing specification differs from Xianyu only in the order of its names, it is treated as the same specification and no duplicate is added.
   - On save, specifications without delivery content are listed for confirmation. If you confirm, those rows are not saved and this rule does not deliver automatically for them.
3. Click Add delivery content, choose the delivery method (card inventory or delivery template), choose the card inventory (or click “+ New card” to create one in place — it is selected automatically once it is ready for automatic delivery; an API card whose configuration is not ready is created but not selected) and set quantity per item (1–100). A specification can have several contents, all sent in order after payment.
4. To override the card’s default delay, tick “Override default card delay” and enter seconds (0–3600); otherwise the card’s default delay is used.
5. Tick Enable rule and save.
6. Use a test order to verify card content is sent and inventory is deducted correctly; if Automatic Shipping Confirmation is enabled for the account, also verify that the platform status changes to shipped afterward.

For result notifications, bind a notification channel to the account and select the corresponding automation category in the channel’s events. Quantity per item is multiplied by the order quantity; do not enter the per-order total as the per-item quantity.

### Confirm shipment after an agent or the API has delivered

For digital goods where you first collect details from the buyer and an external agent then produces the content. The flow is: the buyer pays → a guide message is sent and shipment is not confirmed → the buyer provides the details → the agent delivers → the helper confirms shipment.

1. Prepare the guide message in [Delivery Templates](Delivery-Templates), for example “please send me your requirements”.
2. Select that template in a Paid Delivery rule and tick “由 Agent 或 API 交付后再确认发货” (confirm shipment after delivery by an agent or the API). It is off by default, which keeps the previous behavior.
3. Enable Automatic Shipping Confirmation in Account Management. While it is off, shipment is not confirmed even after delivery.
4. Confirm after delivery in either way: a custom agent (protocol v1) returns `confirm_shipment` in its response (see Agent reply), or another system calls `POST /api/v1/orders/{order_id}/confirm-shipment` (see [Admin API](Admin-API)).

Before confirming, the helper checks all of the following and does not confirm if any of them fails:

- The order belongs to the account, is currently paid and pending shipment, and has an amount above 0.
- A bargain order has reached the pending-shipment stage; this path never calls skip-group-buy.
- The account is enabled and Automatic Shipping Confirmation is on.
- The content the payment rule should send has been sent. While it is still being sent (including delays set in the rule), the helper checks about every 2 minutes until sending ends; if it is waiting for manual review, shipment is not confirmed and a manual handling notification is sent; a delivery you terminated after checking no longer blocks confirmation.

The request is stored in a local queue, normally runs within seconds and survives a restart; while automation is paused for the account it waits until the pause ends. If the account is disabled after queuing, the request is kept and continues once the account is enabled again; if Automatic Shipping Confirmation is turned off after queuing, shipment is not confirmed and a manual handling notification is sent. Repeated requests for the same order confirm only once. An explicit platform rejection is retried automatically, up to 5 attempts in total, and then goes to manual handling with a notification. If the platform result is uncertain, or the service stops while waiting for it, nothing is retried automatically: the task is listed under “需要人工处理的自动化任务” (automation tasks needing manual handling), with the order ID in the reason, and you are notified. Check the order on Xianyu first, then click “忽略” (dismiss) if it is shipped or “重新入队” (requeue) if it is not; until then new confirmation requests are rejected. An order that never receives a confirmation request stays pending shipment and must be shipped manually.

When the shipping confirmation proof is “Card/template full text”, nothing is attached in this flow because the agent's text is not written to delivery records; “Fixed text” and “None” work as usual.

## Configure review gifts and reminders

Review gifts use the same configuration pattern as paid delivery, with Review Gift as the trigger. Use a separate card group for gifts so inventory and replenishment remain easy to audit. A rule sends only the gift that matches the order's specification; delays and card-group status of other specifications do not affect the order. If no gift matches, nothing is sent, the rule log records a skip with the reason, and the once-per-day allowance is not used. A rule that covers all products and has no specification on any gift sends for orders of any specification. If a buyer reviewed but no gift was sent, see [Resending a missed review gift](Orders#resending-a-missed-review-gift).

To configure review reminders:

1. Click New automation, choose Review Reminder, and select account and product.
2. In the "求评价计划" (review plan) section choose the "计时起点" timing start (after shipment, or after the buyer confirms receipt), then set the wait hours (default 72; 0 sends on the next scan, about one minute after the timing start, which can serve as a "please confirm receipt" reminder right after shipment), hours between reminders (default 24), and the maximum number of reminders (default 1).
3. Set "仅处理最近 N 小时内发货（或确认收货）的订单" (only process orders shipped or received within the last N hours). Orders whose timing start is older than this window are never reminded, so re-enabling a rule after a pause does not message old orders. The default is the time needed to finish all reminders plus 24 hours, and it is never below the first wait time.
4. Enable and fill in the messages to send: lead-in, review text for the buyer to copy, and copy hint (at least one; see [Chat and Account Automation](Chat-and-Account-Automation)), then save and enable the rule.
5. Use a test order to confirm that no message is sent early and that reminders stop at the maximum.

Before every send the helper re-reads the latest local order state. If the order is cancelled, refunded successfully, labelled as having a refund (including a partial one), or its state cannot be confirmed, or if its account, buyer or conversation no longer matches the task snapshot, no review reminder is sent. Orders in refunding or partial-shipment states keep their existing behavior.

### Once per buyer per day

Review Gift and timed review-reminder rules each have a **同一买家每天只发一次（北京时间）** (once per buyer per day, Beijing time) switch, off by default. It is counted per account, buyer, rule type and Beijing calendar day; gifts and reminders are counted separately.

- Review gift: the first order reviewed that day gets the gift. Reviews of the same buyer's other orders that day are logged as skipped and are not sent later. **补发评价赠品** (resend review gift) in order details is not limited.
- Review reminder: the buyer's other due orders wait until the next day without counting as an attempt; orders that fall outside the lookback window are never reminded. Widen the window if one buyer places many orders in a day.
- The slot is taken when the rule starts for an order, so a delayed action that crosses midnight still counts for the day it started. If that order fails to send, it retries itself; the slot does not move to another order.
- If an event has no buyer ID, the limit cannot be applied and it is sent as usual.

## Exceptions and manual delivery

The exception area of Automation lists actionable runs and delayed tasks. Check the order, inventory, chat history, and failure reason before using the matching action ("已执行，继续下一步" continue, "未执行，安全重试" safe retry, "终止" cancel; delayed tasks: "重新入队" requeue, "忽略" dismiss). If delivery status is uncertain, do not retry immediately; duplicate cards may be sent.

Runs whose rule was removed together with its product stay in this list, marked “规则已随商品删除”, and can only be cancelled ("终止"); ship the order manually if it still needs delivery. Once every such run of the rule is handled, the rule is purged and its card groups can be deleted.

For a manual resend, locate the order in Orders, confirm buyer, product, and delivery history, then use manual delivery/resend. Record the reason and check inventory afterward.

Paid delivery is normally triggered only by the platform's paid system message. If that message is lost, or the order fails during preparation (not even leaving a run record), the order stays in pending shipment forever. The scheduler scans for such orders once a minute, but waits until the local pending-shipment fact has been observed for at least two minutes before re-triggering delivery from status; this lets the real-time paid card establish its run first. Bargain free shipping is a separate account-level switch: the “I have made a small cut, awaiting completion” WebSocket card may call free shipping only when that switch is enabled; the later “successful cut, awaiting shipment” card then sends delivery content, followed by ordinary confirmation shipment if enabled. The fallback never calls free shipping. It may recover a bargain order only after the successful free-shipping stage has been recorded. Once an order has any `order_paid` run it is no longer picked up, and further handling goes through the failed runs in the exception area. Two fallback triggers for the same order are at least 10 minutes apart. Each scan round triggers at most 20 orders within a shared 30-second budget (the rest wait for the next round), and a run is resumed at most 5 times. Unfinished pending-shipment runs are resumed as well, but only idempotent `confirm_shipment` tail actions that never contact the buyer are allowed. Set `XIANYU_PENDING_SHIP_CATCHUP` to `0` to disable both fallback paths.

## Keyword and default replies

In Automation → Keyword Replies tab, select an account, click Add keyword (新增关键词), and save. Keyword rules apply to ordinary buyer messages.

- **Expressions:** one rule can hold several expressions that share the same reply; any one matching triggers it. In contains mode, an expression may also list several candidate words separated by `|`, commas, or line breaks.
- **Match mode:** choose Contains or Regular Expression. Regular expressions use Go/RE2 syntax and ignore case; the page pre-checks them and the server validates them again on save.
- **Products:** a rule can be linked to several synced products. Leaving it empty makes it an account-level rule.
- **Reply type and content:** choose Text or Image, then enter the reply text or the reply image.
- **Notify a human on match (命中后通知人工):** when ticked, a matching buyer message still gets the rule's reply, and you are also alerted through the "Human agent requested" notification category (`chat_manual_requested`); the conversation then enters the account's manual takeover pause (see [Account Management](Account-Management)). Use it for keywords such as "转人工" (transfer to a human) or "人工客服" (human agent); at most one notification per conversation every 10 minutes.
- **AI-triggered human request (account AI settings):** the AI settings dialog has an “AI 判断需要人工时通知我” switch (off by default, requires AI reply to be on). When on, the AI is told to append an internal marker (removed before sending, the buyer never sees it) when the buyer explicitly asks for a human, the question involves after-sales, refunds, complaints or disputes, or the answer cannot be confirmed from the known information. The AI reply is still sent as usual, and you receive a notification titled “AI 判断需要人工客服” in the same “Human agent requested” category (`chat_manual_requested`), and the conversation enters the manual takeover pause. It shares the 10-minute per-conversation limit with keyword notifications, works alongside keyword rules, and is not sent if a human has already replied in that conversation. It applies to the built-in AI reply only; external Agent replies do not support it yet.

Default replies are the last level of the current production chain: keyword reply first, Agent reply second (when enabled), AI reply third, and default reply last; the item first reply is sent on its own before this chain. By default AI handles bargaining only (the account AI setting “Bargaining only”); when the account’s AI mode is Full Service, it also answers ordinary consultation, shipping, and after-sales messages that no keyword rule matched. A product can also force AI on or off (see [Product Management](Product-Management)). If AI is disabled, lacks an API key, does not apply to the message, has no usable result, or fails, the system continues to the default reply. The account default reply is maintained on the Account Default Reply tab (button “Edit default reply”) and has an enable switch, text, an image, and “send the default reply only once per conversation”. A product-specific default reply takes precedence over the account default. Agent reply configuration is described in the next section.

## Agent reply

The Agent Reply tab of Automation forwards buyer messages (text or image) that match no keyword to your own external HTTP agent and sends the agent's text or image replies back to the buyer. Priority: keyword reply → Agent reply → AI reply → default reply. When disabled or unconfigured, behavior is unchanged; if the agent returns `handled:false`, the first request fails, or the whole-turn time limit expires before the agent has taken over, AI and default replies take over.

Protocol choice: the tab has a **Reply protocol** selector grouped into "Agent platforms" (Dify, FastGPT, self-hosted v1) and "direct model". `v1` (default, all existing settings) is the self-hosted Agent protocol below. OpenAI-compatible and Anthropic call a model API directly instead (no workflow; AI reply itself supports both too) (address = Base URL, token = API Key, plus model name and optional system prompt; Anthropic defaults to `claude-opus-5-5`). In these two modes every buyer message makes one single request: no polling, no chat history, at most one text reply, and the buyer's image is attached (plain-text retry once if the endpoint rejects images). Failures, refusals and empty answers fall through to AI and default replies; order stage (if ticked) and the current item (ID, title and listed price from the local item record, as a low-trust fact block) are appended to the system prompt. Test connection sends a minimal `ping` request with a 16-token limit. The v1 details below apply only to the `v1` protocol.

**Dify and FastGPT (workflow agent platforms):** choose `Dify` or `FastGPT` as the reply protocol to connect without writing any code.

- **Custom address:** both cloud and self-hosted work; enter the platform address. Dify cloud: `https://api.dify.ai/v1`; self-hosted: `https://your-domain/v1` (a bare domain is completed to `/v1/chat-messages`). FastGPT cloud: `https://cloud.fastgpt.cn/api` (international `https://cloud.fastgpt.io/api`); self-hosted: `https://your-domain/api` (a bare domain is completed to `/api/v1/chat/completions`, and the helper retries `/v2` if the endpoint returns 404).
- **Token:** the app's API key (Dify: the app's API access page). It is stored encrypted and the page only shows "configured". Newer FastGPT (tested on v4.17.5) uses team-level API keys that are not bound to an app, so write the token as `apiKey-appId` (joined with a hyphen; the app ID is in the app detail URL); an older app-bound key is entered as is.
- **Conversation memory lives on the platform:** the helper sends no chat history. Dify's `conversation_id` is stored per account, buyer conversation and item in the local database (asking about a different item starts a new Dify conversation, because Dify only reads `inputs` when a conversation is created) (cleaned up after 30 days unused; if the platform deleted or ended the conversation the helper retries once with a new one); FastGPT uses a stable `chatId` derived from the account and buyer conversation. System prompt, knowledge base and workflow are configured on the platform, so there is no model name or system prompt field here and no order stage is sent. The current item is forwarded as variables `item_id`, `item_title` and `item_price` (read from the local item record only, never from the platform; fields with no value are omitted): Dify receives them in `inputs`, FastGPT in `variables`. Declare them as optional variables in the app's start node / global variables to route by item; undeclared variables are ignored by the platform. Dify validates `inputs` against the start-node definitions, so declare `item_id`, `item_title` and `item_price` as paragraph / long-text variables (a text-input variable defaults to 48 characters and a number variable rejects the string; titles are cut at 100 characters). Dify reads `inputs` only when a conversation is created, so a price or title changed later is not forwarded within an existing conversation, and the first message after upgrading starts a new Dify conversation once. FastGPT keeps one `chatId` per buyer conversation and sends the current item variables on every request, so its history is shared across items.
- **One request is one whole turn:** each (merged) batch of buyer messages makes a single request and at most one text reply; buyer images are sent with the request and dropped with a plain-text retry if the platform rejects them. The request timeout is the whole-turn limit and also applies to waiting for the response headers, so a slow non-streaming FastGPT workflow is not cut off at 10 seconds ("request timeout" is only used by Test connection). Dify is called in streaming mode so Chatbot, Chatflow and Agent apps all work; if a Dify app has required start-node variables, make them optional or give defaults because the helper only sends the item variables above in `inputs`.
- If the platform errors, returns no text or times out before the helper started sending, AI and default replies take over. When merged buyer messages interrupt a request, the platform may keep a record of the interrupted one; the merged request repeats that text, which does not affect the reply.
- Test connection sends one message `ping`, which leaves a test conversation on the platform.

Protocol v1: the helper POSTs JSON to the configured address with an optional `Authorization: Bearer <token>`. Request fields are `version`, `event` (`message`, `poll`, `ping`), `turn_id`, `sequence`, `account_id`, `chat_id`, `item_id`, `item` (`id`, `title`, `price` from the local item record; only on `message` events when the chat has an item), `buyer` and `message`; response fields are `handled` (defaults to true), `working`, `replies` (each with `text` or `image_url`), `poll_after_ms`, and the optional `confirm_shipment` and `order_id`. While `working` is true the helper keeps sending `poll` events after `poll_after_ms`.

- Request timeout 5–30 s (default 15; it also covers waiting for the response headers, so there is no separate 10-second cutoff), response body at most 256 KiB, whole turn 10–300 s (default 120), poll interval clamped to 1–10 s, at most 60 requests per turn.
- At most 10 replies per turn, of which at most 3 images; once 10 replies have been sent the turn ends without further polling, and an uncertain send result ends the turn without retry.
- Split-message merging: buyers often split one thought into several messages, so the helper waits for the account's "Buyer message merge wait" (see Account Management; default 3 s) and then hands the whole batch to the agent at once. The `message` event therefore gains two optional fields: `messages` (every message of the batch, oldest first, each shaped like `message`) and `replaces_turn_id` (the `turn_id` of an older turn that was replaced **before it had sent any reply**, so the agent can drop that task). The `message` field stays and holds the merged text (several messages joined by newlines), so agents that only read `message` need no change. The helper sends no chat history; keep conversation memory yourself keyed by `chat_id`.
- Replacement rules: if a new message arrives before the agent has produced any reply, the old turn is cancelled and the new turn asks again with all merged messages; if it arrives after the agent has already sent its first reply, the old turn stops between sends and the new turn carries only the new message. Example request after the buyer sent two messages:

```json
{"version":1,"event":"message","turn_id":"t-2","replaces_turn_id":"t-1","sequence":1,"account_id":"acc1","chat_id":"chat-1","item_id":"item-1","buyer":{"id":"b1"},"message":{"text":"这个还在吗\n能便宜点吗"},"messages":[{"text":"这个还在吗"},{"text":"能便宜点吗"}]}
```
- The agent cannot trigger automatic price changes; the token is stored encrypted, the page only shows “configured”, and logs and errors never contain it. A saved token is only used for the address it was saved with: after changing the protocol, host or port you must enter the token again (or clear it) before saving or testing; changing only the path or query keeps the token.
- Confirming shipment after delivery (optional): once the content is delivered, add `"confirm_shipment":true` to the response and the helper queues a shipment confirmation for the order after the replies have been sent. Without the field nothing changes. Account-level, group-level and global v1 agents all support it; Dify, FastGPT and direct model calls have no such field, so use the Admin API instead.

```json
{"handled":true,"replies":[{"text":"Here is the content made for you…"}],"confirm_shipment":true}
```

  - At least one reply must have been delivered in this turn. You can also send the content first and return `confirm_shipment` on its own in a later `poll` response, even when the content used all 10 replies. At most one confirmation is queued per turn.
  - If the buyer sends another message after the content is delivered but before the confirmation, the turn ends. The agent can return `confirm_shipment` in the next turn within 30 minutes to confirm the content already delivered (same buyer and item; lost when the service restarts).
  - `confirm_shipment` must be a boolean; `order_id` may be a string or an integer. If the format is wrong, only the confirmation is ignored and the replies are still sent.
  - If a reply failed, had an uncertain result, or was dropped because of the reply or image limit or an invalid image address, no confirmation is queued and only a log line is written.
  - Without `order_id`, shipment is confirmed only when the buyer has exactly one order pending shipment for the current item; with several orders the helper does not guess and sends a manual handling notification. With `order_id`, that order must be one of this buyer's orders pending shipment for the current item.
  - Return the field only after the final content is delivered, not while asking for details or reporting progress. For setup steps and all conditions see “Confirm shipment after an agent or the API has delivered” above.
- The Test connection button sends a `ping` event with no buyer data.
- Order stage (optional, off by default): after ticking “请求中携带买家订单阶段” in the tab, the `message` event gains an `order_context` field such as `{"orders":[{"stage":"paid","quantity":"1","spec_name":"颜色","spec_value":"红"}]}`, listing up to 3 of the buyer's most recent orders for the current item, newest first. `stage` is one of `created` (ordered, payment not yet confirmed), `paid` (paid, awaiting shipment), `shipped`, `completed`, `refunding` or `cancelled`; `quantity`, `spec_name` and `spec_value` are omitted when empty. An empty `orders` array means the lookup ran and found no order; an absent field means the option is off, the message has no associated item, or the stage could not be determined—it does not mean the buyer has no order. The data comes only from the helper's local order records, may lag behind the platform, and never includes order numbers, amounts or shipping details; `poll` and `ping` events never carry it. With the option off the request body is unchanged.

### A separate Agent per product group

If you sell several kinds of products, group them so each group calls its own Agent or knowledge base:

1. On the Product Management page, create a group and add the selected products to it (see [Product Management](Product-Management#product-groups)).
2. Back on the Agent reply tab, configure each group under **商品分组 Agent** (product group Agents): protocol, address, token and so on, with the same meaning as the account-level settings.

Routing:

- When the buyer's message refers to a product in a group and that group is **enabled and has an address**, the group configuration is used.
- When the group is disabled or has no address, the product is ungrouped, or the message has no product, the account-level Agent configuration is used; if that is not enabled either, AI and default replies follow.
- If the group Agent request fails or does not take the message, AI and default replies follow; the account-level Agent is not tried as well.
- Groups are private to the signed-in user: that user's accounts can share a group, and other users can neither see nor change it.
- Group tokens follow the account-level token rules: encrypted, never shown again, and re-entry required after changing protocol, host or port.

## Item first-reply (greeting)

Rules page → **Item first reply** tab (button “Add first reply”). When a buyer first inquires about a selected item, the system sends one preset text (with an optional image: an image URL or a resource-library image) automatically.

- A rule has a name, enabled switch, reply text, an optional image (URL or image-library picture, not both) and one or more items of the account. Within one account **an item can belong to only one rule** (a conflict is rejected).
- Text may use `{send_user_name}`, `{send_user_id}`, `{send_message}` and `{item_id}`.
- It is sent once per buyer conversation (switching items inside the same conversation does not send it again); sent records can be cleared. If it fails, only a log line is written and the normal reply chain continues. For a conversation that already received it, the account default reply set to "只回复一次" (reply once) yields to it.
- It is skipped while the buyer has a paid order pending shipment for that item, so it does not interrupt a delivery conversation; skipping does not use up the once-per-conversation record. Only local orders are checked, and the message is sent as usual when they cannot be read.

## Rule log

Rules page → **Rule log** tab is an append-only audit of automation behaviour, so you can see whether a delivery happened, what was sent and why something was skipped.

- Filter by status (success, failed, queued, running, skipped, pending manual, cancelled), trigger type and order ID; open an order's **run timeline**.
- Events cover skipping, queueing, run start, action success/failure, final state, free-group result and dead-lettered deferred tasks. Only summaries are stored, never card or message bodies; delivered cards are masked and loaded only on demand.
- Events older than 90 days are cleaned daily.
- When an account hits risk control or its login expires while running a deferred task, all of its deferred tasks, failed-run recovery and pending-shipment catch-up are paused without using up retries and one manual-intervention notification is sent. After a login expiry they resume once you log in again or renewal succeeds; after risk control they resume once credentials change and at least 30 minutes have passed, or after you run an account task manually and the platform does not block it again. If they stay paused after you update the credentials, run an account task manually. Ship urgent orders by hand. Tasks that run out of retries, or whose last attempt was interrupted, move to manual handling and send a notification.
- Runs that need manual attention are listed in the "automation tasks needing manual handling" panel and trigger the separate **Manual intervention required** notification category; enable it in the channel's event filter (existing automation categories keep working).

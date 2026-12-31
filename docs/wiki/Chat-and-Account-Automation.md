# Chat and Account Automation Guide

[中文](在线聊天与账号自动任务.zh-CN) | English

## Online chat

To install a Home Screen app, open the management console over HTTPS in a supported mobile browser and choose **Install app** or **Add to Home Screen**. The icon launches Chat in a standalone window where supported. Sign in as usual if prompted.

Open Chat to see an account tab at the top. Each account has an isolated conversation list and message state. The lower area uses a standard two-column layout: conversations on the left and the current message window on the right.

The **All Accounts** tab combines the local conversation caches of all accounts authorized to the current user, including disabled accounts. Each row identifies its account. Conversations sort by most recent activity, with stable account/conversation tie-breakers; identical conversation IDs from different accounts remain separate. Selection, unread receipts and sends always use the conversation's actual account. Disabled accounts remain read-only until enabled and connected.

In All Accounts, loading more contacts reads one account's next local cache page per click and never refreshes Xianyu accounts in a batch. For a platform refresh, switch to the relevant individual account tab. Live events update the combined list without changing the selected conversation.

Chat supports:

- Contact, avatar, nickname, user ID, product summary, and unread count; conversations are ordered by the last Xianyu message.
- Local cache is read first when opening a conversation, then the Xianyu history API fills missing messages. Older messages and more historical contacts can be loaded at the bottom.
- Text, Xianyu text emojis, and image sending (paste, choose a local file, or pick from the image library); received voice messages can be played in the window. Video sending from the management console is not supported, so no video button is shown.
- Sender labels for the other party and the account owner, with corresponding avatars. Conversations and live messages are isolated between accounts.
- Real-time events through `/api/v1/chat/ws`. After refresh or reconnect, history API data and the local database remain authoritative; the UI does not rely only on messages received while a WebSocket was open.

### Conversation actions

- **Send item**: pick an item card (switch between the buyer's items and your account's items, with search) and send it straight into the chat.
- **Message status**: your messages show sending, failed (with retry), sent-unread and read by the other side.
- **Delete conversation**: clears the chat messages with that buyer from this machine and hides the conversation. Orders, automation and AI memory are untouched, and the conversation reappears when the buyer writes again.
- The search box ("搜索用户、商品或消息") finds users, items or message text, and a toggle switches between all conversations and unread only; paste or choose images to send (up to 10 MB).
- During contact refresh, conversations whose pair does not include this account’s platform user ID are not written to this shop, and any existing same-`chat_id` dirty row under this shop is soft-hidden (so another managed shop’s customer threads are not imported into the current tab).
- Live messages and history pulls block the dirty pattern where a shop rewrites a sibling’s customer thread as “peer = sibling shop”. Normal customer chats on the owning shop, and mutual buy/sell (peer is the other managed shop), are unaffected.

### Item card and order summary

The top of a conversation shows, in one row, the other party's name, an item and order card, and the user note; the card and the note each take half. The row wraps when space runs out, and on a phone each takes its own line. The card shows the item image, title and listed price plus the order status, amount paid and quantity. The listed price and the amount paid are shown separately. "详情" (details) uses the space below only when opened, and expands the order number, item, specification, order and payment times, and the synced receiver name, phone and address; phone and address stay collapsed until you reveal them.

- Orders are matched by the current seller account and the other party; orders whose recorded conversation or item matches come first. When a buyer has several orders you can switch between them, and their amounts and quantities are never combined.
- When the selected order is pending shipment, "立即发货" (Deliver Now) appears on the card and opens the same choice as the Orders page (change the Xianyu status only, or full delivery). Check the order number, item, specification, quantity and amount in the dialog first, because a buyer may have orders for other items. If the selected order is not pending but the buyer has others that are, "另有 N 笔待发货" (N more pending) switches to the first one. The order is read again after delivery and when the dialog closes. See [Orders](Orders.md) for the rules.
- Only data already synced locally is shown; no extra Xianyu request is made. Unsynced fields show "待同步", a missing quantity shows "未知", and the quantity never defaults to 1.
- When the other party is the seller (you are the buyer), "卖家" (seller) appears beside the name and in the conversation list; a buyer gets no label. The role comes from your local items and the item seller ID carried by the conversation; existing conversations get it when the list is refreshed, and no label is shown when it cannot be determined. When you are the buyer, only the item is shown and orders are neither read nor displayed; when the role is unknown and there is no order, no order status is mentioned. The label does not change automatic replies: the item must still be in this account's local item list.
- A buyer's refund request is shown as a yellow notice; when you are the buyer it is an ordinary system message. The notice always says whether a refund can be judged: orders not delivered by an API card and orders without a refund API are marked "无法判断能否退款" (cannot tell whether a refund is possible), and so is a request with no matching order. If the order was delivered by an API card with a refund API, the notice shows the refund API result (refundable, not refundable, cannot decide) and the message it returned. The "去鱼小铺退货" button appears only for a clear refundable answer and opens the order in Yu Xiaopu, where the seller completes the refund by hand. The refund message carries no order number, so the notice always shows it next to a result; results are matched to the refund message that triggered the call, falling back to callback time, and an older refund message never borrows a newer result. A refund message shows up in an open chat as soon as it arrives.

### Official-message recognition

Transaction cards and platform notices must not be handled as ordinary buyer messages. The current protocol metadata rules are:

- `contentType=14`: platform notice;
- `contentType=25`: review reminder after confirmation of receipt;
- `contentType=26`: transaction card;
- sender user ID `1400`: Xianyu’s assistant;
- “new message received”: official-notice placeholder content;
- “Please give them a review~” or its tilde variant: review-reminder summary.

Recognized messages do not enter keyword, default, or AI reply chains. They appear as centered system cards. Cards for a new order, payment, bargain, confirmed receipt, buyer review or refund appear in an open conversation as soon as they arrive, and the order summary is then read again, with no page refresh. They do not count as unread or raise a new-message notification. The payment card itself does not mark the local order as pending shipment: when automatic delivery is off or no delivery rule matches, refresh orders on the Orders page before "立即发货" (Deliver Now) appears in the chat. A few pushes carry no platform message ID and cannot be deduplicated safely; those cards are still filled in when the conversation is reopened. Empty conversation shells returned by contact pagination are not imported, preventing contacts that only show “No messages yet”.

Missing nicknames and avatars are filled in one by one in the background: the list and messages appear first and update by themselves, with no page refresh. Opening a conversation, a new message from the other party (once per conversation) and refreshing the list (at most 5 per refresh) all trigger it, and details already known from another conversation with the same person are reused. Lookups are spaced out to avoid platform risk control; a conversation whose lookup failed is not retried for 10 minutes, and if the platform asks for verification or the login expires, lookups for that account pause until the login data has changed and 30 minutes have passed. The system assistant uses its platform avatar and fixed name; do not treat a transaction-card title as a buyer nickname.

## Automatic reviews

Go to Account Management → Automatic Reviews and Daily Refresh. This is an account-level switch, not separate copy per buyer:

1. Enable Automatic Reviews (the dialog is titled "账号自动任务").
2. Enter one uniform positive-review message, up to 500 characters (the default text is "不错的买家，交易愉快"; it cannot be saved with an empty message while enabled). Save results appear above the Save button, the buttons stay disabled until the settings have loaded, and when daily polishing is off an empty run time is saved as `03:00`.
3. After saving, the backend continuously scans pending-review orders.
4. Each order is processed idempotently by transaction order ID; handled orders are not reviewed twice.
5. Each scan (including "Review Now") reviews at most 10 orders per account, one platform request per order with background pacing; the rest wait for the next scan. Automatic reviews run in their own loop, so a long review backlog never delays review gifts, delayed card or template actions, or review requests.

The dialog shows the latest scan time. This is not a daily task. Use Review Now for a one-time scan or rely on the continuous scanner. It does not run when the account is disabled or paused.

## Automatic red-flower requests

The same dialog has an "自动求小红花" (request red flowers) switch, off by default. When it is on, after the buyer confirms receipt the system sends the platform's "request a red flower" card to the buyer once per order:

- Only orders whose receipt confirmation was recorded from the real-time message in the last 72 hours are processed, so turning the switch on does not message buyers of old orders. Orders labelled as having a refund, including a partial one, are skipped.
- Each order is successfully requested at most once. If the platform refuses (for example its order state has not caught up with the receipt yet, or a flower was already requested), no card reaches the buyer; the order is retried once after one hour and then left alone. If the outcome is uncertain (network timeout, unreadable response, platform system error), the card may already have been sent, so the order is not retried automatically.
- Each scan handles at most 5 orders, one platform request per order with background pacing; the rest wait for the next scan. A platform security check, expired session or exhausted token stops the batch immediately, and scheduled scans for that account stay paused until its credentials change or you run the task manually.
- "立即求花" (request now) runs one pass immediately. It does not run when the account is disabled or paused.

## Manual runs

Review Now, Request Flowers Now and Refresh Now all run in the background. The click returns immediately; the page shows that the task is running and reports the result when it ends. Closing the dialog or reloading the page does not stop it, and the same task is not started twice while it is running. Reviews, flower requests and refreshes for one account run one at a time: a task clicked while another is running waits in a queue, and scheduled tasks wait for a later scan.

## Daily listing refresh

Daily Refresh is also account-level but differs from automatic reviews:

- Execution time uses Beijing Time.
- Each account runs at most once per day.
- The default time is `03:00`; adjust it in `HH:mm` format.
- Refreshing uses Xianyu's account-level one-click refresh: no product is specified and the platform decides which listings are refreshed. The backend first reads the account type (regular or Xiaoyupu shop) and today's state. If the account is already refreshed today the run ends; otherwise it sends one refresh request matching the account type and reads the state again, and only counts success when the platform reports the account as refreshed. Regular accounts are verified against the live platform; Xiaoyupu shop accounts are not yet.
- Refresh Now triggers a manual run, but idempotency skips it when that account has already succeeded today.
- A run needs at most six requests (one or two when the account is already refreshed). Scheduled runs space them 5–6 seconds apart; Refresh Now spaces them about 2 seconds apart. Other requests of the same account make them queue longer. Any failed request ends the run, except that a business rejection from the state endpoint is followed by the other account type's state endpoint. An account with no listings counts as done for the day.
- If the service stops, restarts or crashes during a run, the run is retried automatically the same day; a normal stop does not use up a retry. A manual run that fails for an ordinary reason is also retried automatically once its retry time arrives, until it succeeds or reaches the attempt limit. A run is not continued after midnight Beijing Time.
- The page shows the last completion time. After a manual run it shows `已擦亮，平台状态已确认` (refreshed and confirmed by the platform) or `平台显示今天已经擦亮` (already refreshed today), or the reason for the failure. A request the platform accepts without changing the state counts as a failure; check on your phone.

To troubleshoot a refresh, check the runtime log: `MTOP 响应内容` holds the platform's reply to the state, refresh and product-list requests (credentials removed, long replies truncated), and `账号擦亮结果` records the account type (2 regular, 3 Xiaoyupu shop) and the outcome.

Failures record their reasons and become retryable. The button response only means the run has started; check the run result.

## Boundary with transaction automation

Automatic Reviews/Red-flower Requests/Daily Refresh handles account-level tasks. Automation handles order and chat triggers:

- paid delivery;
- price change for unpaid orders;
- review gifts;
- review reminders (see the next section);
- item first replies, keyword replies, Agent replies, AI replies, and default replies;
- delivery templates, which are limited to paid delivery and review gifts.

Official system messages are for platform-event recognition only and should not be configured as ordinary buyer keyword triggers.

## Review requests: writing the review for the buyer

The "review request" rule is scanned once a minute. Each account sends at most 2 review requests per scan; orders that fall due together are spread over the following scans, so buyers never receive a burst of messages. When an unreviewed order is due, up to three messages are sent in order, with a random pause between them to mimic a human:

1. **Lead-in** (customizable), for example "If you are happy with the product, please leave a review, thanks~".
2. **Review copy**: a ready-made review the buyer can copy and paste. Pick one source:
   - **Fixed templates:** a pool of up to 100 templates you can add, delete and reorder. With "random" on, one is picked at random each time; with it off, templates rotate in order by the rule's run count.
   - **AI generated:** uses the global AI configuration from System Settings (endpoint, key, model), with a style (sincere / warm / concise), a character range (5–200) and optional extra instructions. The AI receives only the item title, never the buyer nickname, order number or amount.
   - **Mixed:** picks AI or the template pool by the "AI ratio"; if the AI fails it falls back to the pool, so the pool needs at least one template.
3. **Copy hint** (customizable), for example "I wrote the review for you, just copy the text above~".

Each message can be enabled separately and at least one must be on. Enabling only the lead-in behaves exactly like earlier versions, so existing rules need no change. Consecutive messages wait a random "min–max seconds" (default 5–10, at most 600); the first message is sent as soon as the order is due.

**Timing basis** is either "after shipment" (default) or "after the buyer confirms receipt", which uses the recorded confirmation time; orders not yet confirmed are not requested. The first-wait hours, repeat interval, maximum attempts and lookback window apply to both bases. A lookback window that is not longer than the first wait is treated as the first wait plus 24 hours.

The first-wait hours can be **0**, which sends on the next scan (about one minute) after the timing start. With "after shipment" and a lead-in such as "Your order has been delivered, please confirm receipt when convenient", this works as an automatic "please confirm receipt" reminder right after automatic delivery. It is an ordinary chat message, not the platform's own receipt-reminder button, and it still stops once the buyer reviews or the maximum number of reminders is reached.

The review copy is decided before the first message of each run is sent. If the AI is unavailable or the pool is empty, nothing is sent: the run goes through the existing failure retry, and once retries are exhausted it moves to "manual intervention required" and sends that notification, so a buyer never receives half a set. The "review request" setting in bulk listing and resource-library templates is still a single text message.

## Quick replies and buyer notes

- **Quick replies:** saved per account (up to 50). Click one in the chat side panel to send it through the normal reliable-send path; your unsent draft is kept. Add text or image quick replies, or delete them, from the same panel (deleting asks for confirmation).
- **Buyer notes:** when chatting with a confirmed buyer, the note is shown beside the item card at the top of the chat (or "Add user note"). Click it to open a dialog to read and edit the full note (up to 2000 characters). The entry is hidden when the other party is a seller.
- **Unread alert:** a global unread indicator and browser-title flashing notify you of new messages; browser notifications play a sound by default, switchable via "New-message browser notification sound" under System Settings → Basic Settings (this browser only).

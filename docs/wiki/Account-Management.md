# Account Management Guide

[中文](账号管理.zh-CN) | English

## Add a Xianyu account

1. Open Account Management and click Add New Account by QR Code.
2. Scan with the target Xianyu account and follow the page for login or security verification.
3. Wait for the account to appear, then add a note so multiple accounts are easy to distinguish.
4. Confirm the account is enabled before syncing products or configuring automation.

When scheduled renewal is blocked by a security check, the account card shows a "Complete security verification" button (valid for 10 minutes after the notification; kept in memory only). Click it and finish the face verification with the Xianyu app; if it has expired the page falls back to a normal QR re-authorization. Until it is done, order and delivery APIs may stop working within minutes.

For face or risk-control verification, use only the official Xianyu app or the official flow shown by the page. Do not forward verification URLs. If only the account ID is shown, click Refresh Nickname and Avatar; scan again if refresh fails.

## IP proxy tabs (HTTP / SOCKS5)

Account Management groups accounts by outbound IP. The first tab is always **直连（本机 IP）** (direct, this machine's IP); every proxy you add gets its own tab, and **新建代理** (New proxy) creates another.

- **Create a proxy:** choose HTTP, HTTPS or SOCKS5, host, port, and an optional username and password. While creating it you can tick existing accounts to move them in at once. The password is encrypted at rest and is never shown again; leave it empty when editing to keep it, or tick "clear saved password".
- **Add an account to a proxy:** open the proxy's tab, then click Add New Account by QR Code. The QR session, login, renewal, messaging and browser verification of that account all use that proxy. Re-authorizing an account uses the proxy of the tab it is shown in.
- **Move accounts:** use the transfer button on an account card and pick another proxy or back to direct. The account is restarted immediately so the new IP takes effect; if a restart fails the account is disabled and the page lists it.
- **Test connectivity:** the proxy tab has a test button that fetches your exit IP through the proxy (it never touches Xianyu). It tries `api.ipify.org`, `ip.3322.net` and `www.pubyun.com` in order (up to 5 seconds each, 15 seconds for the last one) and stops at the first success; it stops early if the proxy itself is unreachable, refused or rejects the credentials.
- **Edit / delete:** editing a proxy restarts its enabled accounts. A proxy can only be deleted when it has no accounts; move them first.

**Fail closed.** When a proxy is unreachable, its accounts stop connecting and you get one "proxy unavailable" alert. The system never falls back to your own IP, and a proxy failure is not treated as an expired login (no renewal or re-scan is triggered). Accounts resume by themselves when the proxy recovers.

- Every outbound request is routed by the account it belongs to. If a request cannot be attributed to an account while any proxy exists, it is rejected instead of being sent from your own IP.
- If saving a proxy change succeeds but refreshing the outbound routes fails, the page says the routes are pending: the affected accounts are paused (never direct) and the server retries in the background until the routes are restored.
- Editing a proxy restarts its accounts only when the connection parameters (scheme, host, port, username or password) actually change, one at a time with a short gap, at most 20 per change; three consecutive failures stop the batch. Accounts that were not restarted are listed so you can restart them later.
- Re-scanning an account that is already bound to a proxy from the Direct tab keeps its binding; moving an account back to direct is always an explicit transfer.
- A single account whose proxy binding cannot be used (for example an undecryptable proxy password) is paused on its own; other accounts keep working.
- The proxy host is dialed through the server's outbound guard: link-local and cloud-metadata addresses are always refused (an IP literal is rejected with HTTP 400 on save; a hostname is checked against its resolved address when connecting), and when the operator enables public-only outbound mode, only public addresses are allowed. Loopback and LAN proxies (a local Clash, for example) are allowed otherwise. Connectivity-test failures show only a fixed category (refused, timeout, address not allowed, authentication failed, handshake failed), never raw network errors.

Limits: proxy management is available only in the web UI (it is not exposed to API tokens or the CLI). Chromium's WebRTC can still reveal the local IP in browser-based verification; this feature routes browser traffic through the proxy but does not add WebRTC-specific flags.

## Daily account operations

- **Enable/disable:** a disabled account does not process backend tasks; tasks resume when it is enabled.
- **Search:** the search box (placeholder "搜索昵称 / 备注 / 账号ID") filters the list by nickname, note, account ID, login username, or the account status message; a banner above the list shows how many accounts are displayed out of the total.
- **Edit:** change the note, the switches (Auto delivery / Auto confirm shipping / Auto skip-group / Auto relist after sale), the shipping confirmation proof, processing pause duration, manual takeover pause, Cookie, "Save login info" (Xianyu's official long-login setting), and notification channel bindings. The account ID is read-only. When an account hits risk control, scanning again does not help: the edit dialog tells you to pass verification manually on the web Xianyu messages page, search the browser network panel for the token request, and paste that request's Cookie into the Cookie box; the account card then shows "粘贴无风控 Cookie" (paste risk-free Cookie) and "查看操作教程" (view guide). The Notification Channel Binding section appears only when at least one channel exists.
- **Reauthorize by QR:** use after Cookie expiry, account disconnection, or failed profile refresh. QR login is the current production login path.
- **AI Settings:** enable AI for this account, choose Bargaining Only or Full Service mode, and set bargaining limits. The system-wide API and model are configured in System and AI.
- **Automatic Reviews and Daily Refresh:** open it from the account card, save settings, or click Review Now/Refresh Now for one run.
- **Delete:** clicking delete opens a "Delete this account?" confirmation; once confirmed, the account's related configuration is cleaned up as well and this cannot be undone. Delete only after confirming that related products, rules, and orders no longer need processing.

## Pause and the three automation switches

In Edit Account, Processing Pause Duration (minutes, 0–1440; 0 means no pause) temporarily stops order handling and resumes it when the duration expires; the account card shows "暂停处理中" while paused. Use Pause Again Now to restart the pause using the current duration.

The three switches are independent and follow the fixed bargain-order sequence (see [Bargain Orders and Delivery Flow](Bargain-Orders-and-Delivery-Flow)):

- **Auto delivery (自动发货):** master automation switch. After payment it sends the card or template messages; it never changes the Xianyu order status.
- **Auto confirm shipping (自动确认发货):** after the card is sent, calls Xianyu's "shipped" API so the order becomes shipped. Requires Auto delivery. Turn it off for slow-fulfilment goods to avoid starting the buyer's auto-receive countdown. It also decides whether shipment is confirmed when an external agent or the API delivers the content; see “Confirm shipment after an agent or the API has delivered” in [Automated Delivery and Replies](Automated-Delivery-and-Replies). That flow does not require Auto delivery.
- **Shipping confirmation proof (确认发货凭证)** (below Auto confirm shipping): what is attached when the "shipped" API is called. Pick one:
  - **Card/template full text (卡密/模板全文)** (default): the card or delivery-template text and images the buyer actually received.
  - **Fixed text (固定文字)**: only the fixed text you enter (at most 200 characters, must not be empty); no card, template text, or images.
  - **None (不携带)**: nothing is attached.

  Both automatic confirmation and the Orders page "完整发货" (full delivery) use this setting; what the buyer receives in chat is unchanged. If the log shows "确认发货接口返回非成功……HIT_SENSITIVE_WORD::命中敏感字符" and the order was delivered but is still pending shipment, Xianyu flagged links or contact details in the template as sensitive words; switch to Fixed text or None. Orders rejected this way first go to manual review, and the pending-shipment fallback then retries only the shipping confirmation (the card is never resent); retries for one order are at least 10 minutes apart and happen at most 4 times, and the next retry after you change the setting uses the new setting.
- **Auto relist after sale (售出后自动上架):** off by default and independent of every other switch. After a paid WebSocket message for one of this account's items, the helper reads the item's web edit detail and, if the item is no longer on sale, submits it back as on sale (one read plus one write, never retried; an item still on sale with stock is left untouched). When stock is 0 the minimum stock is restored (1 for single-variant items; 1 per variant when every variant is sold out). If the category does not support web editing, the reason is written to the log and nothing is changed; risk control or an expired session also stops the attempt. **Personal-account feature only: 鱼小铺 (shop) users must not enable it and should use the stock feature in Product Management directly.** It resubmits the whole item, so first confirm the item can be adjusted in Product Management.
- **Auto skip-group (自动免拼):** only on the "我已小刀，待刀成" system message it calls the skip-group API; cards are sent only after "我已成功小刀，待发货"; skip-group is not a substitute for shipping confirmation. Turning it off does not block delivery for orders that already reached that stage.

Automatic Shipping Confirmation only marks the Xianyu order as shipped; it does not prove that a card was sent. Complete automatic delivery still requires the product, automation rule, and inventory to be configured correctly.

### Manual takeover pause (人工介入暂停)

"Manual takeover pause", below the processing pause duration in the edit dialog, stops AI from answering over you: after you reply to a buyer yourself, automatic replies in that conversation pause for the configured number of minutes and then resume on their own.

- **Minutes:** 0 to 1440; default 0 (off).
- **Scope:** "只暂停 AI" (AI only, default) skips only Agent and AI replies, while keyword replies, default replies and product first replies still go out; "暂停全部" (everything) sends no automatic reply at all in that conversation (a buyer matching a "notify a human" keyword is still notified).
- **What counts as a manual reply:** a message you send to the buyer from the Xianyu app, Xianyu web, or this system's chat page. Replies, cards and delivery messages this system sends automatically do not count, so AI never pauses itself.
- If you reply while AI is still generating an answer, that AI answer is dropped and not sent.

### Buyer message merge wait

"Buyer message merge wait", below the manual takeover pause, handles buyers who split one thought into several messages: AI / Agent generation starts only after the buyer has been quiet for the configured number of seconds.

- **Seconds:** 1 to 10; default 3. A larger value waits longer for the buyer to finish but also delays the reply.
- Messages received during the wait are merged into one request. If the buyer sends another message while a reply is being generated and has not been sent yet, that generation is interrupted and regenerated from the earlier unanswered messages plus the new one, so you never get two half-answers.
- If the buyer keeps sending, a reply starts at most 15 seconds after the first message of the batch.
- Every buyer message is still saved and notified immediately; keyword, item first and default replies also act on the whole batch once the wait ends.
- When a keyword rule has "命中后通知人工" (notify a human on match) ticked, a match also starts the pause for that conversation; see [Automated Delivery and Replies](Automated-Delivery-and-Replies).
- The pause state is kept in memory only: it is cleared when the service restarts, the account is disabled and re-enabled, or its Cookie is updated; automatic reconnects keep it. It is independent of the processing pause duration (which pauses order automation).

## AI settings and bargaining policy

Open **AI Settings** on the account card:

- **Enable AI auto-reply**: the account-level master switch (dialog title "AI助手设置"); turning it off also turns off "Apply AI quotes automatically".
- **Work mode**: "Bargain only" calls AI only when bargaining intent is detected and keeps the default reply otherwise; "Full service" lets AI handle product questions, delivery, after-sales and bargaining when no keyword matched (add shop rules such as delivery times). Keyword replies always take priority over AI.
- **Bargaining policy**: maximum discount percentage (%, 0–100), maximum discount amount, and maximum bargaining rounds (1–10). 0 for percentage or amount means no discount is allowed. Bargaining messages are always bound by these limits.
- **Apply AI quotes automatically**: when AI has made a clear quote and the buyer places the order **within 30 minutes**, the unpaid order is repriced to that quote. While this is on, the fixed "unpaid order auto price change" rule cannot be enabled at the same time.
- Individual products can override the account AI settings ("Product AI service" in the product list).

Model URL and key are configured in [System and AI](System-and-AI). The "username / login password / clear saved password / show browser on login / run account-password login (password-login refresh authorization)" controls in the account edit dialog are a retired compatibility entry: the server's password-login endpoint is disabled. When a login expires, scan the QR code again; for risk control see [Risk-Control Troubleshooting](Risk-Control-Troubleshooting).

## Bind notification channels

1. Create and test a channel in Notification Settings.
2. Return to Account Management and edit the target account.
3. Select channels under Notification Channel Binding and save.
4. To receive delivery, price-change, or review-gift results, select the corresponding Paid Delivery, Unpaid Price Change, or Review Gift event in the channel’s event filters.

Account alerts and transaction-automation notices follow the account binding. Creating a channel without binding it to an account produces no notices for that account.

## Login information

Login Cookies are encrypted by the system. After updating the Cookie or long-login setting, confirm that the account is online before re-enabling automation. Never send Cookies, passwords, or QR screenshots through the Wiki, tickets, or chat.

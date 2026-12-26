# Request Pacing and Risk Control

[中文](请求频率与风控设计.zh-CN) | English

Once Xianyu's risk control flags an account it rarely recovers quickly, so the helper keeps request volume low **at the source** instead of retrying or cooling down afterwards. This page explains what the program does so you know what to expect.

## What you will notice

- **Every platform (MTOP) request is paced per account.** Requests of the same account start at least 2 seconds apart plus a random 0–1 second jitter; background batch jobs use at least 5 seconds (also plus 0–1 second jitter). Order-detail lookups use their own stricter coordinator: at least 5 seconds apart per account plus 0–5 seconds of random jitter, concurrent requests for the same order are merged into one, and a successful result is reused for 30 seconds (failures are not cached).
- **One user action or one scan makes at most one, or a few capped, platform requests.** There is no "one request per list row" fan-out. Chat contact identity lookups are limited to 5 per list refresh; a full item sync defaults to at most 50 pages with a hard cap of 100; the contact refresh triggered by order sync is capped at 100 pages. The remainder is filled in later on demand.
- **A batch stops immediately on risk control.** Review, polish, paging and identity batches end at the first `RGV587`/risk verification, expired session or exhausted token. The rest of the batch is not requested and is not replayed automatically after a cooldown.
- **A risk-controlled account is blocked from automatic review and polish.** Once an account task hits risk verification, the scheduler sends no more automatic review or polish requests for that account (0 requests while blocked). The block is kept in memory only, so it clears when the service restarts. It lifts only when the account's Cookie has changed (for example after you pass verification and update it; signing tokens that Xianyu rotates by itself do not count) **and** at least 30 minutes have passed, or when you run the task manually once; it never lifts by cooldown alone. If the Cookie cannot be read, the block stays. A polish batch aborted by risk control becomes retryable no sooner than 10 minutes later.
- **A risk-controlled account stops reconnecting on its own.** When fetching the message-service token hits risk verification, the account stops as before, and the block is now saved in the database so it survives restarts. For the next 30 minutes neither the restart that follows a successful credential renewal nor a service or container restart reconnects the account to the message service (the violation scan below is the exception). After 30 minutes one automatic retry is allowed; if that also hits risk verification (2 in a row since the last successful token), automatic reconnects stop until you act: update the Cookie, log in by QR code, or disable and re-enable the account. Each of these lifts the block immediately. A successful token resets the count. The account's enabled switch is never changed by this.
- **The violation scan keeps running, by design.** For accounts with a channel subscribed to violation notifications, the helper reads the first page of the security-center violation list every 15 minutes, even while the account has stopped reconnecting because of message-token risk control, so you can take down the same item on your other accounts in time. If a security-center request itself hits risk control, an expired login or an exhausted token, both the scan and the Security Center page stop sending requests for that account until its Cookie changes **and** at least 30 minutes have passed; a successful automatic renewal, a new QR login or saving the Cookie yourself counts as a change, after risk control so does a new verification ticket, and after an expired login so does a login check made at least 30 minutes later that finds the login valid; Cookies issued during a failed renewal do not. In most cases the account therefore recovers by itself after the next successful automatic renewal, with no action from you. Reading one violation's detail (to obtain the related item name and item ID) is a single user-triggered request: the Security Center page sends it only when you click "查看商品" on a row, and does not fan out to every row; while the account is blocked, violation-detail requests stop sending requests for that account as well. An expired login also starts one automatic renewal right away; if it does not succeed, it is retried after another 30 minutes, 1 hour and 2 hours, and then left to the scheduled renewal that runs every 4 hours. This block is in memory only. To stop the scan, pause the account or unsubscribe its channels from violation notifications.
- **Order sync is incremental.** Orders are stored page by page, and the front end timing out does not cancel the background job.
- **Slow lists are normal.** Large first-time syncs take a while on purpose; do not click refresh repeatedly.

## What you can do to stay safe

- Deploy on a home network or NAS rather than a data-center IP when possible.
- Keep the server clock in sync (NTP).
- Do not run the same account in several helpers or in a browser and the helper at the same time.
- Avoid very large manual syncs at once; spread them out.
- If risk control is triggered, follow [Risk-Control Troubleshooting](Risk-Control-Troubleshooting).

## Where to see it

[Runtime Logs](Runtime-Logs): filter source `mtop` and keyword `RGV587` to confirm a risk-control hit; the account card in [Account Management](Account-Management) also shows the risk status.

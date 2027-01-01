# Admin API

## Conversation handoff (inbound management API)

Product documentation: **External API management → Conversation handoff API documentation**. Read `GET /api/v1/chat/sessions?account_id=example-account` with `chat:read`; the existing local paginated summaries add `handoff` containing `paused`, `explicit`, `scope`, `resume_at` (Unix seconds), and opaque `version`. Match the actual `account_id + chat_id`. Missing `handoff` means the runtime is unavailable. No separate status GET, message-history refresh, pagination expansion, or MTOP request is introduced; omit `refresh=1`.

Both explicit operations use `PUT /api/v1/chat/sessions/handoff` with `chat:takeover`: `{"account_id":"example-account","chat_id":"example-chat","mode":"human","version":"copy from query"}` or `{"account_id":"example-account","chat_id":"example-chat","mode":"ai","version":"copy from latest response"}`. Both return `{"session":{...original summary,"handoff":{"paused":true,"explicit":true,"scope":"all","resume_at":0,"version":"new version"}}}`; handback returns `paused/explicit=false` and empty scope. Complete JSON request/response examples are visible in the product panel.

Existing cookie authentication or Bearer authorization applies; only visible conversations owned by the caller are allowed, including duplicate chat IDs on different accounts. Human mode pauses all automatic replies for this conversation using the account timeout. Zero disables automatic detection only: explicit handoff requires manual recovery until handback or runtime reconstruction. State is memory-only and clears on restart. AI mode clears only this conversation's manual gate; it never enables an unconfigured/disabled Agent, clears other account/safety pauses, changes priorities, sends, or replays. Not paused does not promise a reply.

Uncommitted turns are cancelled under the existing contract; already committed non-interruptible sends may complete. Use a 30-second client timeout; timeout/cancellation does not prove the server did not apply the operation, so read again rather than automatically reversing it. Errors use the existing error envelope: 400 invalid input, 401 unauthenticated, 403 ownership/scope, 404 conversation not found under this account, 409 changed version or too many simultaneous handoffs (`handoff_capacity_reached`; hand some conversations back first), 503 unavailable runtime, 500 local read failure. On 409, read a fresh version and require an explicit retry. These inbound control APIs do not replace the separately documented Agent workflow protocol.

[中文](管理API.zh-CN) | English

The admin endpoints in the first section have **no console page** and are meant for operators and scripts. The external API section below documents the separate console-managed, user-scoped API access tokens. The only contract source is `api/openapi.yaml`; every call needs a logged-in session cookie (`cookieAuth`) from `POST /api/v1/session/login`, and errors use the unified error envelope. Unauthenticated calls get 401; apart from the notification list restricted to the caller's own channels, every endpoint below requires an administrator and returns 403 to other users.

| Endpoint | Method | Purpose |
| --- | --- | --- |
| `/api/v1/admin/stats` | GET | Totals: `total_users`, `total_cookies` / `active_cookies` (`active_cookies` counts accounts that are not disabled), `total_cards` (card groups), `total_keywords`, `total_orders` (deleted orders excluded). |
| `/api/v1/admin/users` | GET | List users (ascending by `id`): `id`, `username`, `email`, `is_active`, `is_admin`, `created_at`, `cookie_count`. |
| `/api/v1/admin/users/{user_id}` | DELETE | Delete a user. A non-integer `user_id`, or deleting yourself, returns 400. The runtimes of all accounts owned by that user are stopped first; if any account fails to stop, the call returns 500 and nothing is deleted. |
| `/api/v1/admin/cookies` | GET | Account summaries across users (newest `created_at` first): `id`, `user_id`, `remark`, `owner` (owner's username), `enabled`, `created_at`. **No Cookie or Token values are returned.** The response is `null` when there are no accounts. |
| `/api/v1/admin/tasks` | GET | Background tasks recorded by the current server process (newest start first; optional `limit`, 1–128, default 128, out-of-range returns 400): `id` (process-local, not a database key), `name`, `state` (`running` / `succeeded` / `failed` / `canceled` / `timed_out`), `started_at`, and `finished_at` / `deadline_at` when present. Only names, times and states are kept, history is capped, and it is cleared on restart. |
| `/api/v1/admin/notifications/outbox/uncertain` | GET | Notifications of all users quarantined as *uncertain*, newest `uncertain_at` first: `total` and `items` with `id`, `channel_id`, `owner_user_id`, `event_type`, `attempt_count`, `uncertain_at` (Unix seconds), `has_error`. Neither the message body nor the error text is exposed. Optional `limit` (not declared in `api/openapi.yaml`), default 50; a value below 1 or above 100 is treated as 20. |
| `/api/v1/notifications/outbox/uncertain` | GET | Same list, callable by any logged-in user, restricted to the caller's own channels and without `owner_user_id`; `limit` defaults to 20, same range rule. |
| `/api/v1/admin/password` | POST | Change the current administrator's password. Body: `current_password`, `new_password` (at least 8 characters, otherwise 400); a wrong current password returns 401. On success the session cookie is cleared and the response carries `requires_relogin: true`, so log in again. (The console uses `/api/v1/session/password` and `/api/v1/session/credentials`.) |

Notes:

- Uncertain notifications mean the external service probably accepted the message but the local confirmation failed. They are not re-sent automatically; check the target channel before deciding anything. See [Notification Events](Notification-Events).
- Use the tasks endpoint together with [Runtime Logs](Runtime-Logs) to see whether a background job is stuck.


## External API access tokens

The console now provides a dedicated **API Management** page in the main navigation. A signed token represents the current Ydisks user; it does not expose any Xianyu Cookie.

- `GET /api/v1/access-tokens` lists the current user's token summaries.
- `POST /api/v1/access-tokens` issues a token. The body contains `name`, `scopes`, and optional `expires_in_days` (90 days by default, with a range of 1–365) and `write_limit_per_hour` (hourly write budget from 1 to 3600, with 0 or omission using the default of 60). For an unlimited hourly budget, set `unlimited_writes` to `true` and omit `write_limit_per_hour` or set it to 0. The plaintext `token` is returned once, only in the creation response.
- `DELETE /api/v1/access-tokens/{token_id}` revokes a token owned by the current user. New Bearer requests using it are rejected immediately.
- `GET /api/v1/access-tokens/{token_id}/audit` returns the latest 200 write requests of a token (kept for 30 days).
- `GET /api/v1/token-info` is called with a Bearer token and returns its prefix, scopes and write budget; no scope is required.

Every token's write requests are audited. Tokens with a finite hourly budget receive 429 with `Retry-After` when they exceed it. A `write_limit_per_hour` of 0 in token responses indicates an unlimited budget. Command-line access is described in [AI Agent access](AI-Agent-CLI).

Token-management endpoints require a browser Cookie session and cannot be called with an API token. Changing the login password does not revoke issued tokens; revoke them individually if you suspect a leak. The server stores only the token's SHA-256 digest. List responses expose `id`, `name`, `prefix`, `scopes`, and creation/expiry/last-used/revocation times; they never expose the digest or plaintext. Send the token in the standard header:

```http
Authorization: Bearer ydk_live_…
```

### Scopes

| Scope | Allowed capability |
| --- | --- |
| `accounts:read` | Read the current user's account IDs, non-sensitive summaries, and single-account details; Cookie and login passwords are excluded. |
| `items:read` | Read items, sync item lists, read platform stock, request publish-category candidates, and read batch results. Syncing and stock reads call Xianyu. |
| `items:publish` | Publish a single item, preview/start a batch, cancel a batch, and retry failed rows. Remote image URLs in a batch are downloaded by the server and follow the "restrict outbound HTTP to public addresses" switch (off by default); enable it if you give this scope to an untrusted party. |
| `items:unpublish` | Unlist an item owned by the current user on Xianyu; it does not delete the platform item or local record. |
| `orders:read` | Read order lists and details, including stored recipient name, phone, and address; the delivered-card endpoint needs `cards:read`. |
| `orders:ship` | Only for `POST /api/v1/orders/{order_id}/confirm-shipment`: queue a shipment confirmation after the content reached the buyer. **The helper cannot verify that the content was delivered; the caller guarantees it.** Manual shipping, price changes and order deletion are not included. |
| `chat:read` | Read chat sessions, messages, item context, quick replies, and buyer notes. **Message text includes card secrets and delivery content already sent to buyers.** |
| `chat:send` | Send ordinary text messages through the existing chat application. |
| `chat:takeover` | Update only the manual-intervention pause duration and scope; account credentials and Cookie fields are not writable. |
| `replies:manage` | Manage AI and item-level AI settings, keyword, item, first-contact, default, and external Agent reply settings. |
| `automation:read` | Read automation rules, issues, audit events, account-task settings, and task runs. |
| `automation:manage` | Manage automation rules and delivery templates, update and trigger existing account tasks, and resolve pending runs/tasks. |
| `cards:read` | Read card groups, their details, sale records and the cards delivered for an order, **including delivery text and card secrets**; API card request settings are excluded. |
| `cards:manage` | Create, update and delete card groups, and append stock to `data` card groups. Card groups of type `api` cannot be created, changed or deleted; writes must include `enabled`, stock changes need `expected_data_content`, and the type of a `data` group cannot be changed. `api_config` is rejected, and an update that omits the description or delay keeps the current value. |
| `library:read` | Read library images list and product templates. |
| `library:manage` | Upload library images; create, update and delete product templates (writes must include the complete `automation`); build a publish preview from templates. A template's auto-delivery (including confirm-shipment), gift and review-request messages take effect once published. |
| `accounts:manage` | Read and change an account's `auto_confirm` (the auto-delivery master switch), `auto_consign` (automatic confirm-shipment), automation pause duration, remark and enabled state. Cookie, login password and other account settings cannot be read or written. |
| `items:manage` | Change Xianyu item stock, replace listing images, and manage the local multi-spec switch. The multi-quantity delivery flag endpoint is deprecated: delivery always follows the purchased quantity and never reads the flag. |
| `chat:manage` | Save buyer notes and add or delete quick replies; it cannot send messages to buyers. |
| `analytics:read` | Read the dashboard, sales and order statistics, and valid-order details. |
| `notifications:read` | Read which notification channels each account is bound to; channel addresses and secrets are excluded. |

**Upgrade note**: tokens issued earlier gain the widened abilities of their scopes without being reissued: `cards:read` can read all sale records and delivered cards (plaintext, with buyer IDs), `cards:manage` can append stock, and `items:read` can read platform stock (which calls Xianyu). Review existing tokens and revoke the ones you no longer need.

Authorization is enforced by HTTP method and path. An endpoint not explicitly included in the external-token allowlist returns 403 even when the token belongs to the same user. Existing browser Cookie behavior is unchanged. API tokens never receive administrator privileges and cannot call account login, credential updates, combined account settings (`/accounts/{cid}/settings`, long login), system settings or proxies, card batch import, export or the API request editor, order refresh, manual shipping, price changes, review-gift resend or ownership approval, chat image and item-card sending, read receipts or session deletion, library image content and deletion, library spreadsheet import, batch deletion, local item update and deletion, notification channel or binding changes, or token management. Card secrets already sent through chat can still be read from message history with `chat:read`; although `automation:manage` has no direct shipping or price endpoint, it can indirectly trigger card delivery, confirm-shipment and price changes through automation rules and issue resolution; and `accounts:manage` can switch auto delivery and enable or disable accounts.

### Confirm shipment after delivery

- `POST /api/v1/orders/{order_id}/confirm-shipment` (`orders:ship`, no request body): call it after your system has delivered the content to the buyer. Success returns `202` with `{"order_id":"…","status":"queued"}`, which only means the request was queued; check later with `GET /api/v1/orders/{order_id}` (needs `orders:read`) whether the order is shipped. Repeated calls do not confirm twice.
- An order that does not exist or belongs to another user returns `404`. Unmet conditions return `409` with one of these codes: `order_already_shipped` (shipped or completed), `order_not_pending_shipment` (not paid and pending shipment), `order_amount_invalid` (amount missing or not above 0), `bargain_not_ready` (a bargain order has not reached pending shipment), `auto_consign_disabled` (Automatic Shipping Confirmation is off), `account_disabled` (the account is disabled) or `shipment_needs_review` (the previous result was uncertain; check it in the automation exceptions first).
- For the matching rule setting and execution conditions see [Automated Delivery and Replies](Automated-Delivery-and-Replies).

```bash
curl -fsS -X POST "$YDISKS_BASE_URL/api/v1/orders/your-order-id/confirm-shipment" -H "Authorization: Bearer $YDISKS_API_TOKEN"
```

### Manual intervention and scheduled tasks

- `PUT /api/v1/chat/manual-takeover/{cookie_id}` uses `chat:takeover` to update the post-human-reply pause window (0–1440 minutes) scope (`ai` or `all`) and the buyer-message merge wait `reply_merge_seconds` (1–10). This narrow endpoint does not accept Cookie, login-password, or other account fields. Actual human messages continue to be recognized by the existing chat-send/message-echo path; no second takeover state system is introduced.
- `POST /api/v1/chat/messages` uses the normal outbound-message path and preserves existing human-message detection. If a manual-takeover pause is configured, it may pause AI/Agent auto-replies. Configure the existing `agent-replies` integration for automated bot replies; do not use `chat:send` as the bot delivery path.
- `GET /api/v1/accounts/{cid}` is available under `accounts:read` and returns safe account details, including manual-intervention settings. Account writes, credentials, Cookie, and login-information endpoints remain browser-session only.
- `GET/PUT /api/v1/account-tasks/{cid}`, `GET /api/v1/account-tasks/{cid}/runs`, and `POST /api/v1/account-tasks/{cid}/run` expose existing account-task settings, run history, and manual trigger for existing auto-rating/auto-polish tasks. This is not scheduled product publishing.
- `chat:read` exposes HTTP session/message queries, not the chat WebSocket stream. The automation audit endpoint is not a per-message AI/Agent provenance log; no dedicated reply-source audit endpoint currently exists.

The current code has no dedicated delayed/scheduled product-publishing endpoint or scheduler owner. This work does not create a second publishing queue; batch publishing continues to use the existing preview, start, status-readback, cancel, and failed-row retry APIs.

### Existing item, account, chat, and automation routes

The external token scopes expose the following existing application routes; these are not new workers or parallel business implementations:

- `POST /api/v1/items/publish` publishes one item through the existing publish use case.
- `POST /api/v1/items/publish-batches/preview` previews an uploaded sheet using `multipart/form-data`; `POST /api/v1/items/publish-batches` starts the existing batch worker.
- `GET /api/v1/automation-audit-events` reads existing automation audit summaries.
- `GET /api/v1/accounts/{cid}` reads a safe account detail summary.
- `GET/PUT /api/v1/account-tasks/{cid}` reads/updates existing account-task settings; `GET /api/v1/account-tasks/{cid}/runs` reads task runs; `POST /api/v1/account-tasks/{cid}/run` manually triggers the existing auto-polish/auto-rate task. Tasks run in the background and the call returns immediately with `summary.in_progress=true`. Read the result from `manual_tasks` in `GET .../runs`; the polish result is also in the run's `status` and `error_message`.
- `GET/PUT /api/v1/settings/network-access` (administrator session) reads or saves the desktop "Allow LAN access" switch. The response has `configurable`, `allow_lan_access`, `listen_addr`, and `restart_required`; saving returns `409` when the deployment is not configurable. The generic system-settings endpoints do not read or write this key.
- `GET/PUT /api/v1/settings/ai-reply/{cookie_id}` manages the existing account AI reply settings.
- `GET/PUT /api/v1/agent-replies/{cookie_id}` manages the existing external Agent reply settings. The read response includes `token_configured`, never the saved token plaintext. `POST /api/v1/agent-replies/{cookie_id}/test` tests an endpoint/token draft before saving. Settings also carry `protocol` (`v1` default, `openai`, `anthropic`, `dify`, `fastgpt`; for the last two `endpoint_url` is the user-defined platform address and the token is the app API key), `model` and `system_prompt` (omitted on write = keep the stored value); the test request accepts `protocol` and `model`. `POST /api/v1/settings/ai-models` and `/ai-test` accept an optional `protocol` (`openai`/`anthropic`; default is the saved `ai_api_protocol`). Both return `400` with the reason for a missing or malformed API address or a missing model, `502` with the reason when the call to the AI service fails, and `500` when reading local settings or writing the audit record fails.
- Product groups (browser session only, API tokens are rejected): `GET/POST /api/v1/item-groups`, `PUT/DELETE /api/v1/item-groups/{group_id}`, `PUT /api/v1/item-groups/{group_id}/name`, `PUT /api/v1/items/{cookie_id}/{item_id}/group` and `PUT /api/v1/items/group/batch`. Only the current user's groups and accounts are accessible, and read responses return `token_configured` only.
- `GET /api/v1/chat/sessions?account_id={cookie_id}` reads chat sessions; `refresh=1` requests a refresh through the existing platform-contact path.
- `GET /api/v1/chat/messages?account_id={cookie_id}&chat_id={chat_id}` reads message history.
- `POST /api/v1/chat/messages` sends text using the existing chat application. Its request includes `account_id`, `chat_id`, `peer_user_id`, and `text`.
- `PUT /api/v1/chat/manual-takeover/{cookie_id}` updates the narrow manual-takeover settings: `manual_takeover_minutes`, `manual_takeover_scope` and `reply_merge_seconds`.

### Agent integration

The existing outbound Agent HTTP protocol (v1), request/response fields, `working` polling, and reply priority are documented in [Automated Delivery and Replies](Automated-Delivery-and-Replies). The API token only configures and tests that existing Agent integration; it does not create another reply worker. The `AGENT_ENDPOINT_TOKEN` used in examples is the external Agent service credential, not the Ydisks API token.

### Platform item unlisting

**Platform item unlisting** uses the separate `POST /api/v1/items/{cookie_id}/{item_id}/unpublish` endpoint and the `items:unpublish` scope. It handles one item per request and unlists the item on Xianyu without deleting the platform item or local record. The existing `DELETE /api/v1/items/{cookie_id}/{item_id}` still deletes only the local record. The implementation follows the public PC item-detail-page network capture; real-account acceptance is still pending, so local mock tests are not evidence of a successful platform operation. Protocol capture: [request documentation](https://github.com/DoLovya/pyxianyu/blob/main/docs/mtop_taobao_idle_item_downshelf.md); request-parameter implementation reference: [item_api.py](https://github.com/DoLovya/pyxianyu/blob/main/src/pyxianyu/apis/item_api.py).

**Request rate.** Each unlist call sends one platform request for one item; there is no batch form and no fallback request. Requests go through the same per-account pacer as every other platform call (at least 2 seconds between requests to the same account, plus jitter), so looping over many items is slowed down but not prevented. Do not loop: stop sending further requests when you receive a `502` or the platform asks for security verification, refresh the item status first, and do not retry automatically.

Related: [Configuration Reference](Configuration-Reference), [System and AI](System-and-AI).
### Replace listing images

`PUT /api/v1/items/{cookie_id}/{item_id}/images` accepts 1–9 multipart `images` files, each up to 10 MiB. The files replace the entire image list in order. The first becomes the cover. The account must belong to the caller. API tokens require `items:manage`.

The helper uploads the files in order, reads the latest editable listing and submits one edit. A category that requires the Xianyu app returns 422. For an unconfirmed result, verify the listing before sending another edit.

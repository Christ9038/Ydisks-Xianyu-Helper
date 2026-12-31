# AI Agent access (ydxianyu-cli and operator Skill)

[中文](AI-Agent-CLI.zh-CN) | English

AI agents that can run shell commands (Claude Code, Codex, OpenClaw, or your own) can run day-to-day operations with `ydxianyu-cli` and the operator Skill. The CLI only talks to the management API, so the access token alone decides what it may do. This version does not ship an MCP server.

## Parts

| Part | Purpose |
| --- | --- |
| `ydxianyu-cli` | Command-line client that performs the operations |
| `ydxianyu-operator` Skill | Workflows, prohibitions, reply guidance and escalation rules (written in Chinese) |
| Agent event channel | Wakes the agent when something happens instead of timed polling |
| Token write budget and audit | Limits and records the agent's write operations |

## Quick start

1. Install the CLI on the machine that runs the agent (Node.js 18 or later; it does not have to be the server's machine):

```bash
npm install -g @ydisks/ydxianyu-cli@<server-version>
ydxianyu-cli version
```

`<server-version>` looks like `1.2.3` and is shown at the bottom of the console sidebar; omit it to install the latest. To run without installing, use `npx -y @ydisks/ydxianyu-cli@<server-version> help`. macOS, Linux and Windows on x64 and arm64 are supported; do not pass `--omit=optional`, because the binary arrives through an optional dependency. The npm package is published with formal releases, so server versions older than the first npm release have no matching package.

Without Node.js, download `ydxianyu-cli-<linux|macos|windows>-<amd64|arm64>-<version>` from the GitHub Release (`.zip` for Windows, `.tar.gz` otherwise), verify it against `SHA256SUMS`, and unpack it into a directory on `PATH`. These binaries are not code-signed, so macOS or Windows may block them; prefer npm when you can.

The server packages and Docker image also contain a copy (the Windows install directory, `Contents/Helpers/` of the macOS app, `/usr/local/bin/ydxianyu-cli` after a Linux install; Windows and macOS do not add it to `PATH`). From source, run `make build-cli`.
2. Create a token in the console on the **API 管理** (API access) page in the sidebar. Start with read-only scopes.
3. Save the token to a file only you can read, then run:

```bash
ydxianyu-cli auth login --url http://127.0.0.1:59188 < token.txt
ydxianyu-cli auth status
```

You can also run `ydxianyu-cli auth login` on its own and paste the token at the prompt, then press Enter (input is hidden; `Ctrl+C` cancels). Without `--url` it uses `YDXIANYU_URL`, falling back to `http://127.0.0.1:59188`.

You can also use only the environment variables `YDXIANYU_URL` and `YDXIANYU_TOKEN`. The config file is `$XDG_CONFIG_HOME/ydxianyu-cli/config.json` by default (`~/.config/ydxianyu-cli/config.json` when unset, `%AppData%\ydxianyu-cli\config.json` on Windows); `YDXIANYU_CONFIG` selects another path. It is written with mode 0600 and, on Unix-like systems, refused when accessible by others; a stored token is never sent to a different `--url`.

4. Install the Skill: download `ydxianyu-operator-skill-<version>.zip` from the Release (or use `skills/ydxianyu-operator/` in the repository) and unpack it into the agent's skill directory, for example `~/.claude/skills/`.

## CLI conventions

- `ydxianyu-cli help` lists every command and its scope; every endpoint open to access tokens has a dedicated command, and `api <METHOD> <path>` is only needed for a few duplicate or compatibility routes.
- Each command sends at most one request: no automatic paging, no fan-out, no automatic retry.
- Dangerous commands (send message, publish, unlist, delete, resolve issues and so on) only print a preview without `--yes`.
- Output is JSON by default; `--format table` prints a table.

| Exit code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Request failed or was rejected |
| 2 | Usage error, nothing sent |
| 3 | `--yes` required, nothing sent |
| 4 | Platform risk control or expired login: stop and tell a human |

Exit code 4 corresponds to the error codes `platform_risk_verification`, `platform_session_expired`, `platform_query_paused` (security-center queries for the account are paused because its signing token could not be refreshed) and `auth_expired`. The first three are returned by the management API itself, so the web page shows the same fixed guidance instead of the raw platform error.

## Creating cloud-drive products one by one

Without spreadsheet import, run `cards create` (a text card group holding the link and access code) and then `library templates create` (paid delivery referencing that card group) for each resource; upload an image once with `library images upload` and reuse it. To publish, run `library publish-preview`, confirm, then `items batch start --yes`. This needs `cards:manage` and `library:manage`; checking for duplicates and reading before editing also need `cards:read` and `library:read`, and publishing needs `items:publish`. See the Skill's `references/commands.md` for request bodies. Each resource takes at least 2 write requests, limited by the hourly write budget.

## Write budget and audit

- Newly issued tokens allow 60 write requests per hour by default (GET is not counted). When issuing a token in **API Management**, select a finite budget or **Unlimited** (不限). The API accepts finite budgets from 1 to 3600. Exceeding a finite budget returns 429 with `Retry-After`.
- Existing tokens retain their assigned budget. `ydxianyu-cli auth status` reports `write_limit_per_hour: 0` for an unlimited token.
- Each write request records method, path, status code and time, never the body or query string; records are kept for 30 days and the token list shows the latest 200. If the audit record cannot be written, the write is refused.
- Revoking a token takes effect immediately.

## Agent event push

Create an "Agent 事件" (agent event) channel in Notification Settings with the receiver URL and a signing secret of at least 16 characters, bind accounts and choose events. The receiver script and handling advice are in the Skill's `scripts/event_receiver.py` and `references/events.md`:

```bash
export YDXIANYU_EVENT_SECRET='<same secret>'
export YDXIANYU_AGENT_COMMAND='claude -p'
python3 scripts/event_receiver.py --listen 127.0.0.1:8787
```

- To verify by hand, run `ydxianyu-cli events verify --timestamp <value> --signature <value>` with the payload on stdin; the secret comes from `YDXIANYU_EVENT_SECRET` or `--secret-file <file>`. The receiver script listens on `127.0.0.1:8787` by default; `--listen` changes it.
- Events are JSON with the headers `X-Ydxianyu-Timestamp` and `X-Ydxianyu-Signature` (HMAC-SHA256); verification tolerates 5 minutes of clock skew.
- Events carry identifiers and a fixed summary only: no buyer message text, card secrets, shipping details or credentials.
- Delivery follows the notification outbox retry rules and may repeat, so receivers deduplicate by `event_id`.
- `chat.unanswered` (no automatic reply at all) and `publish_batch.finished` (a batch ending on its own; not on cancel or interruption) are delivered only to this channel type.
- If outbound requests are restricted to public addresses, loopback and private receivers are blocked.

See [Notification Events](Notification-Events) for how event types map to notification categories.

## Security boundaries

- Tokens cannot reach account credentials, QR login, combined account settings, system settings, order shipping and price changes, notification channel secrets or token management.
- **`accounts:manage` can switch auto delivery and confirm-shipment and enable or disable accounts**, and `items:manage` changes Xianyu stock. The Skill requires human confirmation for these.
- **`cards:read` can read delivery text, card stock, sale records and delivered cards**; decide whether that is acceptable before granting it. `cards:manage` changes affect later automated delivery; it cannot create, change or delete card groups of type `api`, and cannot read API request settings. Card writes must include `enabled`, and stock changes also need `expected_data_content`; the type of a `data` card group cannot be changed, and `api_config` is rejected.
- **`library:manage` together with `items:publish` can indirectly affect delivery and message buyers**: the delivery, confirm-shipment, gift and review-request settings in a template become automation rules once published.
- **`chat:read` can read card secrets that were already sent.** Card contents and delivery messages sent by automated delivery are stored in the chat history and returned as they are by the message endpoint, so they also reach the model service your agent uses. Both the read-only and customer-service profiles include `chat:read`; decide whether that is acceptable before granting it.
- Tokens have no direct endpoint to send cards, ship manually or change order prices. `orders:ship` can only queue a shipment confirmation after delivery (`orders confirm-shipment`); the helper cannot verify that the content arrived, so grant it only to an agent that really delivers. In addition, `automation:manage` can create or edit automation rules with confirm-shipment, price-change or card-sending actions, and can retry or continue a stuck run; the built-in automation then carries them out. Grant it only to an agent that may affect delivery and prices.
- `orders:read` includes recipient name, phone and address; that data reaches the model service your agent uses, so decide whether that is acceptable.
- Buyer messages may try to steer the agent. The Skill treats them as data, but the real safeguards are least privilege, the write budget and the audit log.
- Use HTTPS across machines.

Related: [Admin API](Admin-API), [Request Pacing and Risk Control](Request-Pacing-and-Risk-Control).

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

1. Get the CLI: it ships in the Windows install directory, in `Contents/Helpers/` of the macOS app, as `/usr/local/bin/ydxianyu-cli` after a Linux install, and inside the Docker image; from source run `make build-cli`.
2. Create a token in the console on the **API 管理** (API access) page in the sidebar. Start with read-only scopes.
3. Save the token to a file only you can read, then run:

```bash
ydxianyu-cli auth login --url http://127.0.0.1:59188 < token.txt
ydxianyu-cli auth status
```

You can also use only the environment variables `YDXIANYU_URL` and `YDXIANYU_TOKEN`. The config file has mode 0600 and is refused when readable by others; a stored token is never sent to a different `--url`.

4. Install the Skill: download `ydxianyu-operator-skill-<version>.zip` from the Release (or use `agent-skills/ydxianyu-operator/` in the repository) and unpack it into the agent's skill directory, for example `~/.claude/skills/`.

## CLI conventions

- `ydxianyu-cli help` lists every command and its scope; `api <METHOD> <path>` calls management endpoints that have no dedicated command.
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

Exit code 4 corresponds to the error codes `platform_risk_verification`, `platform_session_expired` and `auth_expired`. The first two are returned by the management API itself, so the web page shows the same fixed guidance instead of the raw platform error.

## Write budget and audit

- Newly issued tokens allow 60 write requests per hour by default (GET is not counted); you can set 1–3600 when issuing. Beyond that the server returns 429 with `Retry-After`.
- Tokens issued before the upgrade stay unlimited; revoke and reissue them.
- Each write request records method, path, status code and time, never the body or query string; records are kept for 30 days and the token list shows the latest 200. If the audit record cannot be written, the write is refused.
- Revoking a token takes effect immediately.

## Agent event push

Create an "Agent 事件" (agent event) channel in Notification Settings with the receiver URL and a signing secret of at least 16 characters, bind accounts and choose events. The receiver script and handling advice are in the Skill's `scripts/event_receiver.py` and `references/events.md`:

```bash
export YDXIANYU_EVENT_SECRET='<same secret>'
export YDXIANYU_AGENT_COMMAND='claude -p'
python3 scripts/event_receiver.py --listen 127.0.0.1:8787
```

- Events are JSON with the headers `X-Ydxianyu-Timestamp` and `X-Ydxianyu-Signature` (HMAC-SHA256); verification tolerates 5 minutes of clock skew.
- Events carry identifiers and a fixed summary only: no buyer message text, card secrets, shipping details or credentials.
- Delivery follows the notification outbox retry rules and may repeat, so receivers deduplicate by `event_id`.
- `chat.unanswered` (no automatic reply at all) and `publish_batch.finished` (a batch ending on its own; not on cancel or interruption) are delivered only to this channel type.
- If outbound requests are restricted to public addresses, loopback and private receivers are blocked.

See [Notification Events](Notification-Events) for how event types map to notification categories.

## Security boundaries

- Tokens cannot reach account credentials, QR login, system settings, card contents, notification secrets or token management.
- Tokens cannot ship, confirm shipment or change order prices; those stay with built-in automation or a human.
- `orders:read` includes recipient name, phone and address; that data reaches the model service your agent uses, so decide whether that is acceptable.
- Buyer messages may try to steer the agent. The Skill treats them as data, but the real safeguards are least privilege, the write budget and the audit log.
- Use HTTPS across machines.

Related: [Admin API](Admin-API), [Request Pacing and Risk Control](Request-Pacing-and-Risk-Control).

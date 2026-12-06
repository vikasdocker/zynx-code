# Architecture Audit — Zynx platform

Date: 2026-12-06
Scope: `zynx-code` CLI + Zynx web app (`~/zynx-chat` on the Oracle VM) + deployment.

## 1. What exists today (verified)

### Zynx web app (`zynx-chat`)
- **Runtime:** plain Node.js 18 `http` server (`server.js`, ~550 lines), no framework.
- **Storage:** single JSON file `data/db.json` (users, sessions, chats, apiTokens, usage). Read-modify-write per request, atomic rename on save.
- **Auth:** email+password (scrypt, per-user salt), plus Google OAuth (authorization code flow). Sessions are random tokens in an HttpOnly/SameSite=Lax/Secure cookie.
- **API tokens:** `zynx_…` tokens, stored as SHA-256 hashes, used by the CLI via `Authorization: Bearer`.
- **Model access:** proxied to FreeLLMAPI at `127.0.0.1:3011/v1/chat/completions` (OpenAI-compatible), SSE streaming, server-side API key.
- **Limits:** per-minute rate limits + free-plan quotas (5-hour session window, weekly cap, shared web+CLI pool).
- **Frontend:** single-file `public/index.html` (~1000 lines, vanilla JS, no build step). Login, guest mode, chat, sidebar, settings, CLI panel.
- **Deployment:** Oracle Cloud VM `140.238.227.216`, systemd `zynx-chat.service`, Cloudflare tunnel `calcspace` (`/etc/cloudflared/calcspace.yml`) → `https://zynx.blueflutex.in`.

### Zynx Code CLI (`zynx-code`)
- **Runtime:** zero-dependency Node.js 18+ (`bin/zynx.js`, ~600 lines, single file).
- **Model access:** `POST https://zynx.blueflutex.in/api/cli/chat` with a Bearer token; SSE parsing by hand.
- **Tools:** `list_files`, `read_file`, `write_file`, `edit_file`, `search`, `run_command` (blocking `spawnSync`).
- **Agent loop:** single loop, max 12 rounds, parses ```tool fenced JSON blocks.
- **Permissions:** one yes/no prompt per tool call (`a` = always this session).
- **Distribution:** `zynx-code.tgz` served from the web app's `/downloads/`, plus `install.sh` / `install.ps1`.

## 2. Gaps against the master engineering prompt

| Area | Status | Notes |
|---|---|---|
| Agent loop | Partial | No loop detection, no context budget, no parallel tool calls, no cancellation, no verification step. |
| Filesystem engine | Partial | 4 tools. Missing `read_directory`, `apply_patch`, `move/rename/delete`, `glob`, `grep`, `metadata`, `diff`. |
| Terminal engine | Partial | Blocking `spawnSync`, no streaming, no background processes, no PTY, no process management. |
| Local companion | Missing | No WebSocket companion, no device pairing. |
| Project intelligence | Missing | No symbol index, no LSP, no dependency graph. |
| Subagents | Missing | Single agent only. |
| Permission engine | Partial | Only per-call prompt; no policy levels, categories or secret protection. |
| Git integration | Missing | No git tools. |
| Sessions / memory | Missing | History is in-memory only; no persistence, no AGENTS.md support. |
| MCP / skills | Missing | No MCP client, no skills loader. |
| Provider engine | Partial | Single OpenAI-compatible endpoint; model is fixed server-side. |
| CLI UX | Partial | No subcommands (`plan`, `build`, `doctor`, `models`, `sessions`, …). |
| Web runtime integration | Missing | Web chat and CLI are separate execution paths. |
| Reliability | Partial | No structured logging, no audit trail, no session recovery. |
| Tests | Missing | No automated tests in either component. |

## 3. Constraints / engineering reasons

- The CLI is distributed as a tarball and installed without npm dependencies; keeping it dependency-free preserves the one-command install.
- `db.json` is adequate at current scale but is the main scaling limit for the web app (single writer).
- The web app and CLI share the same upstream model key, so all surfaces must share the quota pool (already implemented).
- The hosted web UI cannot touch a user's local disk without a local companion; that component is a separate security boundary.

## 4. Preserve

- Zero-dependency CLI (Node built-ins only).
- Existing web auth, Google OAuth, token hashing, quotas and deployment.
- Existing download URLs (`/downloads/zynx-code.tgz`, `install.sh`, `install.ps1`).

# Implementation Roadmap

Dependency-aware, smallest reversible phases. Each phase must leave the CLI usable.

## P0 — Foundation (this delivery)
- [x] Phase 0 audit (`ARCHITECTURE_AUDIT.md`, `CAPABILITY_MATRIX.md`)
- [x] Split the single-file CLI into modules (`src/…`) with the same zero-dependency constraint
- [x] Central permission policy engine (ALLOW / ASK / DENY, categories, protected paths)
- [x] Native filesystem engine (read/write/edit/patch/move/delete/glob/grep/metadata/diff)
- [x] Real terminal engine: streaming stdout/stderr, exit codes, timeout, cancellation, background process registry
- [x] Git tools (status/diff/log/branch/add/commit/checkout/stash/restore/blame)
- [x] Agent loop hardening: loop detection, round + context budgets, parallel read-only tools, SIGINT cancellation
- [x] Session persistence + `--continue`, project instructions (`AGENTS.md`, `ZYNX.md`)
- [x] CLI subcommands: `chat`, `run`, `plan`, `build`, `doctor`, `tools`, `permissions`, `sessions`, `status`, `models`, `agents`, `skills`
- [x] Automated tests (`node --test`) for tools and permissions

## P1 — Next (delivered in v1.2)
- [x] Skills loader (`~/.zynx/skills`, `.zynx/skills`) with auto-discovery
- [x] MCP client (STDIO + Streamable HTTP), tool discovery/execution behind the permission engine
- [x] Structured audit trail (`~/.zynx/logs/audit-*.jsonl`) + `zynx logs`
- [x] Session recovery (status tracking, resume after interruption)
- [x] `zynx mcp [tools]` / `zynx skills` management commands

## P2 (delivered in v1.3)
- [x] Subagent orchestration (`explore`, `plan`, `general`) with isolated context and role tool policies
- [x] Project intelligence: incremental file index, symbol extraction, imports, endpoints, config analysis
- [x] Context compaction (summarized old turns)
- [ ] Web UI: stream agent steps (tool calls/results) into the chat, permission requests over SSE (blocked on the shared-runtime design)

## P3
- [ ] Local companion (WebSocket, device pairing, auth) for host computer control
- [ ] PTY sessions
- [ ] LSP integration
- [ ] Multi-provider engine (Anthropic/OpenRouter/local)
- [ ] Shared runtime between web and CLI sessions

## Acceptance tests (incremental)
- A/B/C: codebase explanation, feature creation, multi-file edit (manual + scripted in `tests/`)
- D: real `npm test` / build execution
- E: controlled failure → fix
- F: git branch + diff
- H: permission allow/ask/deny
- J: path traversal, secret protection, injection

Tests G (companion), I (session recovery) depend on P2/P3.

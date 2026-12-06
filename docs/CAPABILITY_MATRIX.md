# Capability Matrix

Legend: ✅ implemented · 🟡 partial · ⛔ missing

| Capability | Before this delivery | After this delivery (CLI v1.1) |
|---|---|---|
| Multi-round tool loop | ✅ (max 12) | ✅ (budget + loop detection) |
| Parallel read-only tools | ⛔ | ✅ |
| Loop detection | ⛔ | ✅ (repeated call hash) |
| Context budget | ⛔ | ✅ (history trimming) |
| Cancellation (Ctrl+C) | 🟡 (stream only) | ✅ (stream + tools/processes) |
| Streaming tool output | ⛔ | ✅ (stdout/stderr live) |
| Filesystem tools | 🟡 4 | ✅ 14 |
| Path traversal protection | ✅ (basic) | ✅ (boundary + symlink + protected paths) |
| Terminal | 🟡 blocking only | ✅ streaming, timeout, kill, background registry |
| Multi-shell (PowerShell/CMD/Bash/WSL) | 🟡 (system default) | ✅ (`--shell`, per-command) |
| Git tools | ⛔ | ✅ 11 |
| Permission engine (ALLOW/ASK/DENY) | 🟡 per-call prompt | ✅ categories + policy file + protected secrets |
| Secret protection (.env, SSH, tokens) | ⛔ | ✅ (DENY by default) |
| Sessions / memory | ⛔ | ✅ persisted + `--continue` + recovery |
| Project instructions (AGENTS.md/ZYNX.md) | ⛔ | ✅ |
| Audit logging | ⛔ | ✅ JSONL + `zynx logs` |
| MCP | ⛔ | ✅ STDIO + HTTP, permission-gated |
| Skills | ⛔ | ✅ discovery + `read_skill` tool |
| Subagents | ⛔ | ✅ explore/plan/general (isolated context) |
| Project index / LSP | ⛔ | 🟡 regex index, symbols, imports, routes (no LSP) |
| Local companion | ⛔ | ⛔ (P3) |
| Web ↔ CLI shared runtime | ⛔ | ⛔ (P3) |
| Tests | ⛔ | ✅ `node --test` for tools + permissions |

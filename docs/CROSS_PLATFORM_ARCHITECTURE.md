# Cross-Platform Architecture

## Principle: one engine, thin adapters

```
Zynx CLI / Desktop launcher / Local companion
                    │
                    ▼
        Shared agent runtime  (src/agent.js, src/repl.js)
                    │
        Tool registry + permission engine (src/tools/*, src/permissions.js)
                    │
                    ▼
        Platform abstraction layer
        ├── src/workspace.js     path normalization, symlink boundaries
        ├── src/tools/shell.js   PowerShell / CMD / bash / zsh / WSL / pwsh
        ├── src/companion.js     outbound relay, OS-agnostic
        └── src/config.js        per-user config/session/log directories
```

Nothing in `src/agent.js` calls an OS API directly. OS differences live in the adapters above.

## Components

| Component | Implementation | Status |
|---|---|---|
| Agent engine | `src/agent.js` | ✅ one engine |
| CLI | `bin/zynx.js` + `src/repl.js` | ✅ |
| Terminal engine | `src/tools/shell.js` | ✅ streaming, background processes |
| Filesystem engine | `src/tools/fs.js`, `src/workspace.js` | ✅ |
| Permission engine | `src/permissions.js` | ✅ |
| Config manager | `src/config.js` (`~/.zynx`) | ✅ |
| Session manager | `src/session.js` | ✅ |
| Model provider | `src/api.js` → Zynx API (OpenAI-compatible upstream) | ✅ |
| Local companion | `src/companion.js` + `/api/companion/*` relay | ✅ (outbound-only long-poll) |
| Update manager | `zynx update` + `latest.json` manifest | ✅ (integrity-verified) |
| Desktop launcher | `desktop/` (Electron chat panel) | ✅ embedded chat |
| Native self-contained binaries | not built | ⛔ roadmap |

## Why no separate desktop backend

The desktop launcher (when built) must spawn the same `zynx` CLI in a terminal
or embed the same engine. No duplicate chatbot backend is allowed.

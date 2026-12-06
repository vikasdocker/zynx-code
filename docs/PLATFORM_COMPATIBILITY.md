# Platform Compatibility

Tested means actually executed in this session on real hardware.

| Platform | Arch | Status | Notes |
|---|---|---|---|
| Windows 10/11 | x64 | ✅ tested | PowerShell + CMD shells, Node 24, git, npm, python, docker detected by `zynx doctor` |
| Windows | ARM64 | ⚪ untested | Node runs on ARM64; no build published |
| macOS | Apple Silicon | ⚪ untested | bash/zsh adapters exist; no build published |
| macOS | Intel | ⚪ untested | same |
| Linux | x64 | ⚪ untested | bash/zsh adapters exist; no build published |
| Linux | ARM64 | ⚪ untested | same |

## Runtime requirements
- Node.js 18+ (the CLI is a Node application today)
- Network access to `https://zynx.blueflutex.in` (HTTPS)
- Optional: git, docker, python, npm (auto-detected, never assumed)

## Terminal compatibility
- Windows Terminal / PowerShell 5.1 / CMD: supported (ANSI colors, Unicode block logo).
- macOS Terminal/iTerm2, Linux terminals: expected, untested here.
- Non-TTY output degrades gracefully (no spinner, plain colors).

## Shells
- Windows: PowerShell, CMD, WSL (`wsl bash`)
- macOS/Linux: `$SHELL` (bash, zsh), plus `bash`, `zsh` explicitly
- Fish is not explicitly wrapped yet.

# Native Distribution Report (v1.9.0)

## Runtime investigation

- Language/runtime: pure CommonJS JavaScript on Node.js (no native modules, no bundler).
- Entry point: `bin/zynx.js`, loading `src/*` via relative `require()` at runtime.
- Runtime resources loaded from disk: `~/.zynx` config/sessions/skills, project `AGENTS.md`/`ZYNX.md`, MCP server processes, shell processes.
- External executables: the user's shell (`powershell`, `bash`, ...), `git`, optional `docker`/`python`/`npm`, MCP server commands.
- No Node native addons and no dynamic `import()` in the app.

## Options compared

| Option | Result |
|---|---|
| Node SEA | Not chosen. Requires bundling every module into one script; our code resolves modules and resources at runtime and spawns external processes. Windows SEA injection also needs `postject` and removal of node.exe's Authenticode signature via `signtool`. High risk, no functional gain over option 2. |
| Bundle the Node runtime | **Chosen.** Ship the official `node`/`node.exe` binary next to the app and launch it. End users install nothing. Same runtime we test with, works on every platform, no bundler, no signature surgery. |
| pkg/nexe-style tools | Unmaintained or lag behind current Node versions; not reliable for a production release. |

Trade-off: artifacts are larger (~90 MB Node runtime), but the CLI payload is ~150 KB and the result is deterministic and testable.

## Implementation

- Windows: `packaging/windows/build.ps1` copies `node.exe` into `runtime\`; `install.ps1` writes shims that call the bundled runtime (falls back to PATH Node if absent).
- macOS: `packaging/macos/build.sh` copies the Node binary into `Zynx.app/Contents/Resources/app/runtime/node`; the app launcher and CLI shim use it.
- Linux: `packaging/linux/build.sh` copies the Node binary into `/opt/zynx-code/runtime/node` (deb/rpm) and the portable bundle; shims prefer it.
- The Windows installer is now an NSIS `Zynx-Code-Setup-<arch>.exe` wrapping the tested PowerShell install/uninstall logic.

## Verification

- Windows: installed the portable package to a temp directory and ran `zynx --version` and `zynx tools` with `node` removed from `PATH` - the bundled runtime served the CLI correctly.
- macOS/Linux: built and verified by the GitHub Actions matrix (no local macOS/Linux hardware).
- Signing/notarization: not available (no certificates); artifacts are unsigned test builds.

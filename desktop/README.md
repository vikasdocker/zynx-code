# Zynx Desktop

A Windows desktop shell for the Zynx coding agent with an embedded chat panel.

It is a thin Electron adapter over the same engine used by `zynx`:

- `desktop/main.js` builds the workspace, tool registry, permission engine and `Agent` from `../src`.
- `desktop/preload.js` exposes a small, allow-listed IPC bridge.
- `desktop/renderer/` contains the chat UI (sidebar, streaming transcript, tool cards, permission prompts, sessions, Plan/Build modes).

No separate chatbot backend is used. Tool calls, permissions, sessions and API requests all run through the existing Zynx Code modules.

## Develop

```powershell
cd desktop
npm install
npm start
```

## Verify

```powershell
npm run smoke          # renderer + IPC bridge + synthetic chat events
npm run startup-test   # builds the real agent runtime and exits
```

## Build

```powershell
npm run icon
npm run build
```

The portable executable is written to `../release-desktop/Zynx Desktop.exe`.

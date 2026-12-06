# Distribution Roadmap

## Delivered (verified on this machine)
- [x] Versioned release tarball + `latest.json` manifest (version, URL, SHA-256)
- [x] `zynx update` - checks the manifest, verifies SHA-256, replaces the app, keeps config/sessions
- [x] Windows per-user installer (`packaging/windows/install.ps1`): `%LOCALAPPDATA%\Blueflutex\Zynx`, PATH, Start Menu shortcut, HKCU uninstall entry
- [x] Windows uninstaller (`packaging/windows/uninstall.ps1`): removes app files, PATH entry, shortcut, registry entry; keeps user data unless `-PurgeData`
- [x] Portable install script (`install.sh` / `install.ps1` on the website)
- [x] GitHub Actions build matrix workflow definition (`.github/workflows/release.yml`)

## Verified by GitHub Actions (run 47615049669)
- [x] Windows x64 + ARM64 package builds
- [x] macOS Apple Silicon `.dmg` build
- [x] Linux x64 + ARM64 `.deb`, `.rpm` and portable tarballs
- [x] Test matrix: Windows / macOS / Linux x Node 20 + 22

## Next (requires hardware/CI that is not available here)
- [ ] Self-contained executables (Node SEA) for Windows/macOS/Linux
- [ ] MSI (WiX) / NSIS installer
- [ ] macOS `.app` + `.dmg`, Developer ID signing + notarization
- [ ] Linux `.deb` / `.rpm` / AppImage
- [x] Desktop launcher (`desktop/`) - Electron chat panel sharing the same agent engine
- [ ] ARM64 builds on native runners

## Release rule
Nothing is published for a platform until it has been built and tested on that
platform. Unsupported targets stay documented, not faked.

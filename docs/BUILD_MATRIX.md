# Build Matrix

| Target | Artifact | Build method | Published |
|---|---|---|---|
| win-x64 | `zynx-code.tgz` (Node app) | `npm pack` on Windows | ✅ |
| win-x64 | `Zynx-Code-win-x64.zip` | `packaging/build-release.ps1` | ✅ |
| win-x64 | MSI / NSIS setup | WiX / NSIS (toolchain not installed here) | ⛔ |
| win-arm64 | - | needs ARM64 runner | ⛔ |
| darwin-arm64 | - | needs macOS runner | ⛔ |
| darwin-x64 | - | needs macOS runner | ⛔ |
| linux-x64 | - | needs Linux runner | ⛔ |
| linux-arm64 | - | needs Linux runner | ⛔ |

`packaging/build-release.ps1` produces the tarball, the portable zip, `SHA256SUMS`
and `latest.json` from one version number. The GitHub Actions workflow
(`.github/workflows/release.yml`) defines the full matrix for when runners are available.

## Verified CI results (run 47615049669, GitHub Actions)

All test jobs passed on Windows, macOS and Linux with Node 20 and 22.
All packaging jobs succeeded:

| Target | Artifact | Size |
|---|---|---|
| win-x64 | `Zynx-Code-win-x64.zip` (app + install.ps1/uninstall.ps1) | 58 KB |
| win-arm64 | `Zynx-Code-win-x64.zip` (pure-JS app, same content) | 58 KB |
| mac-arm64 | `Zynx-Code-macOS-AppleSilicon.dmg` | 69 KB |
| linux-x64 | `.deb` (amd64), `.rpm` (noarch), `-linux-x64.tar.gz` | 35-44 KB |
| linux-arm64 | `.deb` (arm64), `.rpm` (noarch), `-linux-arm64.tar.gz` | 35-48 KB |

macOS Intel (`macos-13`) was removed from the push matrix because job-level `if` cannot reference `matrix`; it needs a separate optional job or manual dispatch.

## Versioning
- semver in `package.json`; the CLI reports the same version.
- The update manifest points to the latest tarball and its SHA-256.

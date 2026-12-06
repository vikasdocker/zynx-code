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

## Versioning
- semver in `package.json`; the CLI reports the same version.
- The update manifest points to the latest tarball and its SHA-256.

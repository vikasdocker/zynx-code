# Build Windows artifacts (portable zip + installer script bundle).
param([string]$OutDir = "release-win")
$ErrorActionPreference = "Stop"
$root = Split-Path (Split-Path $PSScriptRoot)
Set-Location $root
$pkg = Get-Content "package.json" -Raw | ConvertFrom-Json
$version = $pkg.version
New-Item -ItemType Directory -Force $OutDir | Out-Null

$stage = Join-Path $env:TEMP ("zynx-win-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force $stage | Out-Null
try {
  foreach ($item in @('bin', 'src', 'docs', 'package.json', 'README.md')) {
    Copy-Item (Join-Path $root $item) -Destination $stage -Recurse -Force
  }
  Copy-Item (Join-Path $root 'packaging\windows\install.ps1') $stage -Force
  Copy-Item (Join-Path $root 'packaging\windows\uninstall.ps1') $stage -Force
  if (-not (Test-Path (Join-Path $stage 'bin\zynx.js'))) { throw "Staging failed: bin/zynx.js missing" }

  $readme = @"
Zynx Code v$version (Windows)
============================

Install (per-user):
  powershell -ExecutionPolicy Bypass -File .\install.ps1

Optional flags:
  -InstallDir <dir>    -NoPath    -DesktopShortcut

Uninstall:
  powershell -ExecutionPolicy Bypass -File "`$env:LOCALAPPDATA\Blueflutex\Zynx\uninstall.ps1"

Requires Node.js 18+: https://nodejs.org
"@
  Set-Content -Path (Join-Path $stage "INSTALL.txt") -Value $readme -Encoding ASCII
  Compress-Archive -Path "$stage\*" -DestinationPath (Join-Path $OutDir "Zynx-Code-win-x64.zip") -Force
} finally {
  Remove-Item $stage -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Host "Windows artifacts in $OutDir" -ForegroundColor Green
Get-ChildItem $OutDir | Select-Object Name, Length | Format-Table -AutoSize

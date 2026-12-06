# Build Windows artifacts (portable zip with a bundled Node runtime + installer scripts).
param([string]$OutDir = "release-win")
$ErrorActionPreference = "Stop"
$root = Split-Path (Split-Path $PSScriptRoot)
Set-Location $root
$pkg = Get-Content "package.json" -Raw | ConvertFrom-Json
$version = $pkg.version
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
New-Item -ItemType Directory -Force $OutDir | Out-Null

$stage = Join-Path $env:TEMP ("zynx-win-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force $stage | Out-Null
try {
  foreach ($item in @('bin', 'src', 'docs', 'package.json', 'README.md')) {
    Copy-Item (Join-Path $root $item) -Destination $stage -Recurse -Force
  }
  # Bundle the Node runtime so end users do not need Node installed.
  $nodeExe = (Get-Command node).Source
  New-Item -ItemType Directory -Force (Join-Path $stage 'runtime') | Out-Null
  Copy-Item $nodeExe (Join-Path $stage 'runtime\node.exe') -Force
  Copy-Item (Join-Path $root 'packaging\windows\install.ps1') $stage -Force
  Copy-Item (Join-Path $root 'packaging\windows\uninstall.ps1') $stage -Force
  if (-not (Test-Path (Join-Path $stage 'bin\zynx.js'))) { throw "Staging failed: bin/zynx.js missing" }
  if (-not (Test-Path (Join-Path $stage 'runtime\node.exe'))) { throw "Staging failed: runtime/node.exe missing" }

  $readme = @"
Zynx Code v$version (Windows, self-contained)
=============================================

Includes its own Node.js runtime - nothing else to install.

Install (per-user):
  powershell -ExecutionPolicy Bypass -File .\install.ps1

Optional flags:
  -InstallDir <dir>    -NoPath    -DesktopShortcut

Uninstall:
  powershell -ExecutionPolicy Bypass -File "`$env:LOCALAPPDATA\Blueflutex\Zynx\uninstall.ps1"
"@
  Set-Content -Path (Join-Path $stage "INSTALL.txt") -Value $readme -Encoding ASCII
  Compress-Archive -Path "$stage\*" -DestinationPath (Join-Path $OutDir "Zynx-Code-win-$arch.zip") -Force

  # Keep an unpacked staging folder for the NSIS installer.
  $nsisStage = Join-Path $OutDir "stage"
  Remove-Item $nsisStage -Recurse -Force -ErrorAction SilentlyContinue
  Copy-Item $stage $nsisStage -Recurse -Force
} finally {
  Remove-Item $stage -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Host "Windows artifacts in $OutDir" -ForegroundColor Green
Get-ChildItem $OutDir | Select-Object Name, Length | Format-Table -AutoSize

# Build Windows artifacts (portable zip + installer script bundle).
param([string]$OutDir = "release-win")
$ErrorActionPreference = "Stop"
$root = Split-Path (Split-Path $PSScriptRoot)
Set-Location $root
$pkg = Get-Content "package.json" -Raw | ConvertFrom-Json
$version = $pkg.version
New-Item -ItemType Directory -Force $OutDir | Out-Null

npm pack | Out-Null
$tgz = Get-ChildItem *.tgz | Select-Object -First 1
$stage = Join-Path $env:TEMP ("zynx-win-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force $stage | Out-Null
tar -xzf $tgz.FullName -C $stage --strip-components=1
Copy-Item "packaging\windows\install.ps1", "packaging\windows\uninstall.ps1" $stage -Force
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
Remove-Item $stage -Recurse -Force
Remove-Item $tgz.FullName

Write-Host "Windows artifacts in $OutDir" -ForegroundColor Green
Get-ChildItem $OutDir | Select-Object Name, Length | Format-Table -AutoSize

# Zynx Code installer (Windows, per-user by default)
param(
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA "Blueflutex\Zynx"),
  [string]$Source = "",
  [switch]$NoPath,
  [switch]$DesktopShortcut
)
$ErrorActionPreference = "Stop"
if (-not $Source) { $Source = "https://zynx.blueflutex.in/downloads/zynx-code.tgz" }

if (-not (Get-Command node -ErrorAction SilentlyContinue)) { throw "Node.js 18+ is required: https://nodejs.org" }
if ($env:OS -ne "Windows_NT") { throw "This installer is for Windows. On macOS/Linux use install.sh." }

$appDir = Join-Path $InstallDir "app"
$binDir = Join-Path $InstallDir "bin"
$tgz = Join-Path $env:TEMP ("zynx-install-" + [guid]::NewGuid().ToString("N") + ".tgz")

if ($Source -match '^https?://') {
  Write-Host "Downloading Zynx Code..."
  Invoke-WebRequest -Uri $Source -OutFile $tgz -UseBasicParsing
} else {
  Copy-Item -LiteralPath $Source -Destination $tgz -Force
}

New-Item -ItemType Directory -Force -Path $appDir, $binDir | Out-Null
Get-ChildItem -LiteralPath $appDir -Force -ErrorAction SilentlyContinue | Remove-Item -Recurse -Force
tar -xzf $tgz -C $appDir --strip-components=1
Remove-Item -LiteralPath $tgz -Force

Set-Content -Path (Join-Path $binDir "zynx.cmd") -Encoding ASCII -Value "@echo off`r`nnode `"$appDir\bin\zynx.js`" %*"
Set-Content -Path (Join-Path $binDir "zynx.ps1") -Encoding ASCII -Value "& node `"$appDir\bin\zynx.js`" @args"

if (-not $NoPath) {
  $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
  if (-not $userPath) { $userPath = "" }
  if ($userPath -notlike "*$binDir*") {
    [Environment]::SetEnvironmentVariable("Path", ($userPath.TrimEnd(';') + ";" + $binDir), "User")
  }
  if ($env:Path -notlike "*$binDir*") { $env:Path = $env:Path.TrimEnd(';') + ";" + $binDir }
}

$ws = New-Object -ComObject WScript.Shell
$startMenu = Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs"
$lnk = $ws.CreateShortcut((Join-Path $startMenu "Zynx Code.lnk"))
$lnk.TargetPath = Join-Path $binDir "zynx.cmd"
$lnk.WorkingDirectory = $env:USERPROFILE
$lnk.Description = "Zynx Code - autonomous coding agent"
$lnk.Save()
if ($DesktopShortcut) {
  $desk = $ws.CreateShortcut((Join-Path ([Environment]::GetFolderPath('Desktop')) "Zynx Code.lnk"))
  $desk.TargetPath = Join-Path $binDir "zynx.cmd"
  $desk.WorkingDirectory = $env:USERPROFILE
  $desk.Save()
}

Copy-Item -LiteralPath (Join-Path $PSScriptRoot "uninstall.ps1") -Destination (Join-Path $InstallDir "uninstall.ps1") -Force
$version = (Get-Content (Join-Path $appDir "package.json") -Raw | ConvertFrom-Json).version
$key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ZynxCode"
New-Item -Path $key -Force | Out-Null
Set-ItemProperty $key DisplayName "Zynx Code"
Set-ItemProperty $key DisplayVersion $version
Set-ItemProperty $key Publisher "Blueflutex"
Set-ItemProperty $key InstallLocation $InstallDir
Set-ItemProperty $key DisplayIcon "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
Set-ItemProperty $key UninstallString "powershell.exe -NoProfile -ExecutionPolicy Bypass -File `"$(Join-Path $InstallDir 'uninstall.ps1')`""
Set-ItemProperty $key NoModify 1 -Type DWord
Set-ItemProperty $key NoRepair 1 -Type DWord

Write-Host ""
Write-Host "Zynx Code v$version installed to $InstallDir" -ForegroundColor Green
Write-Host "Run: zynx   (open a new terminal if PATH was just added)" -ForegroundColor Cyan

# Zynx Code CLI installer (Windows PowerShell)
$ErrorActionPreference = "Stop"

$base = if ($env:ZYNX_DOWNLOAD_URL) { $env:ZYNX_DOWNLOAD_URL } else { "https://zynx.blueflutex.in/downloads" }
$dir  = Join-Path $env:USERPROFILE ".zynx\cli"
$bin  = Join-Path $env:USERPROFILE ".zynx\bin"

if (-not (Get-Command node -ErrorAction SilentlyContinue)) { Write-Error "Node.js 18+ is required: https://nodejs.org"; exit 1 }

New-Item -ItemType Directory -Force -Path $dir, $bin | Out-Null
Write-Host "Downloading Zynx Code CLI..."
$tgz = Join-Path $env:TEMP "zynx-code.tgz"
Invoke-WebRequest -Uri "$base/zynx-code.tgz" -OutFile $tgz -UseBasicParsing

Remove-Item -Recurse -Force (Join-Path $dir "bin"), (Join-Path $dir "package.json"), (Join-Path $dir "README.md") -ErrorAction SilentlyContinue
tar -xzf $tgz -C $dir --strip-components=1

$cmd = Join-Path $bin "zynx.cmd"
Set-Content -Path $cmd -Encoding ASCII -Value "@echo off`r`nnode `"$dir\bin\zynx.js`" %*"

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not $userPath) { $userPath = "" }
if ($userPath -notlike "*$bin*") {
  [Environment]::SetEnvironmentVariable("Path", ($userPath.TrimEnd(';') + ";" + $bin), "User")
}
# Make it work in the current window too
if ($env:Path -notlike "*$bin*") { $env:Path = $env:Path.TrimEnd(';') + ";" + $bin }

Write-Host ""
Write-Host "Installed. You can use it right now in this window:" -ForegroundColor Green
Write-Host "  zynx login" -ForegroundColor Cyan
Write-Host "(New terminals will have zynx on PATH automatically.)" -ForegroundColor DarkGray

# Build a release: tarball, portable zip (Windows), checksums and update manifest.
param([string]$OutDir = "release")
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot
Set-Location $root

$pkg = Get-Content "package.json" -Raw | ConvertFrom-Json
$version = $pkg.version
New-Item -ItemType Directory -Force $OutDir | Out-Null

npm pack | Out-Null
$tgz = Get-ChildItem *.tgz | Select-Object -First 1
Copy-Item $tgz.FullName (Join-Path $OutDir "zynx-code.tgz") -Force

$hash = (Get-FileHash (Join-Path $OutDir "zynx-code.tgz") -Algorithm SHA256).Hash.ToLower()
[ordered]@{
  version     = $version
  url         = "/downloads/zynx-code.tgz"
  sha256      = $hash
  publishedAt = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
} | ConvertTo-Json | ForEach-Object { [System.IO.File]::WriteAllText((Join-Path $OutDir "latest.json"), $_, (New-Object System.Text.UTF8Encoding($false))) }
"$hash  zynx-code.tgz" | Set-Content (Join-Path $OutDir "SHA256SUMS") -Encoding ascii

$stage = Join-Path $env:TEMP ("zynx-stage-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force $stage | Out-Null
tar -xzf $tgz.FullName -C $stage --strip-components=1
Copy-Item "packaging\windows\install.ps1", "packaging\windows\uninstall.ps1" $stage -Force
Compress-Archive -Path "$stage\*" -DestinationPath (Join-Path $OutDir "Zynx-Code-win-x64.zip") -Force
Remove-Item $stage -Recurse -Force
Remove-Item $tgz.FullName

Write-Host "Built Zynx Code v$version" -ForegroundColor Green
Get-ChildItem $OutDir | Select-Object Name, Length | Format-Table -AutoSize

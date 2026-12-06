# Zynx Code uninstaller (Windows)
param(
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA "Blueflutex\Zynx"),
  [switch]$PurgeData
)
$binDir = Join-Path $InstallDir "bin"

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath) {
  $parts = $userPath.Split(';') | Where-Object { $_ -and ($_.TrimEnd('\') -ne $binDir.TrimEnd('\')) }
  [Environment]::SetEnvironmentVariable("Path", ($parts -join ';'), "User")
}

Remove-Item -LiteralPath (Join-Path $env:APPDATA "Microsoft\Windows\Start Menu\Programs\Zynx Code.lnk") -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath (Join-Path ([Environment]::GetFolderPath('Desktop')) "Zynx Code.lnk") -Force -ErrorAction SilentlyContinue
Remove-Item -Path "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\ZynxCode" -Recurse -Force -ErrorAction SilentlyContinue
Remove-Item -LiteralPath $InstallDir -Recurse -Force -ErrorAction SilentlyContinue

if ($PurgeData) {
  Remove-Item -LiteralPath (Join-Path $env:USERPROFILE ".zynx") -Recurse -Force -ErrorAction SilentlyContinue
  Write-Host "Zynx Code removed, including user data and sessions." -ForegroundColor Yellow
} else {
  Write-Host "Zynx Code removed. User data kept in $env:USERPROFILE\.zynx (use -PurgeData to delete)." -ForegroundColor Green
}

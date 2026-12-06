param(
  [string]$OutDir = (Join-Path $PSScriptRoot '..\assets')
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing

$OutDir = [System.IO.Path]::GetFullPath($OutDir)
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

$size = 256
$bmp = New-Object System.Drawing.Bitmap($size, $size)
$g = [System.Drawing.Graphics]::FromImage($bmp)
$g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
$g.Clear([System.Drawing.Color]::Transparent)

$rect = New-Object System.Drawing.Rectangle(4, 4, 248, 248)
$limeA = [System.Drawing.Color]::FromArgb(220, 252, 130)
$limeB = [System.Drawing.Color]::FromArgb(176, 234, 66)
$gradient = New-Object System.Drawing.Drawing2D.LinearGradientBrush($rect, $limeA, $limeB, 45)
$g.FillEllipse($gradient, $rect)

$ink = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(17, 22, 10))
$points = @(
  (New-Object System.Drawing.Point(128, 73)),
  (New-Object System.Drawing.Point(183, 128)),
  (New-Object System.Drawing.Point(128, 183)),
  (New-Object System.Drawing.Point(73, 128))
)
$g.FillPolygon($ink, $points)

$pngPath = Join-Path $OutDir 'icon.png'
$bmp.Save($pngPath, [System.Drawing.Imaging.ImageFormat]::Png)

$pngBytes = [System.IO.File]::ReadAllBytes($pngPath)
$ms = New-Object System.IO.MemoryStream
$writer = New-Object System.IO.BinaryWriter($ms)
$writer.Write([UInt16]0)
$writer.Write([UInt16]1)
$writer.Write([UInt16]1)
$writer.Write([Byte]0)
$writer.Write([Byte]0)
$writer.Write([Byte]0)
$writer.Write([Byte]0)
$writer.Write([UInt16]1)
$writer.Write([UInt16]32)
$writer.Write([UInt32]$pngBytes.Length)
$writer.Write([UInt32]22)
$writer.Write($pngBytes)
$writer.Flush()

$icoPath = Join-Path $OutDir 'icon.ico'
[System.IO.File]::WriteAllBytes($icoPath, $ms.ToArray())

$writer.Dispose()
$ms.Dispose()
$gradient.Dispose()
$ink.Dispose()
$g.Dispose()
$bmp.Dispose()

Write-Host "Wrote $icoPath and $pngPath"

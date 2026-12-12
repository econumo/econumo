# Packs the Store build of Econumo.exe (make desktop-windows-exe
# DESKTOP_CHANNEL=msstore) and its msix-assets logos into an unsigned .msix with
# the Windows SDK's makeappx. Partner Center signs the package it is given.
#
# .\msix.ps1 -Exe dist\desktop\windows\Econumo.exe -Assets dist\desktop\windows\msix-assets `
#   -Version 1.8.1.0 -IdentityName <name> -Publisher 'CN=...' -PublisherDisplayName <name> -Out Econumo.msix
param(
    [Parameter(Mandatory)][string]$Exe,
    [Parameter(Mandatory)][string]$Assets,
    [Parameter(Mandatory)][string]$Version,
    [Parameter(Mandatory)][string]$IdentityName,
    [Parameter(Mandatory)][string]$Publisher,
    [Parameter(Mandatory)][string]$PublisherDisplayName,
    [Parameter(Mandatory)][string]$Out
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

if ($Version -notmatch '\A\d{1,5}\.\d{1,5}\.\d{1,5}\.0\z') { throw "Version must be X.Y.Z.0, got '$Version'" }
foreach ($part in $Version.Split('.')) {
    if ([int]$part -gt 65535) { throw "each part of Version must be at most 65535, got '$Version'" }
}
$fields = [ordered]@{
    '__IDENTITY_NAME__'          = $IdentityName
    '__PUBLISHER__'              = $Publisher
    '__PUBLISHER_DISPLAY_NAME__' = $PublisherDisplayName
    '__VERSION__'                = $Version
}
foreach ($key in $fields.Keys) {
    $value = $fields[$key]
    if ([string]::IsNullOrWhiteSpace($value)) { throw "$key must not be empty" }
    if ($value -match "[`r`n]") { throw "$key must be a single line" }
}
if (-not (Test-Path -LiteralPath $Exe -PathType Leaf)) { throw "no exe at $Exe" }
$logos = 'StoreLogo.png', 'Square150x150Logo.png', 'Square44x44Logo.png'
foreach ($logo in $logos) {
    if (-not (Test-Path -LiteralPath (Join-Path $Assets $logo) -PathType Leaf)) { throw "no $logo in $Assets" }
}

$kits = "${env:ProgramFiles(x86)}\Windows Kits\10\bin"
$makeappx = Get-ChildItem $kits -Recurse -Filter makeappx.exe -ErrorAction SilentlyContinue |
    Where-Object FullName -match '\\x64\\' | Sort-Object FullName -Descending | Select-Object -First 1
if (-not $makeappx) { throw "makeappx.exe (Windows SDK) not found under $kits" }

$layout = Join-Path ([System.IO.Path]::GetTempPath()) ("econumo-msix-" + [guid]::NewGuid())
New-Item -ItemType Directory -Force (Join-Path $layout 'Assets') | Out-Null
try {
    Copy-Item -LiteralPath $Exe (Join-Path $layout 'Econumo.exe')
    foreach ($logo in $logos) { Copy-Item -LiteralPath (Join-Path $Assets $logo) (Join-Path $layout "Assets\$logo") }

    $manifest = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'AppxManifest.xml') -Raw
    foreach ($key in $fields.Keys) {
        if (-not $manifest.Contains($key)) { throw "the manifest template has no $key" }
        $manifest = $manifest.Replace($key, [System.Security.SecurityElement]::Escape($fields[$key]))
    }
    if ($manifest -match '__[A-Z_]+__') { throw "the manifest still holds a placeholder: $($Matches[0])" }
    [void][xml]$manifest
    [System.IO.File]::WriteAllText((Join-Path $layout 'AppxManifest.xml'), $manifest, [System.Text.UTF8Encoding]::new($false))

    $outPath = [System.IO.Path]::GetFullPath($Out)
    New-Item -ItemType Directory -Force (Split-Path $outPath) | Out-Null
    Write-Host "makeappx: $($makeappx.FullName)"
    & $makeappx.FullName pack /o /d $layout /p $outPath
    if ($LASTEXITCODE -ne 0) { throw "makeappx pack exited $LASTEXITCODE" }
    if (-not (Test-Path -LiteralPath $outPath -PathType Leaf)) { throw "makeappx wrote no $outPath" }
    Write-Host "Packed $outPath ($IdentityName $Version, unsigned)"
} finally {
    Remove-Item -LiteralPath $layout -Recurse -Force -ErrorAction SilentlyContinue
}

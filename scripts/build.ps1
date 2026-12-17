# TidySafe: release builds on the PC (SPEC 4.4, C66) into dist\:
#   dist\tidysafe         darwin/arm64, the Mac program (scripts\mac-kit.ps1 copies it to the Mac)
#   dist\tidysafe-pc.exe  windows/amd64, the PC app: double-click it to install or update (SPEC 20.3)
#
#   powershell -ExecutionPolicy Bypass -File scripts\build.ps1 [-Version v]
#
# The PC app's icon, manifest and version information come from cmd\tidysafe-pc\rsrc_windows_amd64.syso,
# which is committed (SPEC App. I.4); this script needs no other tool than Go.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param([string]$Version)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

function Invoke-Native {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe failed (exit $LASTEXITCODE)" }
}

Push-Location $root
$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    if (-not $Version) {
        $Version = (& git describe --tags --always --dirty)
        if ($LASTEXITCODE -ne 0 -or -not $Version) { throw 'git describe failed' }
    }
    if ($Version -notmatch '^[A-Za-z0-9._+-]+$') { throw "invalid version: $Version" }
    if ($Version -like '*-dirty') { Write-Host "note: there are uncommitted changes ($Version)" -ForegroundColor Yellow }
    New-Item -ItemType Directory -Force (Join-Path $root 'dist') | Out-Null
    $env:CGO_ENABLED = '0'

    Write-Host "== dist\tidysafe (darwin/arm64) $Version"
    $env:GOOS = 'darwin'; $env:GOARCH = 'arm64'
    Invoke-Native go @('build', '-trimpath', '-ldflags', "-s -w -X main.version=$Version", '-o', 'dist\tidysafe', './cmd/tidysafe')

    Write-Host "== dist\tidysafe-pc.exe (windows/amd64) $Version"
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    Invoke-Native go @('build', '-trimpath', '-ldflags', "-s -w -H=windowsgui -X main.version=$Version", '-o', 'dist\tidysafe-pc.exe', './cmd/tidysafe-pc')
} finally {
    foreach ($k in @($saved.Keys)) {
        if ($saved[$k]) { Set-Item "env:$k" $saved[$k] } else { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    Pop-Location
}
Get-ChildItem (Join-Path $root 'dist') -File | Where-Object { $_.Name -in 'tidysafe', 'tidysafe-pc.exe' } |
    Select-Object Name, @{ n = 'MB'; e = { [math]::Round($_.Length / 1MB, 1) } } | Format-Table -AutoSize

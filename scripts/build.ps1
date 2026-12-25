# TidySafe: release builds on the PC (SPEC 4.4, C66) into dist\:
#   dist\tidysafe         darwin/arm64, the Mac program (scripts\mac-kit.ps1 copies it to the Mac)
#   dist\tidysafe-pc.exe  windows/amd64, the PC app with the Mac program inside: double-click it to install or update (SPEC 20.3, 20.3.1)
#   dist\licenses        the licence texts that go with a release (SPEC 4.5)
#
#   powershell -ExecutionPolicy Bypass -File scripts\build.ps1 [-Version v]
#
# The PC app's icon, manifest and version information come from cmd\tidysafe-pc\rsrc_windows_amd64.syso,
# which is committed (SPEC App. I.4); this script needs no other tool than Go.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param([string]$Version)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot 'version.ps1')

function Invoke-Native {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe failed (exit $LASTEXITCODE)" }
}

$kit = Join-Path $root 'internal\pcsetup\kit'
# Clear-Kit leaves only what git tracks in the kit folder, so tests and go build stay small.
function Clear-Kit {
    Get-ChildItem -Force $kit | Where-Object { $_.Name -notin '.gitignore', 'README.txt' } | Remove-Item -Recurse -Force
}

Push-Location $root
$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    if (-not $Version) {
        $Version = Get-BuildVersion
    }
    if ($Version -notmatch '^[A-Za-z0-9._+-]+$') { throw "invalid version: $Version" }
    if ($Version -like '*-dirty') { Write-Host "note: there are uncommitted changes ($Version)" -ForegroundColor Yellow }
    New-Item -ItemType Directory -Force (Join-Path $root 'dist') | Out-Null
    $env:CGO_ENABLED = '0'

    Write-Host "== dist\tidysafe (darwin/arm64) $Version"
    $env:GOOS = 'darwin'; $env:GOARCH = 'arm64'
    Invoke-Native go @('build', '-trimpath', '-ldflags', "-s -w -X main.version=$Version", '-o', 'dist\tidysafe', './cmd/tidysafe')

    # The PC app carries the Mac kit (SPEC 20.3.1, C111): the Mac program of this build, the installer
    # and its files with LF line ends, and the example settings. The folder is emptied again below.
    Write-Host "== Mac kit for the PC app"
    Clear-Kit
    New-Item -ItemType Directory -Force (Join-Path $kit 'bin') | Out-Null
    Copy-Item (Join-Path $root 'dist\tidysafe') (Join-Path $kit 'bin\tidysafe')
    foreach ($f in 'deploy\mac\install.sh', 'deploy\mac\uninstall.sh', 'deploy\mac\golive-check.sh', 'deploy\launchd\tidysafe.plist', 'deploy\launchd\tidysafe-ingest.plist', 'deploy\launchd\tidysafe-pf.plist', 'deploy\launchd\tidysafe-llm.plist', 'deploy\pf\tidysafe.anchor', 'deploy\ssh\tidysafe-sshd.conf', 'configs\policy.example.yaml', 'configs\rules.example.yaml') {
        $text = [IO.File]::ReadAllText((Join-Path $root $f)) -replace "`r`n", "`n"
        [IO.File]::WriteAllText((Join-Path $kit (Split-Path -Leaf $f)), $text, (New-Object Text.UTF8Encoding($false)))
    }

    Write-Host "== dist\tidysafe-pc.exe (windows/amd64) $Version"
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    Invoke-Native go @('build', '-trimpath', '-ldflags', "-s -w -H=windowsgui -X main.version=$Version", '-o', 'dist\tidysafe-pc.exe', './cmd/tidysafe-pc')

    # The licence texts go with the program (SPEC 4.5, C187): GPL-3.0, the list, and the texts of the Go modules as built.
    Write-Host "== dist\licenses"
    $env:GOOS = $saved.GOOS; $env:GOARCH = $saved.GOARCH
    $licenses = Join-Path $root 'dist\licenses'
    New-Item -ItemType Directory -Force $licenses | Out-Null
    Copy-Item (Join-Path $root 'LICENSE'), (Join-Path $root 'THIRD_PARTY_LICENSES') $licenses
    Invoke-Native go @('run', './tools/licences', 'dist\licenses\Go-modules.txt')
} finally {
    Clear-Kit
    foreach ($k in @($saved.Keys)) {
        if ($saved[$k]) { Set-Item "env:$k" $saved[$k] } else { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    Pop-Location
}
Get-ChildItem (Join-Path $root 'dist') -File | Where-Object { $_.Name -in 'tidysafe', 'tidysafe-pc.exe' } |
    Select-Object Name, @{ n = 'MB'; e = { [math]::Round($_.Length / 1MB, 1) } } | Format-Table -AutoSize

# TidySafe: local quality gate on the PC (SPEC 23.6, D28), the PC counterpart of `make check`.
# Runs jobs of the CI runner that RestoreSafe, TidySafe and DeskSafe share (github.com/phsc84/safekit,
# docs/SPEC-ci.md), with the settings in scripts\ci\ci.json: privacy guard, gofmt, go vet, staticcheck,
# govulncheck and deadcode (windows/amd64 and darwin/arm64), go test, with -race too when a gcc is
# installed; optional fuzzing (-Fuzz). GitHub runs the same jobs.
# The platform tests (journal locking, fsync, ...) skip on Windows: run scripts\mac-test.ps1 for them.
#
#   powershell -ExecutionPolicy Bypass -File scripts\check.ps1 [-Fuzz] [-FuzzTime 60s]
#   -InstallHook   once after cloning: install the pre-commit privacy guard (like `make hooks`)
#
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param(
    [switch]$InstallHook,
    [switch]$Fuzz,
    [ValidatePattern('^\d+(s|m)$')][string]$FuzzTime = '60s'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

if ($InstallHook) {
    # Same hook as `make hooks` (SPEC 4.3); LF endings, no BOM, run by Git Bash.
    $hooks = Join-Path $root '.git\hooks'
    New-Item -ItemType Directory -Force $hooks | Out-Null
    [IO.File]::WriteAllText((Join-Path $hooks 'pre-commit'), "#!/bin/sh`nexec scripts/check-private.sh`n", (New-Object Text.UTF8Encoding($false)))
    Write-Host 'pre-commit hook installed'
    exit 0
}

$jobs = @('static', 'test', 'race')
if ($Fuzz) { $jobs += 'fuzz' }
Push-Location $root
try {
    & go tool ci -fuzztime $FuzzTime $jobs
    $code = $LASTEXITCODE
} finally {
    Pop-Location
}
if ($code -ne 0) {
    Write-Host 'CHECK FAILED' -ForegroundColor Red
    exit $code
}
Write-Host 'CHECK OK (platform tests and race detector: run scripts\mac-test.ps1)' -ForegroundColor Green

# TidySafe: the complete measurement of docs/SPEC-quality.md, on the PC and on the Mac.
# Builds the tests of all packages (coverage) and of the critical ones with their mutants for
# darwin/arm64, copies them to ~/tidysafe-quality on the Mac and runs scripts/mac/quality.sh there,
# the mutants in a sandbox that cannot write anywhere else. Then it runs the checks and tests on the
# PC and writes docs/quality/results.json and REPORT.md. Nothing is installed on the Mac.
#
#   powershell -ExecutionPolicy Bypass -File scripts\quality.ps1 [-MacHost tidysafe-admin] [-NoMutants] [-Only internal/x]
#   -Only   tries only the mutants of one critical package and writes them into the last results
#
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param(
    [string]$MacHost = 'tidysafe-admin',
    [switch]$NoMutants,
    [string]$Only
)
$ErrorActionPreference = 'Stop'
if ($Only -and $NoMutants) { throw '-Only and -NoMutants exclude each other' }
if ($MacHost -notmatch '^[A-Za-z0-9._@-]+$') { throw "invalid -MacHost value: $MacHost" }

$root = Split-Path -Parent $PSScriptRoot
$name = 'tidysafe-quality'
$stage = Join-Path $root "bin\$name"
$back = Join-Path $root 'bin\quality-results'
# The Windows built-in OpenSSH, which uses the Windows ssh-agent (SPEC 20.3); other builds do not.
$ssh = Join-Path $env:WINDIR 'System32\OpenSSH\ssh.exe'
$scp = Join-Path $env:WINDIR 'System32\OpenSSH\scp.exe'

function Invoke-Native {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe $($Arguments -join ' ') failed (exit $LASTEXITCODE)" }
}

Push-Location $root
$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    foreach ($d in $stage, $back) {
        if (Test-Path $d) { Remove-Item -Recurse -Force $d }
        New-Item -ItemType Directory -Force $d | Out-Null
    }
    Write-Host '== Build for darwin/arm64'
    if (-not $NoMutants) {
        $prepare = @('tool', 'quality', 'prepare', '-target', 'darwin/arm64', '-out', (Join-Path $stage 'mutants'))
        if ($Only) { $prepare += @('-only', $Only) }
        Invoke-Native go $prepare
    }
    # Packages that need the source tree run on the PC only; pcapp\win and the windows have no code for the Mac.
    $sourceOnly = 'github.com/phsc84/tidysafe/(internal/archtest|tools/.*)$'
    $env:GOOS = 'darwin'; $env:GOARCH = 'arm64'; $env:CGO_ENABLED = '0'
    if (-not $Only) {
        $pkgs = @(& go list ./... | Where-Object { $_ -notmatch $sourceOnly })
        if ($LASTEXITCODE -ne 0) { throw 'go list failed' }
        New-Item -ItemType Directory -Force (Join-Path $stage 'tests') | Out-Null
        Invoke-Native go (@('test', '-c', '-cover', '-o', ((Join-Path $stage 'tests') + '\')) + $pkgs)
    }
    Invoke-Native go @('build', '-o', (Join-Path $stage 'quality'), 'github.com/phsc84/safekit/cmd/quality')
    foreach ($k in @($saved.Keys)) {
        if ($saved[$k]) { Set-Item "env:$k" $saved[$k] } else { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    # LF line endings for bash on the Mac.
    $text = [IO.File]::ReadAllText((Join-Path $root 'scripts\mac\quality.sh')) -replace "`r`n", "`n"
    [IO.File]::WriteAllText((Join-Path $stage 'quality.sh'), $text, (New-Object Text.UTF8Encoding($false)))

    Write-Host "== Copy to ${MacHost}:~/$name"
    Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, "rm -rf ~/$name")
    Invoke-Native $scp @('-q', '-r', '-o', 'BatchMode=yes', $stage, "${MacHost}:")
    Write-Host '== Run on the Mac'
    Invoke-Native $ssh @('-o', 'BatchMode=yes', '-o', 'ServerAliveInterval=30', $MacHost, "bash ~/$name/quality.sh")
    if (-not $Only) { Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', "${MacHost}:$name/mac.cover", $back) }
    if (-not $NoMutants) {
        # Only the results come back, not the programs.
        Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, "cd ~/$name && tar -cf results.tar mutants/*/result.json")
        Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', "${MacHost}:$name/results.tar", $back)
        Invoke-Native (Join-Path $env:WINDIR 'System32\tar.exe') @('-xf', (Join-Path $back 'results.tar'), '-C', $back)
    }
    Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, "rm -rf ~/$name")

    if (-not $NoMutants) { Invoke-Native go @('tool', 'quality', 'merge', $back) }
    if ($Only) { return }
    Write-Host '== Checks and tests on the PC'
    Invoke-Native go @('tool', 'quality', 'check', '-profile', "darwin/arm64=$back\mac.cover")
} finally {
    foreach ($k in @($saved.Keys)) {
        if ($saved[$k]) { Set-Item "env:$k" $saved[$k] } else { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    Pop-Location
}

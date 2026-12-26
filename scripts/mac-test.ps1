# TidySafe: test on the Mac from the PC, without a source checkout on the Mac (SPEC 23.6, D28).
# Cross-compiles bin/tidysafe and the test binaries for darwin/arm64, copies them with scp to
# ~/tidysafe-test on the Mac and runs scripts/mac/run-tests.sh there over ssh.
# Nothing is installed on the Mac; each run replaces ~/tidysafe-test. A git worktree has a folder of
# its own there (~/tidysafe-test-NAME), so that two runs do not disturb each other.
#
#   powershell -ExecutionPolicy Bypass -File scripts\mac-test.ps1 [-MacHost tidysafe-admin] [-Model gemma4:12b]
#   -Tags integration,faultinject   build the test binaries with these build tags
#   -Race                           build them with the race detector (slower) instead of coverage
#   -BuildOnly                      build and stage into bin\tidysafe-test, do not connect
#
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
# Requires Windows PowerShell 5.1 (powershell.exe), Go, git and the Windows OpenSSH client.
param(
    [string]$MacHost = 'tidysafe-admin',
    [string]$Model = '',
    [string]$Tags = '',
    [switch]$Race,
    [switch]$BuildOnly
)
$ErrorActionPreference = 'Stop'

# Values reach a remote shell: allow only plain names.
if ($Model -notmatch '^[A-Za-z0-9._:/-]*$') { throw "invalid -Model value: $Model" }
if ($Tags -notmatch '^[A-Za-z0-9_,]*$') { throw "invalid -Tags value: $Tags" }
if ($MacHost -notmatch '^[A-Za-z0-9._@-]+$') { throw "invalid -MacHost value: $MacHost" }

$root = Split-Path -Parent $PSScriptRoot
$stageName = 'tidysafe-test'
if (Test-Path (Join-Path $root '.git') -PathType Leaf) {
    $stageName += '-' + ((Split-Path -Leaf $root) -replace '[^A-Za-z0-9_-]', '')
}
# The Windows built-in OpenSSH, which uses the Windows ssh-agent (SPEC 20.3); other builds do not.
$ssh = Join-Path $env:WINDIR 'System32\OpenSSH\ssh.exe'
$scp = Join-Path $env:WINDIR 'System32\OpenSSH\scp.exe'
$stage = Join-Path $root "bin\$stageName"

function Invoke-Native {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe $($Arguments -join ' ') failed (exit $LASTEXITCODE)" }
}

Push-Location $root
$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    $version = go tool winres version
    if ($LASTEXITCODE -ne 0) { throw 'could not get the version' }
    Write-Host "== Build $version for darwin/arm64"

    if (Test-Path $stage) { Remove-Item -Recurse -Force $stage }
    New-Item -ItemType Directory -Force (Join-Path $stage 'bin'), (Join-Path $stage 'tests') | Out-Null

    # Release build of SPEC 4.4, cross-compiled (no cgo).
    $env:GOOS = 'darwin'; $env:GOARCH = 'arm64'; $env:CGO_ENABLED = '0'
    Invoke-Native go @('build', '-trimpath', '-ldflags', "-s -w -X main.version=$version",
        '-o', (Join-Path $stage 'bin\tidysafe'), './cmd/tidysafe')
    $testArgs = @('test', '-c', '-o', ((Join-Path $stage 'tests') + '\'))
    if ($Tags) { $testArgs += @('-tags', $Tags) }
    # For darwin the race detector needs no cgo. Without it the binaries measure coverage, which the
    # Mac compares with scripts/mac/coverage-floors.txt.
    if ($Race) { $testArgs += '-race' } else { $testArgs += '-cover' }
    # Source-only packages need the source tree and run on the PC (check.ps1), not on the Mac.
    $sourceOnly = 'github.com/phsc84/tidysafe/(internal/archtest|tools/.*)$'
    $pkgs = @(& go list ./... | Where-Object { $_ -notmatch $sourceOnly })
    if ($LASTEXITCODE -ne 0) { throw 'go list failed' }
    $testArgs += $pkgs
    Invoke-Native go $testArgs

    # LF line endings for bash on the Mac.
    foreach ($f in @('run-tests.sh', 'coverage-floors.txt')) {
        $text = [IO.File]::ReadAllText((Join-Path $root "scripts\mac\$f")) -replace "`r`n", "`n"
        [IO.File]::WriteAllText((Join-Path $stage $f), $text, (New-Object Text.UTF8Encoding($false)))
    }

    $tests = @(Get-ChildItem (Join-Path $stage 'tests') -Filter '*.test' | ForEach-Object { $_.Name })
    Write-Host "   staged: bin/tidysafe, $($tests.Count) test binaries ($($tests -join ', '))"
} finally {
    foreach ($k in @($saved.Keys)) {
        if ($saved[$k]) { Set-Item "env:$k" $saved[$k] } else { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    Pop-Location
}

if ($BuildOnly) { Write-Host "BuildOnly: staged in $stage"; exit 0 }

Write-Host "== Copy to ${MacHost}:~/$stageName"
Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, "rm -rf ~/$stageName")
Invoke-Native $scp @('-q', '-r', '-o', 'BatchMode=yes', $stage, "${MacHost}:")

Write-Host "== Run on the Mac"
& $ssh -o BatchMode=yes $MacHost "bash ~/$stageName/run-tests.sh '$Model'"
$rc = $LASTEXITCODE
if ($rc -ne 0) { Write-Host "Mac test FAILED (exit $rc). Logs: ${MacHost}:~/$stageName/logs" -ForegroundColor Red }
exit $rc

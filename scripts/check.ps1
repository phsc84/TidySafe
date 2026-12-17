# TidySafe: local quality gate on the PC (SPEC 23.6, D28), the PC counterpart of `make check`.
# Runs: privacy guard, gofmt, go vet + staticcheck and govulncheck (windows/amd64 and darwin/arm64),
# go test; go test -race when a C compiler is installed; optional fuzzing (-Fuzz).
# The platform tests (journal locking, fsync, ...) skip on Windows: run scripts\mac-test.ps1 for them.
#
#   powershell -ExecutionPolicy Bypass -File scripts\check.ps1 [-Fuzz] [-FuzzTime 60s]
#   -InstallHook   once after cloning: install the pre-commit privacy guard (like `make hooks`)
#
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param(
    [switch]$InstallHook,
    [switch]$Fuzz,
    [string]$FuzzTime = '60s'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$failed = New-Object System.Collections.Generic.List[string]

if ($InstallHook) {
    # Same hook as `make hooks` (SPEC 4.3); LF endings, no BOM, run by Git Bash.
    $hooks = Join-Path $root '.git\hooks'
    New-Item -ItemType Directory -Force $hooks | Out-Null
    [IO.File]::WriteAllText((Join-Path $hooks 'pre-commit'), "#!/bin/sh`nexec scripts/check-private.sh`n", (New-Object Text.UTF8Encoding($false)))
    Write-Host 'pre-commit hook installed'
    exit 0
}

function Invoke-Step {
    param([string]$Name, [scriptblock]$Body)
    Write-Host "== $Name"
    & $Body
    if ($LASTEXITCODE -ne 0) { $failed.Add($Name); Write-Host "   FAILED: $Name" -ForegroundColor Red }
}

function Find-Tool {
    param([string]$Name)
    $c = Get-Command $Name -ErrorAction SilentlyContinue
    if ($c) { return $c.Source }
    $gobin = Join-Path (& go env GOPATH) "bin\$Name.exe"
    if (Test-Path $gobin) { return $gobin }
    throw "$Name not found: go install $(@{staticcheck='honnef.co/go/tools/cmd/staticcheck@latest'; govulncheck='golang.org/x/vuln/cmd/govulncheck@latest'}[$Name])"
}

Push-Location $root
$savedGOOS = $env:GOOS; $savedGOARCH = $env:GOARCH
try {
    $bash = Join-Path $env:ProgramFiles 'Git\bin\bash.exe'
    if (-not (Test-Path $bash)) { $bash = (Get-Command bash -ErrorAction Stop).Source }
    $staticcheck = Find-Tool 'staticcheck'
    $govulncheck = Find-Tool 'govulncheck'

    Invoke-Step 'privacy guard' { & $bash scripts/check-private.sh }
    Invoke-Step 'gofmt' {
        $unformatted = & gofmt -l .
        if ($unformatted) { $unformatted | ForEach-Object { Write-Host "   not formatted: $_" }; $global:LASTEXITCODE = 1 }
    }
    foreach ($target in @('windows/amd64', 'darwin/arm64')) {
        $env:GOOS, $env:GOARCH = $target.Split('/')
        Invoke-Step "go vet ($target)" { & go vet ./... }
        Invoke-Step "staticcheck ($target)" { & $staticcheck ./... }
    }
    foreach ($target in @('darwin/arm64', 'windows/amd64')) {
        $env:GOOS, $env:GOARCH = $target.Split('/')
        Invoke-Step "govulncheck ($target)" { & $govulncheck ./... }
    }
    $env:GOOS = $savedGOOS; $env:GOARCH = $savedGOARCH

    if ((& go env CC) -and (Get-Command (& go env CC) -ErrorAction SilentlyContinue)) {
        Invoke-Step 'go test -race' { $env:CGO_ENABLED = '1'; & go test -race -count=1 ./...; $rc = $LASTEXITCODE; Remove-Item env:CGO_ENABLED; $global:LASTEXITCODE = $rc }
    } else {
        Invoke-Step 'go test' { & go test -count=1 ./... }
        Write-Host '   note: no C compiler found, so no race detector (install one to enable go test -race)' -ForegroundColor Yellow
    }

    if ($Fuzz) {
        # Fuzz targets of SPEC 23.3 (one -fuzz pattern per run, as go test requires).
        foreach ($pkg in (& go list ./...)) {
            foreach ($f in (& go test -list '^Fuzz' $pkg | Where-Object { $_ -match '^Fuzz' })) {
                Invoke-Step "fuzz $f ($FuzzTime)" { & go test -run '^$' -fuzz "^$f`$" -fuzztime $FuzzTime $pkg }
            }
        }
    }
} finally {
    if ($savedGOOS) { $env:GOOS = $savedGOOS } else { Remove-Item env:GOOS -ErrorAction SilentlyContinue }
    if ($savedGOARCH) { $env:GOARCH = $savedGOARCH } else { Remove-Item env:GOARCH -ErrorAction SilentlyContinue }
    Pop-Location
}

if ($failed.Count -gt 0) {
    Write-Host "CHECK FAILED: $($failed -join ', ')" -ForegroundColor Red
    exit 1
}
Write-Host 'CHECK OK (platform tests: run scripts\mac-test.ps1)' -ForegroundColor Green

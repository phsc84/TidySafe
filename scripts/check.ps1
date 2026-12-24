# TidySafe: local quality gate on the PC (SPEC 23.6, D28), the PC counterpart of `make check`.
# Runs, several at a time: privacy guard, gofmt, go vet + staticcheck, govulncheck and deadcode
# (windows/amd64 and darwin/arm64), go test (with -race when a C compiler is installed); optional
# fuzzing (-Fuzz). The tools have fixed versions and are installed on first use.
# The platform tests (journal locking, fsync, ...) skip on Windows: run scripts\mac-test.ps1 for them.
#
#   powershell -ExecutionPolicy Bypass -File scripts\check.ps1 [-Fuzz] [-FuzzTime 60s]
#   -InstallHook   once after cloning: install the pre-commit privacy guard (like `make hooks`)
#
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param(
    [switch]$InstallHook,
    [switch]$Fuzz,
    [ValidatePattern('^\d+(s|m|x)$')][string]$FuzzTime = '60s'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

# The versions every check runs with. Raise them here when new ones are out.
$tools = [ordered]@{
    staticcheck = @{ Path = 'honnef.co/go/tools/cmd/staticcheck'; Version = 'v0.8.2' }
    govulncheck = @{ Path = 'golang.org/x/vuln/cmd/govulncheck'; Version = 'v1.11.0' }
    deadcode    = @{ Path = 'golang.org/x/tools/cmd/deadcode'; Version = 'v0.54.0' }
}
# Functions that deadcode may report: the toolkit copied from RestoreSafe stays comparable
# (docs/SPEC-refactoring.md, section 6).
$deadAllowed = '^internal/pcgui/(win32|widget)/'
$slots = 4

if ($InstallHook) {
    # Same hook as `make hooks` (SPEC 4.3); LF endings, no BOM, run by Git Bash.
    $hooks = Join-Path $root '.git\hooks'
    New-Item -ItemType Directory -Force $hooks | Out-Null
    [IO.File]::WriteAllText((Join-Path $hooks 'pre-commit'), "#!/bin/sh`nexec scripts/check-private.sh`n", (New-Object Text.UTF8Encoding($false)))
    Write-Host 'pre-commit hook installed'
    exit 0
}

# Install-Tool returns the program in its fixed version, kept apart from the user's own tools.
function Install-Tool {
    param([string]$Name)
    $t = $tools[$Name]
    $dir = Join-Path $env:LOCALAPPDATA "tidysafe-dev\tools\$Name-$($t.Version)"
    $exe = Join-Path $dir "$Name.exe"
    if (-not (Test-Path $exe)) {
        Write-Host "== install $Name $($t.Version)"
        $saved = $env:GOBIN; $env:GOBIN = $dir
        try { & go install "$($t.Path)@$($t.Version)" } finally { $env:GOBIN = $saved }
        if (-not (Test-Path $exe)) { throw "$Name $($t.Version) could not be installed" }
    }
    return $exe
}

# A step is one command line with its own output. Silent: any output is a failure (gofmt -l).
function New-Step {
    param([string]$Name, [string]$Command, [string]$Target = '', [switch]$Silent, [hashtable]$Set = @{})
    $vars = $Set.Clone()
    if ($Target) { $vars.GOOS, $vars.GOARCH = $Target.Split('/'); $Name = "$Name ($Target)" }
    return [pscustomobject]@{ Name = $Name; Command = $Command; Vars = $vars; Silent = [bool]$Silent
        Log = [IO.Path]::GetTempFileName(); Process = $null; Clock = $null; Output = @() }
}

# Invoke-Steps runs the steps, at most $slots at a time, prints each when it ends and returns the
# names of those that failed.
function Invoke-Steps {
    param([object[]]$Steps)
    $failed = @(); $waiting = [System.Collections.Queue]::new($Steps); $running = @()
    try {
        while ($waiting.Count -or $running.Count) {
            while ($waiting.Count -and $running.Count -lt $slots) {
                $s = $waiting.Dequeue()
                $info = New-Object Diagnostics.ProcessStartInfo 'cmd.exe', "/d /s /c `"$($s.Command) > `"$($s.Log)`" 2>&1`""
                $info.UseShellExecute = $false; $info.CreateNoWindow = $true; $info.WorkingDirectory = $root
                foreach ($k in $s.Vars.Keys) { $info.EnvironmentVariables[$k] = $s.Vars[$k] }
                $s.Clock = [Diagnostics.Stopwatch]::StartNew()
                $s.Process = [Diagnostics.Process]::Start($info)
                $running += $s
            }
            Start-Sleep -Milliseconds 100
            foreach ($s in @($running | Where-Object { $_.Process.HasExited })) {
                $running = @($running | Where-Object { $_ -ne $s })
                $s.Output = @([IO.File]::ReadAllLines($s.Log))
                $ok = $s.Process.ExitCode -eq 0 -and -not ($s.Silent -and $s.Output.Count)
                Write-Host ("== {0}: {1:n0} s" -f $s.Name, $s.Clock.Elapsed.TotalSeconds)
                if (-not $ok) {
                    $failed += $s.Name
                    $s.Output | ForEach-Object { Write-Host "   $_" }
                    Write-Host "   FAILED: $($s.Name)" -ForegroundColor Red
                }
            }
        }
    } finally {
        # After Ctrl+C nothing goes on in the background.
        foreach ($s in $running) { if (-not $s.Process.HasExited) { & taskkill /t /f /pid $s.Process.Id | Out-Null } }
        foreach ($s in $Steps) { Remove-Item $s.Log -ErrorAction SilentlyContinue }
    }
    return $failed
}

Push-Location $root
try {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $bash = Join-Path $env:ProgramFiles 'Git\bin\bash.exe'
    if (-not (Test-Path $bash)) { $bash = (Get-Command bash -ErrorAction Stop).Source }
    $staticcheck = Install-Tool 'staticcheck'
    $govulncheck = Install-Tool 'govulncheck'
    $deadcode = Install-Tool 'deadcode'

    # The longest first.
    $steps = @()
    $cc = & go env CC
    if ($cc -and (Get-Command $cc -ErrorAction SilentlyContinue)) {
        $steps += New-Step 'go test -race' 'go test -race -count=1 ./...' -Set @{ CGO_ENABLED = '1' }
    } else {
        $steps += New-Step "go test" "go test -count=1 ./..."
    }
    $dead = @()
    foreach ($target in @('windows/amd64', 'darwin/arm64')) {
        $steps += New-Step 'staticcheck' "`"$staticcheck`" ./..." $target
        $steps += New-Step 'go vet' 'go vet ./...' $target
        $steps += New-Step 'govulncheck' "`"$govulncheck`" ./..." $target
        $dead += New-Step 'deadcode' "`"$deadcode`" -test ./..." $target
    }
    $steps += $dead
    $steps += New-Step 'privacy guard' "`"$bash`" scripts/check-private.sh"
    $steps += New-Step 'gofmt' 'gofmt -l .' -Silent
    $steps += New-Step 'size limits' 'go run ./tools/quality guard'
    $failed = @(Invoke-Steps $steps)

    # Dead is only what is unreachable on both systems, tests included.
    $names = @($dead | ForEach-Object {
        , @($_.Output | Where-Object { $_ -match '^(.+?):\d+:\d+: unreachable func: (.+)$' } |
            ForEach-Object { $null = $_ -match '^(.+?):\d+:\d+: unreachable func: (.+)$'; ($Matches[1] -replace '\\', '/') + ' ' + $Matches[2] })
    })
    $unused = @($names[0] | Where-Object { $names[1] -contains $_ -and $_ -notmatch $deadAllowed })
    if ($unused.Count) {
        $failed += 'unused functions'
        $unused | ForEach-Object { Write-Host "   unused: $_" }
    }

    if ($Fuzz) {
        # Fuzz targets of SPEC 23.3 (one -fuzz pattern per run, as go test requires).
        $steps = @()
        foreach ($line in (& git grep -n -E '^func Fuzz[A-Za-z0-9]+\(' -- '*_test.go')) {
            if ($line -match '^(.+)/[^/]+:\d+:func (Fuzz\w+)\(') {
                $steps += New-Step "fuzz $($Matches[2])" "go test -run ^^$ -fuzz ^^$($Matches[2])$ -fuzztime $FuzzTime -parallel 2 ./$($Matches[1])"
            }
        }
        $failed += @(Invoke-Steps $steps)
    }
} finally {
    Pop-Location
}

Write-Host ("== {0:n0} s in total" -f $clock.Elapsed.TotalSeconds)
if ($failed.Count -gt 0) {
    Write-Host "CHECK FAILED: $($failed -join ', ')" -ForegroundColor Red
    exit 1
}
Write-Host 'CHECK OK (platform tests and race detector: run scripts\mac-test.ps1)' -ForegroundColor Green

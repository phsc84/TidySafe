# TidySafe: build the release program on the PC and copy it with the installer to the Mac
# (docs/INSTALL-MAC.md, part B). Installs nothing: that is done by "sudo bash install.sh" there.
#
#   powershell -ExecutionPolicy Bypass -File scripts\mac-kit.ps1 [-MacHost tidysafe-admin]
#
# Never touches policy.yaml and rules.yaml on the Mac: your private settings live only there.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param([string]$MacHost = 'tidysafe-admin')
$ErrorActionPreference = 'Stop'
if ($MacHost -notmatch '^[A-Za-z0-9._@-]+$') { throw "invalid -MacHost value: $MacHost" }
$root = Split-Path -Parent $PSScriptRoot
$ssh = Join-Path $env:WINDIR 'System32\OpenSSH\ssh.exe'
$scp = Join-Path $env:WINDIR 'System32\OpenSSH\scp.exe'
$kit = Join-Path $root 'bin\tidysafe-install'

function Invoke-Native {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Exe failed (exit $LASTEXITCODE)" }
}

Push-Location $root
$saved = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    $version = (& git describe --tags --always --dirty)
    if ($LASTEXITCODE -ne 0 -or -not $version) { throw 'git describe failed' }
    if ($version -like '*-dirty') { Write-Host "note: there are uncommitted changes ($version)" -ForegroundColor Yellow }
    Write-Host "== Build $version"
    if (Test-Path $kit) { Remove-Item -Recurse -Force $kit }
    New-Item -ItemType Directory -Force (Join-Path $kit 'bin') | Out-Null
    $env:GOOS = 'darwin'; $env:GOARCH = 'arm64'; $env:CGO_ENABLED = '0'
    Invoke-Native go @('build', '-trimpath', '-ldflags', "-s -w -X main.version=$version", '-o', (Join-Path $kit 'bin\tidysafe'), './cmd/tidysafe')
    foreach ($f in 'deploy\mac\install.sh', 'deploy\mac\uninstall.sh', 'deploy\launchd\tidysafe.plist', 'deploy\launchd\tidysafe-ingest.plist', 'deploy\ssh\tidysafe-sshd.conf') {
        $text = [IO.File]::ReadAllText((Join-Path $root $f)) -replace "`r`n", "`n" # LF for the Mac
        [IO.File]::WriteAllText((Join-Path $kit (Split-Path -Leaf $f)), $text, (New-Object Text.UTF8Encoding($false)))
    }
} finally {
    foreach ($k in @($saved.Keys)) {
        if ($saved[$k]) { Set-Item "env:$k" $saved[$k] } else { Remove-Item "env:$k" -ErrorAction SilentlyContinue }
    }
    Pop-Location
}

Write-Host "== Copy to ${MacHost}:~/tidysafe-install"
Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, 'mkdir -p tidysafe-install/bin && chmod 700 tidysafe-install')
Push-Location $kit
try {
    Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', 'install.sh', 'uninstall.sh', 'tidysafe.plist', 'tidysafe-ingest.plist', 'tidysafe-sshd.conf', "${MacHost}:tidysafe-install/")
    Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', 'bin/tidysafe', "${MacHost}:tidysafe-install/bin/tidysafe")
} finally { Pop-Location }
Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, 'cd tidysafe-install && chmod 700 install.sh uninstall.sh bin/tidysafe && bin/tidysafe version && for f in policy.yaml rules.yaml; do [ -f $f ] || echo missing: $f, see docs/INSTALL-MAC.md step A8; done')
Write-Host ''
Write-Host 'Now install it (asks for your Mac password):'
Write-Host "  ssh -t $MacHost `"sudo bash ~/tidysafe-install/install.sh`""

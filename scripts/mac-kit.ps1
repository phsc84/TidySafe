# TidySafe: build the release programs on the PC (scripts\build-dev.ps1, into sandbox\) and copy the Mac one with the installer to the Mac
# (docs/GUIDE-install.md, part B). Installs nothing: that is done by "sudo bash install.sh" there.
#
#   powershell -ExecutionPolicy Bypass -File scripts\mac-kit.ps1 [-MacHost tidysafe-admin]
#
# Never overwrites policy.yaml and rules.yaml on the Mac (your private settings live only there);
# when one is missing, it copies the example as a start (C96).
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

& powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot 'build-dev.ps1')
if ($LASTEXITCODE -ne 0) { throw 'scripts\build-dev.ps1 failed' }
Push-Location $root
try {
    if (Test-Path $kit) { Remove-Item -Recurse -Force $kit }
    New-Item -ItemType Directory -Force (Join-Path $kit 'bin') | Out-Null
    Copy-Item (Join-Path $root 'sandbox\tidysafe') (Join-Path $kit 'bin\tidysafe')
    foreach ($f in 'deploy\mac\install.sh', 'deploy\mac\uninstall.sh', 'deploy\mac\golive-check.sh', 'deploy\launchd\tidysafe.plist', 'deploy\launchd\tidysafe-ingest.plist', 'deploy\launchd\tidysafe-pf.plist', 'deploy\launchd\tidysafe-llm.plist', 'deploy\pf\tidysafe.anchor', 'deploy\ssh\tidysafe-sshd.conf') {
        $text = [IO.File]::ReadAllText((Join-Path $root $f)) -replace "`r`n", "`n" # LF for the Mac
        [IO.File]::WriteAllText((Join-Path $kit (Split-Path -Leaf $f)), $text, (New-Object Text.UTF8Encoding($false)))
    }
} finally {
    Pop-Location
}

Write-Host "== Copy to ${MacHost}:~/tidysafe-install"
Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, 'mkdir -p tidysafe-install/bin && chmod 700 tidysafe-install')
Push-Location $kit
try {
    Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', 'install.sh', 'uninstall.sh', 'golive-check.sh', 'tidysafe.plist', 'tidysafe-ingest.plist', 'tidysafe-pf.plist', 'tidysafe-llm.plist', 'tidysafe.anchor', 'tidysafe-sshd.conf', "${MacHost}:tidysafe-install/")
    Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', 'bin/tidysafe', "${MacHost}:tidysafe-install/bin/tidysafe")
} finally { Pop-Location }
Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, 'cd tidysafe-install && chmod 700 install.sh uninstall.sh golive-check.sh bin/tidysafe && bin/tidysafe version')

# The first time: the two example files as a start for your settings (A8, C96). Existing ones are
# never overwritten; the installer fills in what the Mac knows (archive ID, your user number, ADMIN).
$missing = & $ssh -o BatchMode=yes $MacHost 'cd tidysafe-install && for f in policy.yaml rules.yaml; do [ -f $f ] || echo $f; done'
if ($LASTEXITCODE -ne 0) { throw 'ssh failed' }
$new = @()
foreach ($f in @($missing)) {
    if (-not $f) { continue }
    $example = Join-Path $root ('configs\' + ($f -replace '\.yaml$', '.example.yaml'))
    Invoke-Native $scp @('-q', '-o', 'BatchMode=yes', $example, "${MacHost}:tidysafe-install/$f")
    $new += $f
}
if ($new.Count -gt 0) {
    Invoke-Native $ssh @('-o', 'BatchMode=yes', $MacHost, ('cd tidysafe-install && chmod 600 ' + ($new -join ' ')))
    Write-Host ''
    Write-Host ('Copied the examples as ' + ($new -join ' and ') + '. Enter your settings first (GUIDE-install.md, A8):')
    Write-Host "  ssh -t $MacHost `"LANG=en_US.UTF-8 vim ~/tidysafe-install/policy.yaml`""
}
Write-Host ''
Write-Host 'Then install it (asks for your Mac password):'
Write-Host "  ssh -t $MacHost `"sudo bash ~/tidysafe-install/install.sh`""

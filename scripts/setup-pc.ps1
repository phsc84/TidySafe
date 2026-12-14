# TidySafe: sets up this PC: app window with its own tunnel, and notifications (SPEC 20.3).
# Idempotent: run it, then the installer on the Mac, then this script again.
#
#   powershell -ExecutionPolicy Bypass -File scripts\setup-pc.ps1
#
#   1. key ~/.ssh/tidysafe_tunnel (you choose a passphrase once) in the Windows ssh-agent
#   2. host "tidysafe" in ~/.ssh/config, same address and host key as the admin login
#   3. first run: hands the public key to the Mac installer and stops
#   4. second run: fetches the token for notifications, installs shortcuts and the notifier
#
# Needs the admin login of scripts\setup-ssh.ps1. Remove everything again:
#   powershell -ExecutionPolicy Bypass -File "$env:USERPROFILE\tidysafe\install-pc.ps1" -Uninstall
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param([string]$AdminHost = 'tidysafe-admin', [int]$Port = 8484)
$ErrorActionPreference = 'Continue' # native tools write to stderr; exit codes are checked
if ($AdminHost -notmatch '^[A-Za-z0-9._@-]+$') { throw "invalid -AdminHost: $AdminHost" }
$sshDir = Join-Path $env:WINDIR 'System32\OpenSSH' # the one that uses the Windows ssh-agent
$ssh = Join-Path $sshDir 'ssh.exe'; $scp = Join-Path $sshDir 'scp.exe'
$sshAdd = Join-Path $sshDir 'ssh-add.exe'; $sshKeygen = Join-Path $sshDir 'ssh-keygen.exe'
$home_ = Join-Path $env:USERPROFILE '.ssh'
$key = Join-Path $home_ 'tidysafe_tunnel'
$config = Join-Path $home_ 'config'
$dir = Join-Path $env:USERPROFILE 'tidysafe'
$token = Join-Path $dir 'token.xml'
$kit = 'tidysafe-install' # on the Mac, in the home folder
$root = Split-Path -Parent $PSScriptRoot
function Write-Step([string]$Text) { Write-Host "== $Text" }
function Write-Done([string]$Text) { Write-Host "   $Text" -ForegroundColor Green }

Write-Step 'admin login on the Mac'
& $ssh -o BatchMode=yes $AdminHost true 2>$null
if ($LASTEXITCODE -ne 0) { throw "no login as $AdminHost; run scripts\setup-ssh.ps1 first (docs/INSTALL-MAC.md, A2)" }
Write-Done 'works'

Write-Step "key $key"
if (-not (Test-Path $key)) {
    Write-Host '   choose a passphrase (you type it here and once more for ssh-add, then never again)'
    & $sshKeygen -q -t ed25519 -f $key -C 'tidysafe-tunnel@pc'
    if ($LASTEXITCODE -ne 0) { throw 'ssh-keygen failed' }
}
$pub = (Get-Content "$key.pub" -Raw -ErrorAction Stop).Trim()
if ($pub -notmatch '^ssh-ed25519 [A-Za-z0-9+/=]+( [A-Za-z0-9@._-]+)?$') { throw "unexpected public key format in $key.pub" }
$fp = ((& $sshKeygen -lf "$key.pub") -split ' ')[1]
if (-not ((& $sshAdd -l 2>$null) -match [regex]::Escape($fp))) {
    & $sshAdd $key
    if ($LASTEXITCODE -ne 0) { throw 'ssh-add failed; is the service "OpenSSH Authentication Agent" running? (scripts\setup-ssh.ps1 starts it)' }
}
Write-Done 'in the agent'

Write-Step "host tidysafe in $config"
$existing = if (Test-Path $config) { Get-Content $config -Raw } else { '' }
if ($existing -match '(?m)^\s*Host\s+tidysafe\s*$') {
    Write-Done 'already present'
} else {
    $address = (& $ssh -G $AdminHost | Where-Object { $_ -match '^hostname ' }) -replace '^hostname ', ''
    if ($address -notmatch '^[A-Za-z0-9.:-]+$') { throw "no address for $AdminHost" }
    $block = @"

# TidySafe: forward-only tunnel to its web page (SPEC 20).
Host tidysafe
    HostName $address
    User tidysafe-tunnel
    IdentityFile ~/.ssh/tidysafe_tunnel
    IdentitiesOnly yes
    LocalForward 127.0.0.1:$Port 127.0.0.1:$Port
    ExitOnForwardFailure yes
    ServerAliveInterval 30
    ServerAliveCountMax 3
    StrictHostKeyChecking yes
    RequestTTY no
"@
    [IO.File]::AppendAllText($config, ($block -replace "`r`n", "`n") + "`n", (New-Object Text.UTF8Encoding($false)))
    Write-Done "added ($address)"
}

Write-Step 'tunnel user on the Mac'
# The forced command ends with 1, so 1 means: the key is accepted. 255: it is not.
& $ssh -o BatchMode=yes -o ClearAllForwardings=yes -o ConnectTimeout=10 tidysafe true 2>$null
$accepted = $LASTEXITCODE -eq 1
if ($accepted) { Write-Done 'accepts the key' }

$needToken = -not (Test-Path $token)
if ($needToken -and $accepted) {
    Write-Step 'token for notifications'
    New-Item -ItemType Directory -Force $dir | Out-Null
    $line = & $ssh -o BatchMode=yes $AdminHost "cat $kit/api-token 2>/dev/null"
    if ($line -match '^ts_[A-Za-z0-9_-]{20,}$') {
        # DPAPI: only this Windows account can read it.
        ConvertTo-SecureString $line -AsPlainText -Force | Export-Clixml $token
        & $ssh -o BatchMode=yes $AdminHost "rm -f $kit/api-token"
        $needToken = $false
        Write-Done 'stored for this Windows account, deleted on the Mac'
    }
    $line = $null
}

if (-not $accepted -or $needToken) {
    $tmp = Join-Path $env:TEMP 'pc-tunnel.pub'
    [IO.File]::WriteAllText($tmp, "$pub`n", (New-Object Text.UTF8Encoding($false)))
    & $scp -q -o BatchMode=yes $tmp "${AdminHost}:$kit/pc-tunnel.pub"
    $copied = $LASTEXITCODE
    Remove-Item $tmp
    if ($copied -ne 0) { throw "could not copy the key to $kit on the Mac; run scripts\mac-kit.ps1 first" }
    if ($needToken) { & $ssh -o BatchMode=yes $AdminHost "touch $kit/pc-wants-token" }
    Write-Host ''
    Write-Host 'Now run the installer on the Mac, then this script again:' -ForegroundColor Yellow
    Write-Host "  ssh -t $AdminHost `"sudo bash ~/$kit/install.sh`""
    Write-Host '  powershell -ExecutionPolicy Bypass -File scripts\setup-pc.ps1'
    exit 0
}

Write-Step "scripts, shortcuts and notifier in $dir"
New-Item -ItemType Directory -Force $dir | Out-Null
foreach ($f in 'tidysafe-start.ps1', 'tidysafe-notify.ps1', 'install-pc.ps1') {
    Copy-Item (Join-Path $root "deploy\pc\$f") $dir -Force -ErrorAction Stop
}
& powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $dir 'install-pc.ps1') -Port $Port
if ($LASTEXITCODE -ne 0) { throw 'install-pc.ps1 failed' }
Write-Host ''
Write-Host 'Done. Double-click "TidySafe" on the desktop.' -ForegroundColor Green

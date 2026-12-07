# TidySafe: one-time SSH setup on the development PC for scripts\mac-test.ps1 (SPEC D28, 23.6).
# Idempotent: each step checks first and is skipped when already done, so it is safe to re-run.
#   1. ssh-agent service: automatic + running (one UAC prompt if it is not)
#   2. key ~/.ssh/tidysafe_admin (ed25519; you choose the passphrase) and ssh-add (passphrase once)
#   3. host block "tidysafe-admin" in ~/.ssh/config (App. I)
#   4. Mac host key: shows its fingerprint for you to compare, then pins it in known_hosts
#   5. installs the public key on the Mac (asks for the Mac admin password once)
#   6. test: logs in without any prompt
#
#   powershell -ExecutionPolicy Bypass -File scripts\setup-ssh.ps1 -AdminUser <mac admin short name>
#
# Prerequisite on the Mac: System Settings > General > Sharing > Remote Login on, for the admin user.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
param(
    [Parameter(Mandatory = $true)][string]$AdminUser,
    [string]$MacAddress = '10.10.10.10',
    [string]$Alias = 'tidysafe-admin'
)
# 'Continue', not 'Stop': in PowerShell 5.1 redirected stderr of ssh tools would otherwise abort
# the script. Native calls check $LASTEXITCODE; cmdlets use -ErrorAction Stop.
$ErrorActionPreference = 'Continue'
if ($AdminUser -notmatch '^[a-z_][a-z0-9_.-]*$') { throw "invalid -AdminUser (use the Mac short name): $AdminUser" }
if ($MacAddress -notmatch '^[0-9.]+$') { throw "invalid -MacAddress (IP literal, SPEC D16): $MacAddress" }
if ($Alias -notmatch '^[A-Za-z0-9._-]+$') { throw "invalid -Alias: $Alias" }

# The Windows built-in OpenSSH, which uses the Windows ssh-agent (SPEC 20.3).
$sshDir = Join-Path $env:WINDIR 'System32\OpenSSH'
$ssh = Join-Path $sshDir 'ssh.exe'
$sshAdd = Join-Path $sshDir 'ssh-add.exe'
$sshKeygen = Join-Path $sshDir 'ssh-keygen.exe'
$home_ = Join-Path $env:USERPROFILE '.ssh'
$key = Join-Path $home_ 'tidysafe_admin'
$config = Join-Path $home_ 'config'
$knownHosts = Join-Path $home_ 'known_hosts'
$ascii = New-Object Text.UTF8Encoding($false)

function Write-Step { param([string]$Text) Write-Host "== $Text" }
function Write-Done { param([string]$Text) Write-Host "   $Text" -ForegroundColor Green }

New-Item -ItemType Directory -Force $home_ | Out-Null

# 1. ssh-agent
Write-Step 'ssh-agent service'
$svc = Get-Service ssh-agent -ErrorAction Stop
if ($svc.StartType -ne 'Automatic' -or $svc.Status -ne 'Running') {
    Write-Host '   needs admin rights once: confirm the UAC prompt'
    $cmd = 'Set-Service ssh-agent -StartupType Automatic; Start-Service ssh-agent'
    Start-Process powershell.exe -Verb RunAs -Wait -ArgumentList @('-NoProfile', '-Command', $cmd)
    $svc = Get-Service ssh-agent -ErrorAction Stop
    if ($svc.Status -ne 'Running') { throw 'ssh-agent is not running' }
}
Write-Done 'automatic, running'

# 2. Key and agent
Write-Step "key $key"
if (-not (Test-Path $key)) {
    Write-Host '   choose a strong passphrase (you type it here and once more for ssh-add, then never again)'
    & $sshKeygen -q -t ed25519 -f $key -C "$Alias@pc"
    if ($LASTEXITCODE -ne 0) { throw 'ssh-keygen failed' }
}
$pub = (Get-Content "$key.pub" -Raw -ErrorAction Stop).Trim()
if ($pub -notmatch '^ssh-ed25519 [A-Za-z0-9+/=]+( [A-Za-z0-9@._-]+)?$') { throw "unexpected public key format in $key.pub" }
$fp = ((& $sshKeygen -lf "$key.pub") -split ' ')[1]
$loaded = & $sshAdd -l 2>$null
if (-not ($loaded -match [regex]::Escape($fp))) {
    & $sshAdd $key
    if ($LASTEXITCODE -ne 0) { throw 'ssh-add failed' }
}
Write-Done "in the agent ($fp)"

# 3. SSH config
Write-Step "host $Alias in $config"
$existing = if (Test-Path $config) { Get-Content $config -Raw } else { '' }
if ($existing -match "(?m)^\s*Host\s+$([regex]::Escape($Alias))\s*$") {
    Write-Done 'already present (not changed; check User and HostName if the login fails)'
} else {
    $block = @"

# Development only (SPEC D28): admin login used by scripts\mac-test.ps1.
Host $Alias
    HostName $MacAddress
    User $AdminUser
    IdentityFile ~/.ssh/tidysafe_admin
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    ServerAliveInterval 30
"@
    [IO.File]::AppendAllText($config, ($block -replace "`r`n", "`n") + "`n", $ascii)
    Write-Done 'added'
}

# 4. Host key (pinned: StrictHostKeyChecking yes refuses unknown hosts later)
Write-Step "host key of $MacAddress"
& $sshKeygen -F $MacAddress -f $knownHosts *> $null
if ($LASTEXITCODE -eq 0) {
    Write-Done 'already pinned in known_hosts'
} else {
    # Fetch the key with ssh itself into a scratch known_hosts (no login: auth method "none").
    # ssh-keyscan of Windows OpenSSH 10.0 fails the key exchange with newer macOS sshd.
    $tmp = Join-Path $env:TEMP "tidysafe-hostkey-$PID"
    Remove-Item $tmp -ErrorAction SilentlyContinue
    & $ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o "UserKnownHostsFile=$tmp" `
        -o HostKeyAlgorithms=ssh-ed25519 -o PreferredAuthentications=none -o ConnectTimeout=10 `
        "probe@$MacAddress" true 2>$null
    $line = if (Test-Path $tmp) { Get-Content $tmp | Where-Object { $_ -match '^\S+ ssh-ed25519 ' } | Select-Object -First 1 }
    if (-not $line) { Remove-Item $tmp -ErrorAction SilentlyContinue; throw "no ed25519 host key from ${MacAddress}:22 (Remote Login on?)" }
    $hostFp = ((& $sshKeygen -lf $tmp) -split ' ')[1]
    Remove-Item $tmp
    Write-Host "   fingerprint: $hostFp"
    Write-Host '   compare on the Mac:  ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub'
    $answer = Read-Host '   Does it match? (yes/no)'
    if ($answer -ne 'yes') { throw 'host key not confirmed; nothing pinned' }
    [IO.File]::AppendAllText($knownHosts, "$line`n", $ascii)
    Write-Done 'pinned'
}

# 5. Public key on the Mac
Write-Step "public key for $AdminUser on the Mac"
& $ssh -o BatchMode=yes $Alias true 2>$null
if ($LASTEXITCODE -eq 0) {
    Write-Done 'already accepted'
} else {
    Write-Host "   enter the Mac password of $AdminUser (once)"
    $remote = "umask 077; mkdir -p ~/.ssh; touch ~/.ssh/authorized_keys; grep -qxF '$pub' ~/.ssh/authorized_keys || echo '$pub' >> ~/.ssh/authorized_keys"
    & $ssh -o PubkeyAuthentication=no -o PreferredAuthentications=keyboard-interactive,password $Alias $remote
    if ($LASTEXITCODE -ne 0) { throw 'installing the public key failed' }
    Write-Done 'installed'
}

# 6. Test
Write-Step 'login test'
$out = (& $ssh -o BatchMode=yes $Alias 'sw_vers -productVersion; uname -m') -join ', '
if ($LASTEXITCODE -ne 0) { throw "login with the key failed: check Remote Login access for $AdminUser" }
Write-Done "macOS $out, no prompt"
Write-Host "SSH setup OK. Next: powershell -ExecutionPolicy Bypass -File scripts\mac-test.ps1 -Model gemma4:12b" -ForegroundColor Green

# TidySafe PC start script (SPEC 20.4). Started by the "TidySafe" shortcut, the Startup shortcut
# and the tidysafe: protocol (toast "Open"). Opens the SSH tunnel (key from the Windows ssh-agent),
# checks the journal anchor and opens "Since your last visit" in an app window.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
# Requires Windows PowerShell 5.1 (powershell.exe).
$ErrorActionPreference = 'Stop'
$Dir        = Join-Path $env:USERPROFILE 'tidysafe'
$ConfigFile = Join-Path $Dir 'config.json'
$AnchorLog  = Join-Path $Dir 'anchors.log'
$StateFile  = Join-Path $Dir 'notify-state.json'
$Ssh        = Join-Path $env:WINDIR 'System32\OpenSSH\ssh.exe'

$Config = @{ port = 8484; ssh_host = 'tidysafe' }
if (Test-Path $ConfigFile) {
    (Get-Content $ConfigFile -Raw | ConvertFrom-Json).PSObject.Properties | ForEach-Object { $Config[$_.Name] = $_.Value }
}
$Port = [int]$Config.port
$Base = "http://127.0.0.1:$Port"   # never localhost (SPEC 18.3)

Add-Type -AssemblyName PresentationFramework
function Show-Box([string]$Text, [string]$Icon = 'Warning') {
    [System.Windows.MessageBox]::Show($Text, 'TidySafe', 'OK', $Icon) | Out-Null
}
function Test-Port {
    $c = [System.Net.Sockets.TcpClient]::new()
    try { return $c.ConnectAsync('127.0.0.1', $Port).Wait(300) } catch { return $false } finally { $c.Dispose() }
}
# Browser rule shared with DeskSafe (SPEC D24): Chrome, else Edge, else the default browser.
function Get-AppPath([string]$Exe) {
    foreach ($root in 'HKLM:', 'HKCU:') {
        $key = "$root\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\$Exe"
        if (Test-Path $key) {
            $p = (Get-ItemProperty $key).'(default)'
            if ($p -and (Test-Path $p)) { return $p }
        }
    }
    return $null
}
# Own profile per browser (SPEC 20.4): a running browser would take the window over and ignore
# its size. The path is quoted because Start-Process in PowerShell 5.1 does not quote arguments.
function Open-App([string]$Url) {
    foreach ($b in @(@('chrome.exe', 'Chrome'), @('msedge.exe', 'Edge'))) {
        $browser = Get-AppPath $b[0]
        if ($browser) {
            $profileDir = Join-Path $Dir $b[1]
            Start-Process -FilePath $browser -ArgumentList "--app=$Url", '--window-size=1000,720', "--user-data-dir=`"$profileDir`"", '--no-first-run', '--no-default-browser-check'
            return
        }
    }
    Start-Process $Url
}

New-Item -ItemType Directory -Force -Path $Dir | Out-Null

# 1-2. Tunnel
if (-not (Test-Port)) {
    $agent = Get-Service ssh-agent -ErrorAction SilentlyContinue
    if (-not $agent -or $agent.Status -ne 'Running') {
        $mode = if ($agent) { $agent.StartType } else { 'missing' }
        Show-Box "TidySafe: the Windows 'OpenSSH Authentication Agent' service is not running (start type: $mode).`nSet it to Automatic and start it (admin PowerShell):`n`nSet-Service ssh-agent -StartupType Automatic; Start-Service ssh-agent" 'Error'
        exit 1
    }
    Start-Process -FilePath $Ssh -ArgumentList @('-N', $Config.ssh_host) -WindowStyle Hidden
    $ok = $false
    for ($i = 0; $i -lt 20; $i++) { Start-Sleep -Milliseconds 500; if (Test-Port) { $ok = $true; break } }
    if (-not $ok) { Show-Box 'TidySafe: Mac not reachable (tunnel could not be opened).' 'Error'; exit 1 }
}

# 3. Anchor check (SPEC 20.5)
$tail = $null
try {
    $tail = Invoke-RestMethod -Uri "$Base/anchor" -TimeoutSec 5
    if (Test-Path $AnchorLog) {
        $last = Get-Content $AnchorLog -Tail 1
        if ($last) {
            $parts = $last -split ' '
            $s = [int64]$parts[1]; $h = $parts[2]
            if ([int64]$tail.seq -lt $s) {
                Show-Box "TidySafe: journal anchor regression (tail $($tail.seq) < recorded $s). Run 'tidysafe verify-log' on the Mac."
            } else {
                $then = Invoke-RestMethod -Uri "$Base/anchor?seq=$s" -TimeoutSec 5
                if ($then.hash -ne $h) {
                    Show-Box "TidySafe: journal anchor mismatch at seq $s. Run 'tidysafe verify-log' on the Mac."
                }
            }
        }
    }
    Add-Content -Path $AnchorLog -Value ("{0} {1} {2}" -f (Get-Date -Format o), $tail.seq, $tail.hash)
} catch {
    Show-Box "TidySafe: could not read the journal anchor ($($_.Exception.Message))."
}

# 4. Open the app window
Open-App "$Base/since"

# 5. The user now sees everything up to the tail: the notifier starts after it (SPEC 20.7.4).
if ($tail) {
    $state = @{ last_seq = [int64]$tail.seq; attention = @() }
    if (Test-Path $StateFile) {
        try { $old = Get-Content $StateFile -Raw | ConvertFrom-Json; $state.attention = @($old.attention) } catch { }
    }
    $state | ConvertTo-Json | Set-Content -Path $StateFile -Encoding UTF8
}

# TidySafe — Specification: PC side: SSH tunnel, app window, notifier, installer

Part of the TidySafe specification v0.9 (2026-12-05). Overview, decisions, invariants and the document map: [SPEC.md](SPEC.md). Section and appendix numbers are global across all files.

---

## 20. Remote access from the PC (SSH tunnel)

### 20.1 Model

```
Windows ssh-agent (key with passphrase, added once) ─► ssh.exe -N tidysafe
   └─ LocalForward 127.0.0.1:8484 ─► 10.10.10.10:22 (user tidysafe-tunnel, forward-only) ─► 127.0.0.1:8484 (tidysafe UI)
App window (Chrome/Edge) ─► http://127.0.0.1:8484/since   (Basic auth; the browser may save the password)
Task "TidySafe notify" ─► http://127.0.0.1:8484/api/summary   (bearer token) ─► Windows toast
```

The SSH key authenticates the tunnel; the UI password authenticates the user in the UI, and the API token authenticates the notifier. The tunnel is required for both.

### 20.2 Mac side

1. Create `tidysafe-tunnel` (non-admin, shell `/usr/bin/false`, hidden; not in group `tidysafe`).
2. Enable *System Settings → General → Sharing → Remote Login*, restricted to `tidysafe-tunnel` and the admin user. The admin login is used during development to copy and run test binaries from the PC (D28, §23.6; host `tidysafe-admin` in App. I, key `tidysafe_admin` with a passphrase in the Windows agent; `scripts\setup-ssh.ps1` sets this up, §23.6).
3. Install `/etc/ssh/sshd_config.d/tidysafe.conf` (App. H) and run `sudo sshd -t` to validate it. macOS includes `sshd_config.d/*` by default; verify that `/etc/ssh/sshd_config` contains the `Include` line.
4. Install `/Users/tidysafe-tunnel/.ssh/authorized_keys` (root:wheel 0644) with exactly one line per PC key, each starting with the restriction prefix from App. H.
5. The Mac has the fixed IP `10.10.10.10` (D16). Record its host key fingerprint (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) for step 20.3(4). If the IP ever changes, update `HostName` in the PC's SSH config and re-pin the host key.

### 20.3 PC side (one-time)

1. **Key:** `ssh-keygen -t ed25519 -f $env:USERPROFILE\.ssh\tidysafe_tunnel -C "tidysafe-tunnel@pc"`, with a strong passphrase.
2. **Agent** (admin PowerShell, once):

   ```powershell
   Get-Service ssh-agent | Set-Service -StartupType Automatic
   Start-Service ssh-agent
   ```

   Then, as the normal user: `ssh-add $env:USERPROFILE\.ssh\tidysafe_tunnel` (enter the passphrase once). The Windows agent stores the key protected by the user's Windows account and keeps it across reboots. `ssh-add -l` lists it.
3. **SSH config:** copy `ssh_config.example` (App. I) to `$env:USERPROFILE\.ssh\config` (or merge it).
4. **First connection by hand:** `ssh -N tidysafe`. Compare the shown host key fingerprint with 20.2(5) and accept it. `StrictHostKeyChecking yes` protects later connections.
5. **Scripts:** copy `tidysafe-start.ps1`, `tidysafe-notify.ps1` and `install-pc.ps1` (App. I) to `%USERPROFILE%\tidysafe\`.
6. **API token:** on the Mac, run `sudo -u tidysafe tidysafe secrets set api-token` and keep the printed token at hand.
7. **Install** (normal PowerShell, no admin):

   ```powershell
   powershell -ExecutionPolicy Bypass -File "$env:USERPROFILE\tidysafe\install-pc.ps1"
   ```

   It asks for the token and creates everything in §20.7.2. A test toast confirms that notifications are allowed.
8. Double-click the **TidySafe** desktop shortcut, log in once and let the browser save the password. The window runs in its own browser profile (§20.4), so the password is saved there, not in the everyday profile. Optionally install the window as an app (Chrome: menu ⋮ → *Cast, save, and share* → *Install page as app*; Edge: … → *Apps* → *Install this site as an app*) and pin the **shortcut** (not Chrome's app icon) to the taskbar: only the shortcut restores the tunnel.

A `.ps1` file opened by double-click opens in Notepad (Windows default); always use the shortcut.

The Windows built-in OpenSSH (`C:\Windows\System32\OpenSSH\ssh.exe`) MUST be used. Other ssh builds (e.g. Git for Windows) do not use the Windows agent service.

### 20.4 Startup script behavior (App. I)

Run by the desktop shortcut, the Startup shortcut and the `tidysafe:` protocol.

1. If `127.0.0.1:<port>` already accepts connections (tunnel running), skip to step 3.
2. Check that the `ssh-agent` service is running; otherwise show a message box with the fix (`Set-Service ssh-agent -StartupType Automatic; Start-Service ssh-agent`, admin) and exit. Start `ssh.exe -N tidysafe` hidden and wait up to 10 s for the port. On failure, show "TidySafe: Mac not reachable (tunnel could not be opened)" and exit.
3. **Anchor check** (§20.5).
4. Open `http://127.0.0.1:<port>/since` in an app window per D24: `chrome.exe`, else `msedge.exe` (each found via its *App Paths* registry key), with `--app=<url> --window-size=1000,720 --user-data-dir=%USERPROFILE%\tidysafe\Chrome` (or `…\Edge`) `--no-first-run --no-default-browser-check`; else the default browser. The own profile is required: without it a running browser takes the window over and ignores the size. It also keeps the user's extensions away from the TidySafe pages. Same rule as DeskSafe (its AR-2).
5. Set the notifier's `last_seq` to the anchor tail: what the user is about to see is not announced again (§20.7.4).

The tunnel stays up while the PC runs. `ServerAliveInterval` ends a dead tunnel; the shortcut or the toast's *Open* restores it.

### 20.5 External anchor

- The script keeps `%USERPROFILE%\tidysafe\anchors.log` (lines `<ISO time> <seq> <hash>`), outside any git repo.
- At each start it reads the last stored anchor `(s, h)` and requests `GET /anchor?seq=s`.
  - **Warning box** ("journal anchor mismatch — run `tidysafe verify-log` on the Mac") if the returned hash ≠ `h` (record rewritten), or if the current tail `seq < s` (truncation).
  - Then it appends the current tail anchor.
- **Limitation:** a fully compromised daemon could answer consistently. For an independent check, copy `anchors.log` to the Mac and run `tidysafe verify-log --anchors-file anchors.log`, which reads the journal directly.

### 20.6 Security properties

- I15: the tunnel user can only reach `127.0.0.1:8484`. There is no shell, no TTY, no agent/X11 forwarding and no password login. `authorized_keys` and the sshd config are root-owned.
- The UI still requires its password. A stolen key file is useless without the passphrase. A logged-in, compromised PC session could use the agent, but it still faces the UI password and the restricted forward.
- The daemon itself makes no outbound connections (I11). sshd is a system service outside the daemon's egress rules.
- To revoke a PC, delete its line from `authorized_keys`.

### 20.7 Desktop app and notifications on the PC

#### 20.7.1 App window

- The UI serves `/manifest.webmanifest`: `name` "TidySafe", `short_name` "TidySafe", `start_url` "/since", `display` "standalone", `scope` "/", icon `/static/icon.svg` (`sizes: "any"`, `purpose: "any"`), theme colors from the UI palette. Every page links it.
- `http://127.0.0.1` is a secure context, so Chrome and Edge can install the page as an app without TLS. Installing is optional: `--app=` already gives a window without address bar or tabs.
- The app window is the place to check what happened: `/since` (default), Dashboard, History and the per-file timeline (§18.5).

#### 20.7.2 Installer (`install-pc.ps1`, App. I)

Runs once as the normal user (no admin). It creates:

| Item | Where | Purpose |
|---|---|---|
| `config.json` | `%USERPROFILE%\tidysafe\` | `port` (8484), `ssh_host` (`tidysafe`) |
| `token.xml` | same | API token as `SecureString` via `Export-Clixml` (DPAPI, current user only) |
| Desktop shortcut "TidySafe" | Desktop | runs `tidysafe-start.ps1` hidden (`conhost.exe --headless powershell.exe …`) |
| Startup shortcut "TidySafe" | `shell:startup` | same, at logon |
| Protocol `tidysafe:` | `HKCU\Software\Classes\tidysafe` | toast *Open* runs the start script (tunnel first, then the app window) |
| Task "TidySafe notify" | Task Scheduler (current user, interactive, limited) | runs `tidysafe-notify.ps1` every 15 min while logged on; `IgnoreNew`, 2-min time limit |

`-Uninstall` removes all of these and the app window's browser profiles `Chrome` and `Edge` in `%USERPROFILE%\tidysafe\` (they hold the saved UI password; close the TidySafe window first), and keeps `anchors.log`. All items survive reboots; a Windows password **reset** (not a normal change) makes the DPAPI data unreadable, then the installer and `ssh-add` are run again.

#### 20.7.3 `GET /api/summary`

Query `after` (optional, integer ≥ 0). Without `after`, the range is empty and only the tail and attention are returned (used to initialize the notifier). Response:

```json
{
  "v": 1,
  "tail_seq": 1046,
  "after": 1012,
  "mode": "live",
  "halted": false,
  "counts": { "filed_rule": 2, "filed_llm": 0, "filed_user": 1, "review": 1, "duplicate": 1,
              "ingested": 1, "rules_created": 0, "errors": 0 },
  "attention": [ { "kind": "review_open", "severity": "info", "count": 1, "since": "2026-12-04T13:31:08.000Z" } ]
}
```

- Counts cover notable events (§19.2) with `after < seq ≤ tail_seq`: `filed_*` = `action_result` ok with op `file`/`resolve` by method; `review` = `review_created` (not virtual); `duplicate` = `action_result` ok with op `to_duplicates`; `ingested` = `ingest_result` ok; `errors` = `error` events and failed results. In `dry_run`, `filed_*` count `decision` events with decision `file`.
- `attention` lists all active items (§19.3); `count` is always present (0 if not applicable).
- `after > tail_seq` → 400. Ranges longer than 100,000 events are capped (`"capped": true`).
- The response contains **no** file names, issuers, categories, paths, amounts or IBANs. It is safe to show on a lock-screen toast.

#### 20.7.4 Notifier (`tidysafe-notify.ps1`, App. I)

Each run:

1. If the tunnel port is closed, exit silently. The notifier never opens the tunnel.
2. Read `token.xml`. Without `notify-state.json`, call `/api/summary` without `after`, store `last_seq = tail_seq` and the active attention kinds, and show nothing else (first run).
3. Otherwise call `/api/summary?after=<last_seq>`:
   - non-zero counts → one summary toast ("TidySafe: 3 filed · 1 to review"; body with filed-by split, and "dry run: nothing was moved" in `dry_run`);
   - each **critical** attention item → a toast with scenario `reminder` (stays on screen) on **every** run while active;
   - each **warning** item that was not active in the previous run → one toast;
   - info items → no toast (visible in the app).
4. Store `last_seq = tail_seq` and the active kinds.
5. HTTP 401 → one toast "token rejected" (until a successful call); other errors are written to `notify.log` (≤ 1 MiB) only.

Toasts use Windows PowerShell 5.1's WinRT API with PowerShell's AppUserModelID (sender shown as "Windows PowerShell"); `launch="tidysafe:open"` with `activationType="protocol"`. The notifier does **not** move the seen cursor; `tidysafe-start.ps1` sets its `last_seq` to the tail when it opens the app window (§20.4 step 5).

#### 20.7.5 Security properties

- The daemon still makes no outbound connections (I11); the PC pulls through the existing tunnel.
- The token grants only `GET /api/summary`, which reveals counts and attention kinds. A stolen token plus the SSH key and passphrase would reveal that, nothing more.
- The token is stored DPAPI-protected for the user's Windows account; the UI password is never stored by the scripts (only by the browser's password manager if the user chooses, in the app window's own profile, §20.4).


---

# Appendices

## Appendix I — PC files

All files go to `%USERPROFILE%\tidysafe\` except the SSH config. The scripts are ASCII-only with CRLF line endings, because Windows PowerShell 5.1 reads files without a BOM as ANSI. Requires Windows 11 (or Windows 10 1809+) with the built-in OpenSSH client and Windows PowerShell 5.1.

### `%USERPROFILE%\.ssh\config` (repo: `deploy/pc/ssh_config.example`)

```sshconfig
Host tidysafe
    HostName 10.10.10.10
    User tidysafe-tunnel
    IdentityFile ~/.ssh/tidysafe_tunnel
    IdentitiesOnly yes
    LocalForward 127.0.0.1:8484 127.0.0.1:8484
    ExitOnForwardFailure yes
    ServerAliveInterval 30
    ServerAliveCountMax 3
    StrictHostKeyChecking yes
    RequestTTY no

# Development only (SPEC D28): admin login used by scripts\mac-test.ps1 to copy and run test
# binaries. Replace ADMIN with the Mac admin user's short name. Separate key, with a passphrase,
# held by the Windows ssh-agent like the tunnel key.
Host tidysafe-admin
    HostName 10.10.10.10
    User ADMIN
    IdentityFile ~/.ssh/tidysafe_admin
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    ServerAliveInterval 30
```

### `tidysafe-start.ps1` (repo: `deploy/pc/tidysafe-start.ps1`)

```powershell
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
```

### `tidysafe-notify.ps1` (repo: `deploy/pc/tidysafe-notify.ps1`)

```powershell
# TidySafe notifier (SPEC 20.7.4). Run by the scheduled task "TidySafe notify" every 15 minutes.
# Polls GET /api/summary through the tunnel and shows Windows toasts. It never opens the tunnel,
# never changes anything on the Mac and does not move the seen cursor.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
# Requires Windows PowerShell 5.1 (powershell.exe; the WinRT toast API is not available in pwsh 7).
param([switch]$Test)
$ErrorActionPreference = 'Stop'
$Dir        = Join-Path $env:USERPROFILE 'tidysafe'
$ConfigFile = Join-Path $Dir 'config.json'
$TokenFile  = Join-Path $Dir 'token.xml'
$StateFile  = Join-Path $Dir 'notify-state.json'
$LogFile    = Join-Path $Dir 'notify.log'
# Sender shown on the toast: PowerShell's registered AppUserModelID (no registration needed).
$AppId = '{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe'

$Config = @{ port = 8484 }
if (Test-Path $ConfigFile) {
    (Get-Content $ConfigFile -Raw | ConvertFrom-Json).PSObject.Properties | ForEach-Object { $Config[$_.Name] = $_.Value }
}
$Port = [int]$Config.port

function Write-Log([string]$Msg) {
    if ((Test-Path $LogFile) -and (Get-Item $LogFile).Length -gt 1MB) { Remove-Item $LogFile }
    Add-Content -Path $LogFile -Value ("{0} {1}" -f (Get-Date -Format o), $Msg)
}
function Esc([string]$s) { [System.Security.SecurityElement]::Escape($s) }
function Show-Toast([string]$Title, [string]$Body, [switch]$Critical) {
    [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
    [Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
    $scenario = if ($Critical) { ' scenario="reminder"' } else { '' }
    $xml = @"
<toast launch="tidysafe:open" activationType="protocol"$scenario>
  <visual><binding template="ToastGeneric"><text>$(Esc $Title)</text><text>$(Esc $Body)</text></binding></visual>
  <actions><action content="Open" arguments="tidysafe:open" activationType="protocol"/></actions>
</toast>
"@
    $doc = New-Object Windows.Data.Xml.Dom.XmlDocument
    $doc.LoadXml($xml)
    $toast = [Windows.UI.Notifications.ToastNotification]::new($doc)
    $toast.Tag = if ($Critical) { 'critical' } else { 'summary' }
    $toast.Group = 'tidysafe'
    [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($AppId).Show($toast)
}
function Test-Port {
    $c = [System.Net.Sockets.TcpClient]::new()
    try { return $c.ConnectAsync('127.0.0.1', $Port).Wait(300) } catch { return $false } finally { $c.Dispose() }
}

if ($Test) { Show-Toast 'TidySafe' 'Notifications work. Click Open to show the app.'; exit 0 }

# The tunnel belongs to tidysafe-start.ps1; without it, stay silent.
if (-not (Test-Port)) { exit 0 }

if (-not (Test-Path $TokenFile)) { Write-Log 'no token.xml; run install-pc.ps1'; exit 1 }
$token = [System.Net.NetworkCredential]::new('', (Import-Clixml $TokenFile)).Password
$headers = @{ Authorization = "Bearer $token" }

$state = $null
if (Test-Path $StateFile) { try { $state = Get-Content $StateFile -Raw | ConvertFrom-Json } catch { $state = $null } }

try {
    $uri = "http://127.0.0.1:$Port/api/summary"
    if ($state) { $uri += "?after=$([int64]$state.last_seq)" }
    $s = Invoke-RestMethod -Uri $uri -Headers $headers -TimeoutSec 10
} catch {
    $code = $null
    if ($_.Exception.Response) { $code = [int]$_.Exception.Response.StatusCode }
    Write-Log "summary failed (HTTP $code): $($_.Exception.Message)"
    if ($code -eq 401 -and -not (Test-Path "$StateFile.auth-warned")) {
        Show-Toast 'TidySafe: token rejected' 'Run install-pc.ps1 again with a new API token.'
        New-Item -ItemType File -Path "$StateFile.auth-warned" | Out-Null
    }
    exit 1
}
Remove-Item "$StateFile.auth-warned" -ErrorAction SilentlyContinue

$prevKinds = @()
if ($state -and $state.attention) { $prevKinds = @($state.attention) }

if ($state) {
    # 1. Summary toast for new notable events
    $c = $s.counts
    $filed = [int]$c.filed_rule + [int]$c.filed_llm + [int]$c.filed_user
    $parts = @()
    if ($filed)               { $parts += "$filed filed" }
    if ([int]$c.review)       { $parts += "$([int]$c.review) to review" }
    if ([int]$c.duplicate)    { $parts += "$([int]$c.duplicate) duplicate" }
    if ([int]$c.ingested)     { $parts += "$([int]$c.ingested) ingested" }
    if ([int]$c.errors)       { $parts += "$([int]$c.errors) errors" }
    if ($parts.Count -gt 0) {
        $detail = @()
        if ($filed) { $detail += "filed: $([int]$c.filed_rule) by rule, $([int]$c.filed_llm) by LLM, $([int]$c.filed_user) by you" }
        if ($s.mode -eq 'dry_run') { $detail += 'dry run: nothing was moved' }
        Show-Toast ("TidySafe: " + ($parts -join " $([char]0x00B7) ")) (($detail -join '. ') + '.')
    }
}

# 2. Attention items: critical ones on every run, warnings once when they appear
$kinds = @()
foreach ($a in @($s.attention)) {
    $kinds += $a.kind
    $label = $a.kind -replace '_', ' '
    if ($a.count) { $label = "$label ($($a.count))" }
    if ($a.severity -eq 'critical') {
        Show-Toast "TidySafe: $label" 'Open TidySafe for details. No files are moved while this lasts.' -Critical
    } elseif ($a.severity -eq 'warning' -and $prevKinds -notcontains $a.kind) {
        Show-Toast "TidySafe: $label" 'Open TidySafe for details.'
    }
}

@{ last_seq = [int64]$s.tail_seq; attention = $kinds } | ConvertTo-Json | Set-Content -Path $StateFile -Encoding UTF8
```

### `install-pc.ps1` (repo: `deploy/pc/install-pc.ps1`)

```powershell
# TidySafe PC installer (SPEC 20.7.2). Run once from a normal (non-admin) PowerShell window:
#   powershell -ExecutionPolicy Bypass -File "$env:USERPROFILE\tidysafe\install-pc.ps1"
# Creates: desktop + Startup shortcuts, the tidysafe: protocol (toast "Open"), the notifier task,
# config.json and the DPAPI-protected API token. -Uninstall removes all of it and the app window's
# browser profiles (keeps anchors.log).
param(
    [switch]$Uninstall,
    [int]$Port = 8484,
    [string]$SshHost = 'tidysafe',
    [int]$IntervalMinutes = 15
)
$ErrorActionPreference = 'Stop'
$Dir      = Join-Path $env:USERPROFILE 'tidysafe'
$Start    = Join-Path $Dir 'tidysafe-start.ps1'
$Notify   = Join-Path $Dir 'tidysafe-notify.ps1'
$TaskName = 'TidySafe notify'
$Desktop  = Join-Path ([Environment]::GetFolderPath('Desktop')) 'TidySafe.lnk'
$Startup  = Join-Path ([Environment]::GetFolderPath('Startup')) 'TidySafe.lnk'
$Proto    = 'HKCU:\Software\Classes\tidysafe'
# Hidden launch without a flashing console window (Windows 10 1809+ / 11).
$Conhost  = Join-Path $env:WINDIR 'System32\conhost.exe'
$PS       = Join-Path $env:WINDIR 'System32\WindowsPowerShell\v1.0\powershell.exe'
function Hidden-Args([string]$Script) { "--headless `"$PS`" -NoProfile -ExecutionPolicy Bypass -File `"$Script`"" }

if ($Uninstall) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Remove-Item $Desktop, $Startup -ErrorAction SilentlyContinue
    Remove-Item $Proto -Recurse -ErrorAction SilentlyContinue
    Remove-Item (Join-Path $Dir 'token.xml'), (Join-Path $Dir 'notify-state.json'), (Join-Path $Dir 'config.json') -ErrorAction SilentlyContinue
    # App window profiles (SPEC 20.4): they hold the saved UI password.
    Remove-Item (Join-Path $Dir 'Chrome'), (Join-Path $Dir 'Edge') -Recurse -Force -ErrorAction SilentlyContinue
    foreach ($p in 'Chrome', 'Edge') {
        if (Test-Path (Join-Path $Dir $p)) { Write-Warning "Could not delete $Dir\$p completely. Close the TidySafe window and run -Uninstall again." }
    }
    Write-Host 'TidySafe removed from this PC (anchors.log kept).'
    exit 0
}

foreach ($f in $Start, $Notify) {
    if (-not (Test-Path $f)) { throw "Missing $f. Copy deploy/pc/*.ps1 to $Dir first." }
}
if (-not (Test-Path (Join-Path $env:WINDIR 'System32\OpenSSH\ssh.exe'))) {
    throw 'Windows OpenSSH client not found. Install it under Settings > System > Optional features.'
}

# 1. Config shared by the scripts
@{ port = $Port; ssh_host = $SshHost } | ConvertTo-Json | Set-Content (Join-Path $Dir 'config.json') -Encoding UTF8

# 2. API token (created on the Mac with: tidysafe secrets set api-token). DPAPI: only this Windows account can decrypt it.
$tok = Read-Host -AsSecureString 'Paste the TidySafe API token'
if ($tok.Length -lt 20) { throw 'Token too short.' }
$tok | Export-Clixml (Join-Path $Dir 'token.xml')

# 3. Shortcuts (desktop and Startup) running the start script hidden
$shell = New-Object -ComObject WScript.Shell
foreach ($path in $Desktop, $Startup) {
    $lnk = $shell.CreateShortcut($path)
    $lnk.TargetPath = $Conhost
    $lnk.Arguments = Hidden-Args $Start
    $lnk.WorkingDirectory = $Dir
    $lnk.Description = 'TidySafe: open tunnel and activity'
    $lnk.IconLocation = "$env:WINDIR\System32\shell32.dll,4"   # folder icon; replace with a .ico if you like
    $lnk.Save()
}

# 4. tidysafe: protocol, so the toast's "Open" runs the start script (tunnel first, then the app window)
New-Item -Path "$Proto\shell\open\command" -Force | Out-Null
Set-ItemProperty -Path $Proto -Name '(default)' -Value 'URL:TidySafe'
Set-ItemProperty -Path $Proto -Name 'URL Protocol' -Value ''
Set-ItemProperty -Path "$Proto\shell\open\command" -Name '(default)' -Value "`"$Conhost`" $(Hidden-Args $Start)"

# 5. Notifier task: every N minutes while the user is logged on (no admin rights needed)
$action    = New-ScheduledTaskAction -Execute $Conhost -Argument (Hidden-Args $Notify) -WorkingDirectory $Dir
$trigger   = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) -RepetitionInterval (New-TimeSpan -Minutes $IntervalMinutes)
$principal = New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType Interactive -RunLevel Limited
$settings  = New-ScheduledTaskSettingsSet -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 2) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null

# 6. Test toast (shows at once whether Windows allows notifications)
& $PS -NoProfile -ExecutionPolicy Bypass -File $Notify -Test

Write-Host "TidySafe installed: desktop shortcut, Startup shortcut, protocol tidysafe:, task '$TaskName' every $IntervalMinutes min."
Write-Host 'A test notification should have appeared. If not, check Settings > System > Notifications.'
```

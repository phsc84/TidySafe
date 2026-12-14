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
    $dry = $s.mode -eq 'dry_run'
    $filed = [int]$c.filed_rule + [int]$c.filed_archive + [int]$c.filed_llm + [int]$c.filed_user
    $parts = @()
    if ($filed)               { $parts += $(if ($dry) { "$filed would be filed" } else { "$filed filed" }) }
    if ([int]$c.review)       { $parts += $(if ($dry) { "$([int]$c.review) would need you" } else { "$([int]$c.review) to review" }) }
    if ([int]$c.duplicate)    { $parts += "$([int]$c.duplicate) duplicate" }
    if ([int]$c.ingested)     { $parts += "$([int]$c.ingested) uploaded" }
    if ([int]$c.errors)       { $parts += "$([int]$c.errors) errors" }
    if ($parts.Count -gt 0) {
        $detail = @()
        $by = @()
        if ([int]$c.filed_archive) { $by += "$([int]$c.filed_archive) like the last one" }
        if ([int]$c.filed_rule)    { $by += "$([int]$c.filed_rule) by rule" }
        if ([int]$c.filed_llm)     { $by += "$([int]$c.filed_llm) by the language model" }
        if ([int]$c.filed_user)    { $by += "$([int]$c.filed_user) by you" }
        if ($by.Count) { $detail += 'Filed: ' + ($by -join ', ') }
        if ($dry) { $detail += 'Dry run: nothing was moved' }
        $body = if ($detail.Count) { ($detail -join '. ') + '.' } else { 'Click to see the details.' }
        Show-Toast ("TidySafe: " + ($parts -join " $([char]0x00B7) ")) $body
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

# TidySafe PC installer (SPEC 20.7.2). scripts\setup-pc.ps1 runs it; by hand, from a normal
# (non-admin) PowerShell window:
#   powershell -ExecutionPolicy Bypass -File "$env:USERPROFILE\tidysafe\install-pc.ps1"
# Creates: desktop + Startup shortcuts, the tidysafe: protocol (toast "Open"), the notifier task,
# config.json and the DPAPI-protected API token. -Uninstall removes all of it and the app window's
# browser profiles (keeps anchors.log).
param(
    [switch]$Uninstall,
    [switch]$NewToken,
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
$TokenFile = Join-Path $Dir 'token.xml'
if ($NewToken -or -not (Test-Path $TokenFile)) {
    $tok = Read-Host -AsSecureString 'Paste the TidySafe API token'
    if ($tok.Length -lt 20) { throw 'Token too short.' }
    $tok | Export-Clixml $TokenFile
}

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

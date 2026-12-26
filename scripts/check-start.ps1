# Checks a built tidysafe-pc.exe (SPEC-test 23.6): it opens its window without settings and without a Mac,
# answers, stays in the tray when the window is closed, and ends with "quit". It uses a data folder of its
# own and installs nothing. Only one TidySafe can run in a session, and "quit" goes to the one that runs:
# so the check refuses to start while another one is open.
param([string]$Exe = "sandbox\tidysafe-pc.exe")

$ErrorActionPreference = "Stop"
Add-Type @"
using System; using System.Runtime.InteropServices; using System.Text;
public class Win {
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr SendMessageTimeoutW(IntPtr h, uint m, IntPtr w, IntPtr l, uint f, uint t, out IntPtr r);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetClassNameW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr h);
  [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindowW(string c, IntPtr t);
  public static string Class(IntPtr h) { var s = new StringBuilder(256); GetClassNameW(h, s, 256); return s.ToString(); }
}
"@
if ((Get-Process tidysafe-pc -ErrorAction SilentlyContinue) -or [Win]::FindWindowW("TidySafePC", [IntPtr]::Zero) -ne [IntPtr]::Zero) {
    throw "TidySafe is running. Quit it from the tray icon, then run the check again."
}
$path = (Resolve-Path $Exe).Path
$own = Join-Path ([IO.Path]::GetTempPath()) "tidysafe-check-$PID"
New-Item -ItemType Directory -Force $own | Out-Null
$before = $env:TIDYSAFE_PC_DATA
$p = $null
try {
    $env:TIDYSAFE_PC_DATA = $own
    $watch = [Diagnostics.Stopwatch]::StartNew()
    # "open" and not without a command, which would start the setup.
    $p = Start-Process $path -ArgumentList "open" -PassThru
    $null = $p.Handle # else ExitCode stays empty
    while ($p.MainWindowHandle -eq 0) {
        if ($p.HasExited) { throw "TidySafe ended by itself with exit code $($p.ExitCode)" }
        if ($watch.Elapsed.TotalSeconds -gt 30) { throw "no window after 30 s" }
        Start-Sleep -Milliseconds 10
        $p.Refresh()
    }
    $window = $p.MainWindowHandle
    # An error message has the title TidySafe too, but another class.
    if ([Win]::Class($window) -ne "TidySafeWindow") { throw "not the window of TidySafe, but '$($p.MainWindowTitle)' of the class $([Win]::Class($window))" }
    $r = [IntPtr]::Zero
    if ([Win]::SendMessageTimeoutW($window, 0, [IntPtr]::Zero, [IntPtr]::Zero, 2, 10000, [ref]$r) -eq [IntPtr]::Zero) { throw "the window doesn't answer" }
    "window after $($watch.ElapsedMilliseconds) ms"

    if (-not $p.CloseMainWindow()) { throw "the window can't be closed" }
    $watch.Restart()
    while ([Win]::IsWindow($window)) {
        if ($watch.Elapsed.TotalSeconds -gt 10) { throw "the window is still open after 10 s" }
        Start-Sleep -Milliseconds 10
    }
    Start-Sleep -Seconds 1
    if ($p.HasExited) { throw "TidySafe ended with its window (exit code $($p.ExitCode)); it should stay in the tray" }
    "closed, still in the tray"

    Start-Process $path -ArgumentList "quit"
    if (-not $p.WaitForExit(10000)) { throw "still running 10 s after quit" }
    if ($p.ExitCode -ne 0) { throw "exit code $($p.ExitCode)" }
    $log = Get-Content (Join-Path $own "app.log")
    if ($log -match 'level=ERROR msg="?window') { throw "the log has an error of the window" }
    if (-not ($log -match 'msg=quit')) { throw "the log doesn't say that TidySafe was asked to quit" }
    "ended cleanly"
}
catch {
    if (Test-Path "$own\app.log") { Write-Host "app.log:"; Get-Content "$own\app.log" | Write-Host }
    throw
}
finally {
    $env:TIDYSAFE_PC_DATA = $before
    if ($p -and -not $p.HasExited) { $p.Kill(); $p.WaitForExit() }
    Remove-Item -Recurse -Force $own -ErrorAction SilentlyContinue
}

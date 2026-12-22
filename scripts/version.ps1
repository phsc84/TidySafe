# TidySafe: the version of a build (SPEC 4.4, C134), used by build.ps1 and mac-test.ps1:
#   [<release tag>+]<time of the commit, UTC>.<commit>[-dirty], e.g. 20261222T2101Z.fe5b3a4
# With uncommitted changes the time is now. The programs show it as a date and compare it.
# Keep this file ASCII-only: Windows PowerShell 5.1 reads BOM-less files as ANSI.
function Get-BuildVersion {
    $line = (& git log -1 '--format=%ct %h' '--abbrev=7')
    if ($LASTEXITCODE -ne 0 -or -not $line) { throw 'git log failed' }
    $seconds, $commit = $line -split ' '
    $time = [DateTimeOffset]::FromUnixTimeSeconds([long]$seconds).UtcDateTime
    $dirty = ''
    if (& git status --porcelain --untracked-files=no) { $time = [DateTime]::UtcNow; $dirty = '-dirty' }
    # A release: the commit itself has a tag. git writes to stderr if not, so ask for a list instead.
    $tag = @(& git tag --points-at HEAD | Where-Object { $_ -match '^v?\d+\.\d+(\.\d+)?$' })
    $release = ''
    if ($tag.Count -gt 0) { $release = $tag[-1] + '+' }
    return $release + $time.ToString("yyyyMMdd'T'HHmm'Z'", [Globalization.CultureInfo]::InvariantCulture) + '.' + $commit + $dirty
}

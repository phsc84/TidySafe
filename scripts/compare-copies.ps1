# Compares the window toolkit with the one of RestoreSafe, where it was copied from (docs/SPEC-pc.md
# section 20.8, D25), so that a fix made in one of them is not forgotten in the other.
#
#   powershell -ExecutionPolicy Bypass -File scripts\compare-copies.ps1 [-RestoreSafe DIR] [-Show FILE]
#
# Comments, build tags, import paths and the names of the window classes do not count. The intended
# differences stand below with their number of lines: another number means that one of the copies has
# changed. Then look at it with -Show, take the change over or not, and correct the number.
# Not part of check.ps1, because it needs the other repository. Nothing is changed.
param([string]$RestoreSafe, [string]$Show)
$ErrorActionPreference = 'Stop'
$here = Split-Path $PSScriptRoot
if (-not $RestoreSafe) { $RestoreSafe = Join-Path (Split-Path $here) 'RestoreSafe' }
if (-not (Test-Path (Join-Path $RestoreSafe 'internal\gui\win32'))) { throw "RestoreSafe is not in $RestoreSafe. Name its folder with -RestoreSafe." }

# file = lines that differ, reason
$intended = @{
    'win32/access.go'              = 6, 'more than the name for screen readers'
    'win32/controls_test.go'       = 2, 'name of a variable'
    'win32/paint.go'               = 4, 'InvalidateAll'
    'win32/uintptrescapes_test.go' = 4, 'its folders'
    'win32/win32.go'               = 8, 'TopWindow; text of an error'
    'widget/badge.go'              = 9, 'no paths in two colors'
    'widget/contrast.go'           = 4, 'colors of the badges'
    'widget/header.go'             = 35, 'check box in the header; its events for sorting and columns'
    'widget/paint_test.go'         = 27, 'no paths in two colors, no splitter'
    'widget/panel.go'              = 19, 'edit fields, tips of parts, new colors while running; a tip ends with its panel'
    'widget/sidebar.go'            = 61, 'counts beside an item; the selected item can be chosen again'
    'widget/theme.go'              = 12, 'colors of the badges'
    'widget/theme_test.go'         = 3, 'colors of the badges'
    'widget/widget_test.go'        = 122, 'the tests of the differences above; no storage bar, step trail and splitter'
    'widget/window.go'             = 6, 'other controls'
}
# in one repository only
$onlyHere = @{
    'win32/com.go' = 'COM for the save dialog'; 'win32/doc.go' = 'origin note'; 'win32/fields.go' = 'controls of the pages'
    'win32/picture.go' = 'page images'; 'win32/session.go' = 'end of the Windows session'; 'win32/shell.go' = 'Explorer, save dialog'
    'win32/textedit.go' = 'editor'; 'widget/doc.go' = 'origin note'; 'widget/link.go' = 'links'; 'widget/pages.go' = 'page images'
}
$onlyThere = @{
    'win32/folder.go' = 'folder picker'; 'win32/taskbar.go' = 'progress in the taskbar'; 'widget/actctx_test.go' = 'its manifest'
    'widget/bar.go' = 'storage bar'; 'widget/splitter.go' = 'splitter'; 'widget/trail.go' = 'step trail'
}

function Read-Code([string]$Path) {
    foreach ($line in [IO.File]::ReadAllLines($Path)) {
        $l = ($line -replace '(^|\s+)//.*$', '').TrimEnd()
        $l = $l -replace 'github\.com/phsc84/(restoresafe/internal/gui|tidysafe/internal/pcgui)/', 'TOOLKIT/' -replace '"(RestoreSafe|TidySafe)', '"APP'
        if ($l -ne '') { ($l -replace '\s+', ' ').Trim() }
    }
}

$bad = 0
function Write-Difference([string]$Text) { Write-Host "  $Text"; $script:bad++ }
foreach ($package in 'win32', 'widget') {
    $a = Join-Path $RestoreSafe "internal\gui\$package"; $b = Join-Path $here "internal\pcgui\$package"
    $names = @(Get-ChildItem "$a\*.go", "$b\*.go" | ForEach-Object Name | Sort-Object -Unique)
    foreach ($name in $names) {
        $file = "$package/$name"; if ($Show -and $Show -ne $file) { continue }
        $there = Join-Path $a $name; $own = Join-Path $b $name
        if (-not (Test-Path $there)) { if (-not $onlyHere[$file]) { Write-Difference "$file is only here" }; continue }
        if (-not (Test-Path $own)) { if (-not $onlyThere[$file]) { Write-Difference "$file is only in RestoreSafe" }; continue }
        $diff = @(Compare-Object @(Read-Code $there) @(Read-Code $own))
        if ($Show) { $diff | ForEach-Object { '{0} {1}' -f $(if ($_.SideIndicator -eq '<=') { 'RestoreSafe' } else { 'TidySafe   ' }), $_.InputObject }; continue }
        $lines, $reason = $intended[$file]
        if ($diff.Count -ne [int]$lines) { Write-Difference "$file differs in $($diff.Count) lines, expected $([int]$lines) ($(if ($reason) { $reason } else { 'no difference intended' }))" }
    }
}
if ($Show) { exit 0 }
if ($bad) { Write-Host "$bad unexpected differences. Look at each: scripts\compare-copies.ps1 -Show FILE"; exit 1 }
Write-Host "The toolkit differs from RestoreSafe only where intended ($($intended.Count) files)."

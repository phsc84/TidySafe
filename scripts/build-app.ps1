# What build-common.ps1, build-dev.ps1 and build-release.ps1 need to know
# about TidySafe. Those three are the same in all three programs.

$AppName = 'TidySafe'
$ExeName = 'tidysafe-pc.exe'
$ResourceDir = 'cmd\tidysafe-pc'
$ZipFiles = @() # beside the program and its licences; the exe carries the Mac program

$KitDir = 'internal\pcsetup\kit'
$KitFiles = 'deploy\mac\install.sh', 'deploy\mac\uninstall.sh', 'deploy\mac\golive-check.sh',
    'deploy\launchd\tidysafe.plist', 'deploy\launchd\tidysafe-ingest.plist', 'deploy\launchd\tidysafe-pf.plist',
    'deploy\launchd\tidysafe-llm.plist', 'deploy\pf\tidysafe.anchor', 'deploy\ssh\tidysafe-sshd.conf',
    'configs\policy.example.yaml', 'configs\rules.example.yaml'

# Leaves only what Git tracks in the kit folder, so tests and go build stay small.
function Clear-Kit {
    Get-ChildItem -Force $KitDir | Where-Object { $_.Name -notin '.gitignore', 'README.txt' } | Remove-Item -Recurse -Force
}

# First the Mac program (tidysafe), then the PC app, which carries the Mac kit
# (SPEC 20.3.1, C111): the Mac program of this build, the installer and its
# files with LF line ends, and the example settings.
function Invoke-AppBuild([string]$Version, [string]$Dir) {
    Invoke-GoBuild './cmd/tidysafe' "$Dir\tidysafe" "-X main.version=$Version" 'darwin' 'arm64'
    try {
        Clear-Kit
        New-Item -ItemType Directory -Force "$KitDir\bin" | Out-Null
        Copy-Item "$Dir\tidysafe" "$KitDir\bin\tidysafe"
        foreach ($file in $KitFiles) {
            $text = [IO.File]::ReadAllText((Join-Path (Get-Location) $file)) -replace "`r`n", "`n"
            [IO.File]::WriteAllText((Join-Path (Get-Location) "$KitDir\$(Split-Path -Leaf $file)"), $text, (New-Object Text.UTF8Encoding($false)))
        }
        # -H=windowsgui: a window application; no console window opens.
        Invoke-GoBuild './cmd/tidysafe-pc' "$Dir\$ExeName" "-H=windowsgui -X main.version=$Version"
    } finally {
        Clear-Kit
    }
}

# All third-party code of TidySafe is Go modules, whose texts are there already.
function Copy-AppLicenses([string]$Dir) { }

# Shared steps of build-dev.ps1 and build-release.ps1, dot-sourced by both,
# so the two builds use the same resources and flags.
# build-common.ps1, build-dev.ps1 and build-release.ps1 are the same in
# RestoreSafe, TidySafe and DeskSafe: a change is made in all three. What
# differs is in build-app.ps1.
# Compatible with Windows PowerShell 5.1 and PowerShell 7; ASCII only, because
# 5.1 reads files without a BOM as ANSI.

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$Settings = 'winres\winres.json'
$SandboxDir = 'sandbox'

. (Join-Path $PSScriptRoot 'build-app.ps1')

function Write-Step([string]$Tag, [string]$Message) {
    Write-Host "[$Tag] $Message"
}

# $ErrorActionPreference doesn't cover native programs: check the exit code.
function Assert-Native([string]$Message) {
    if ($LASTEXITCODE -ne 0) { throw $Message }
}

# The version of the build: 2.4.0 for a release, otherwise with the time and
# the commit, as in 2.4.0+dev.20261226T1010Z.5c924b2.
function Get-BuildVersion([switch]$Release) {
    $options = @()
    if ($Release) { $options += '-release' }
    $version = go tool winres version $options
    Assert-Native 'Could not get the version'
    Write-Step BUILD "Version: $version"
    return $version
}

# Icon, manifest and version information, from winres\winres.json.
function New-Resources([string]$Version) {
    Write-Step BUILD 'Generate resources (icon, manifest, version information)...'
    # Two resource files in the folder would not link; an older build may have
    # left one with another name. All of them are generated.
    Remove-Item "$ResourceDir\*.syso"
    go tool winres make "-version=$Version" -o "$ResourceDir\rsrc_windows_amd64.syso"
    Assert-Native 'Could not generate the resources'
}

# The licence texts that go with the program: GPL-3.0, the list of third-party
# code, the texts of the Go modules as built, and those the app adds.
function New-Licenses([string]$Dir) {
    Write-Step BUILD "Write the licence texts to $Dir..."
    if (Test-Path $Dir) { Remove-Item -Recurse -Force $Dir }
    New-Item -ItemType Directory -Force $Dir | Out-Null
    Copy-Item LICENSE, THIRD_PARTY_LICENSES $Dir
    go run ./tools/licences "$Dir\Go-modules.txt"
    Assert-Native 'Writing the licence texts failed'
    Copy-AppLicenses $Dir
}

function Invoke-GoBuild([string]$Package, [string]$Output, [string]$LdFlags, [string]$System = 'windows', [string]$Processor = 'amd64') {
    Write-Step BUILD "Compile $Output ($System/$Processor)..."
    # The script runs in the caller's session: restore its environment after.
    $saved = @{}
    $goEnv = @{ GOOS = $System; GOARCH = $Processor; CGO_ENABLED = '0' }
    foreach ($name in $goEnv.Keys) {
        $saved[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name, $goEnv[$name])
    }
    try {
        go build -trimpath "-ldflags=-s -w $LdFlags" -o $Output $Package
        Assert-Native "Compiling $Output failed"
    } finally {
        foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    }
}

# Builds the program into the sandbox folder.
function New-Program([string]$Version) {
    New-Resources $Version
    New-Item -ItemType Directory -Force $SandboxDir | Out-Null
    Invoke-AppBuild $Version $SandboxDir
}

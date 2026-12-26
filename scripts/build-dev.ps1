# Development build
# Compiles the program into sandbox\ for manual testing, with the same
# resources and flags as build-release.ps1 (both use build-common.ps1).
# It doesn't touch dist\: the release archive and its checksum are left as
# they are. Releases are built with build-release.ps1.
#
# The version names the build: 2.4.0+dev.20261226T1010Z.5c924b2 is commit
# 5c924b2 of 26 December 2026, 10:10 UTC, after version 2.4.0. With ".modified"
# at the end the working tree had uncommitted or untracked files, and the time
# is that of the build.
#
#   .\scripts\build-dev.ps1 [-ReleaseVersion] [-Licenses]
#
#   -ReleaseVersion  stamps the plain version, for screenshots
#   -Licenses        also writes the licence texts to sandbox\licenses, for a
#                    program that is passed on

param([switch]$ReleaseVersion, [switch]$Licenses)

. (Join-Path $PSScriptRoot 'build-common.ps1')

Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    New-Program (Get-BuildVersion -Release:$ReleaseVersion)
    if ($Licenses) { New-Licenses "$SandboxDir\licenses" }

    Write-Host ''
    Write-Step OK "Successfully compiled: $(Join-Path (Get-Location) "$SandboxDir\$ExeName")"
    Write-Host ''
} catch {
    Write-Step ERROR $_.Exception.Message
    exit 1
} finally {
    Pop-Location
}

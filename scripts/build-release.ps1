# Release build
# Brings the local main up to date with origin/main, switches to it, and
# builds there: dist\<program>-<version>.zip with dist\SHA256SUMS.txt,
# a copy of release-notes\<version>.md as dist\RELEASE-NOTES-<version>.md,
# and the program in sandbox\ for manual testing. Then it switches back to
# the branch it started on, also when the build fails.
# It needs a clean working tree, changes no tracked file, and the same
# commit gives the same program.
# The version is set by hand in winres\winres.json.
#
#   .\scripts\build-release.ps1
#
# git switch may replace this file and those it loads while they run.
# PowerShell parses a script whole before running it, and loads the
# others before the switch, so all keep running as they started.

. (Join-Path $PSScriptRoot 'build-common.ps1')

$DistDir = 'dist'
$ReleaseBranch = 'main'

function Invoke-Build {
    Write-Step BUILD 'Check dependencies...'
    # Only the success line goes to stdout; mismatches still print on stderr.
    go mod verify | Out-Null
    Assert-Native 'go mod verify failed: the module cache does not match go.sum'
    # -diff changes nothing; it fails when go.mod or go.sum is not tidy.
    go mod tidy -diff
    Assert-Native 'go.mod or go.sum is not tidy: run go mod tidy and commit the change'

    $version = Get-BuildVersion -Release

    $notes = "release-notes\$version.md"
    if (-not (Test-Path $notes)) { throw "$notes is missing: write the release notes first" }

    Write-Step BUILD "Check tag v$version..."
    # A tag of this version on another commit means the version was not
    # raised: the build would replace the released archive in dist\.
    $buildCommit = git rev-parse HEAD
    Assert-Native 'git rev-parse HEAD failed'
    # -q: no output and no stderr when the tag doesn't exist.
    $tagCommit = git rev-parse -q --verify "refs/tags/v$version^{commit}"
    if ($LASTEXITCODE -ne 0) { $tagCommit = $null }
    if ($tagCommit -and $tagCommit -ne $buildCommit) {
        throw "Tag v$version marks another commit: set the new version in $Settings first"
    }

    Write-Step BUILD "Prepare $DistDir directory..."
    New-Item -ItemType Directory -Force $DistDir | Out-Null

    New-Program $version
    New-Licenses "$DistDir\licenses"

    $zipName = "$AppName-$version.zip"
    $zipPath = Join-Path (Get-Location) "$DistDir\$zipName"

    Write-Step BUILD "Delete old ZIP archives in $DistDir..."
    Remove-OldFiles "$DistDir\$AppName-*.zip"

    Write-Step BUILD "Create $zipName..."
    $content = @("$SandboxDir\$ExeName") + $ZipFiles + "$DistDir\licenses"
    Compress-Archive -Path $content -DestinationPath $zipPath -Force

    Write-Step BUILD 'Write SHA256SUMS.txt...'
    # The format of sha256sum: "<hash>  <file>", one line, LF.
    $hash = (Get-FileHash -Algorithm SHA256 $zipPath).Hash.ToLower()
    $sums = Join-Path (Get-Location) "$DistDir\SHA256SUMS.txt"
    [IO.File]::WriteAllText($sums, "$hash  $zipName`n")

    Write-Step BUILD "Copy $notes to $DistDir..."
    Remove-OldFiles "$DistDir\RELEASE-NOTES-*.md"
    Copy-Item -Force $notes "$DistDir\RELEASE-NOTES-$version.md"

    $here = Get-Location
    Write-Host ''
    Write-Step OK "Successfully created: $zipPath"
    Write-Step OK "Checksum: $sums"
    Write-Step OK "Release notes: $here\$DistDir\RELEASE-NOTES-$version.md"
    Write-Step OK "Successfully compiled: $here\$SandboxDir\$ExeName"
    if ($tagCommit) {
        Write-Step OK "Tag v$version marks the built commit $buildCommit"
    } else {
        Write-Step NEXT 'Tag the built commit:'
        Write-Host "       git tag -a v$version $buildCommit -m `"Release version $version`""
        Write-Host "       git push origin v$version"
    }
    Write-Host ''
}

function Remove-OldFiles([string]$Pattern) {
    foreach ($file in Get-ChildItem $Pattern -ErrorAction SilentlyContinue) {
        try { Remove-Item -Force $file.FullName }
        catch { Write-Step WARN "Could not delete `"$($file.FullName)`"" }
    }
}

Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    Write-Step GIT 'Check the working tree...'
    git rev-parse --is-inside-work-tree | Out-Null
    Assert-Native "`"$(Get-Location)`" is not a Git working tree"
    # go build stamps uncommitted and untracked files as vcs.modified
    # into the exe, and git switch would carry them over to main.
    $status = git status --porcelain
    Assert-Native 'git status failed'
    if ($status) { throw 'The working tree is not clean: commit or stash your changes first' }

    $startBranch = git branch --show-current
    if (-not $startBranch) { throw 'HEAD is detached: switch to a branch first' }

    Write-Step GIT "Update $ReleaseBranch from origin..."
    # fetch into the branch that is checked out is refused; pull instead.
    if ($startBranch -eq $ReleaseBranch) {
        git pull --ff-only origin $ReleaseBranch
    } else {
        git fetch origin "${ReleaseBranch}:${ReleaseBranch}"
    }
    Assert-Native "Could not bring $ReleaseBranch up to date with origin/$ReleaseBranch"

    # pull --ff-only accepts a local main that is ahead of origin/main;
    # the release is exactly what origin/main holds, nothing else.
    $localCommit = git rev-parse -q --verify "refs/heads/$ReleaseBranch"
    $remoteCommit = git rev-parse -q --verify "refs/remotes/origin/$ReleaseBranch"
    if (-not $remoteCommit) { throw "origin/$ReleaseBranch is unknown: check the remote origin" }
    if ($localCommit -ne $remoteCommit) {
        throw "$ReleaseBranch has commits that origin/$ReleaseBranch doesn't: push them through a pull request, or reset $ReleaseBranch to origin/$ReleaseBranch"
    }

    $switched = $false
    if ($startBranch -ne $ReleaseBranch) {
        Write-Step GIT "Switch from $startBranch to $ReleaseBranch..."
        git switch $ReleaseBranch
        Assert-Native "Could not switch to $ReleaseBranch"
        $switched = $true
    }

    $failed = $false
    try {
        Invoke-Build
    } catch {
        Write-Step ERROR $_.Exception.Message
        $failed = $true
    } finally {
        if ($switched) {
            Write-Step GIT "Switch back to $startBranch..."
            git switch $startBranch
            if ($LASTEXITCODE -ne 0) {
                Write-Step ERROR "Could not switch back to $startBranch"
                $failed = $true
            }
        }
    }
    if ($failed) { exit 1 }
} catch {
    Write-Step ERROR $_.Exception.Message
    exit 1
} finally {
    Pop-Location
}

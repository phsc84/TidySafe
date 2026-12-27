# TidySafe – Development guide (Windows)

How to set up a machine for TidySafe, make its icon, build it, and test it by hand. Branches, commits, pull requests and releases are in [CONTRIBUTING.md](CONTRIBUTING.md), the CI jobs in [GUIDE-ci.md](GUIDE-ci.md).

## 1. Set up a machine

You need Windows 10 or 11 (64-bit), [Go](https://go.dev/dl/) and [Git](https://git-scm.com/download/win), and for pull requests and releases the [GitHub CLI](https://cli.github.com/) (`gh`):

```powershell
winget install --id GoLang.Go -e
winget install --id Git.Git -e
winget install --id GitHub.cli -e
```

In a new terminal, get the source, check it and build it:

```powershell
git clone https://github.com/phsc84/TidySafe.git
cd TidySafe
.\scripts\check.ps1 -InstallHook   # once after cloning: the privacy guard before each commit
.\scripts\check.ps1                # must end with CHECK OK
.\scripts\build-dev.ps1
```

`go.mod` names the exact Go version; an older Go downloads it by itself. `check.ps1` installs its tools on first use. If Windows blocks the scripts, allow your own ones once with `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`.

**The Mac** (Apple silicon) has no source checkout (D28): programs and tests are built on the PC and run on the Mac over SSH.

1. Prepare the Mac: [GUIDE-install.md](GUIDE-install.md) A1 to A4 (Remote Login, Homebrew, Ollama).
2. Once per PC, set up the SSH key for development; `NAME` is the short name of the administrator on the Mac. Users of TidySafe don't need this key (C111).
3. Run the tests there. The script must end with `RESULT: OK`; a skipped test on the Mac counts as a failure.

```powershell
.\scripts\setup-ssh.ps1 -AdminUser NAME
.\scripts\mac-test.ps1
```

In Visual Studio Code, open the project folder and accept the extensions of `.vscode/extensions.json`. Its settings are in `.vscode/settings.json`, line ends and indentation in `.editorconfig`.

## 2. Create the icon with Greenfish Icon Editor Pro

Goal: create `assets\icon\TidySafe_light.ico`, the icon of the Windows executable (`icon` in `winres\winres.json`). The sources (SVG and PNG) are in the same folder. RestoreSafe and DeskSafe have their icons in `assets\icon\` too, in the same style and sizes, and are made the same way.

1. Open Greenfish Icon Editor Pro.
2. Import the SVG source from `assets\icon\`.
3. Icon > Generate Windows icon from image.
4. Include these sizes; 20, 24 and 64 are for screens at 125%, 150% and 200%:
   - 16x16
   - 20x20
   - 24x24
   - 32x32
   - 48x48
   - 64x64
   - 256x256
5. Keep the default settings:
   - Pad with transparency to keep aspect ratio
   - Dither method: Floyd-Steinberg
6. Save as `assets\icon\TidySafe_light.ico`.

`build-release.ps1` and `build-dev.ps1` embed the icon, the application manifest and the version information. The tool `winres` of [safekit](https://github.com/phsc84/safekit) makes them from `winres\winres.json`; the manifest is the same in RestoreSafe, TidySafe and DeskSafe (`docs/SPEC-winres.md` there). It is pinned in `go.mod` like the other tools, so there is nothing to install.

The scripts `build-common.ps1`, `build-dev.ps1` and `build-release.ps1` are the same in all three programs; a change is made in all of them. What differs is in `build-app.ps1`.

The icons in the tray are the same icon with a colored mark for the state (C199). After a change of the program icon, draw them again: `go run deploy/pc/icons/gen.go`.

## 3. Build

**For testing:** `.\scripts\build-dev.ps1` writes two programs to `sandbox\` and leaves `dist\` as it is:

| File | What it is |
|---|---|
| `tidysafe` | the program for the Mac (darwin/arm64) |
| `tidysafe-pc.exe` | the PC app, which carries the Mac program and its installer |

To install a build, double-click `sandbox\tidysafe-pc.exe`: it replaces the installed app, and *Update the Mac…* in its tray menu brings the Mac up to date ([GUIDE-install.md](GUIDE-install.md) part B). `.\scripts\mac-kit.ps1` only copies the Mac program and the installer to the Mac and installs nothing.

Don't run a build and `check.ps1` in the same folder at the same time: the build puts files into `internal\pcsetup\kit` and takes them away again.

**A release:** `.\scripts\build-release.ps1` builds the released state, whatever branch you are on: it brings the local `main` up to date with `origin/main`, switches to it, builds, and switches back, also when the build fails. It needs a clean working tree and changes no tracked file. It writes `TidySafe-<version>.zip`, its checksum `SHA256SUMS.txt` and the release notes (from `release-notes\`) to `dist\`, and both programs to `sandbox\`. The ZIP holds `tidysafe-pc.exe` and the folder `licenses`. It fails when the release notes are missing, and when the tag of the version already marks another commit.

**The version** is set in `winres\winres.json`, the only place. A development build names the time and the commit in it, for example `1.0.0+dev.20261226T1010Z.5c924b2`; with uncommitted changes it ends in `.modified`.

The scripts `build-common.ps1`, `build-dev.ps1` and `build-release.ps1` are the same in RestoreSafe, TidySafe and DeskSafe; a change is made in all of them. What differs is in `build-app.ps1`.

## 4. Manual testing

- The checklist is [GUIDE-test.md](GUIDE-test.md).
- `sandbox\` is the folder for builds. It is ignored by Git. Private data never belongs into the repository folder.
- `.\scripts\check-start.ps1` starts the built PC app without settings and quits it; CI does the same (job `gui`). Quit your own TidySafe first.

### Tests on the Mac

```powershell
.\scripts\mac-test.ps1                                  # all tests and checks of the command line
.\scripts\mac-test.ps1 -Tags integration,faultinject    # integration and fault injection
.\scripts\mac-test.ps1 -Race                            # with the race detector
.\scripts\mac-test.ps1 -Model gemma4:12b                # also tries the language model
.\scripts\mac-test.ps1 -BuildOnly                       # builds into bin\tidysafe-test, without connecting
```

Nothing is installed on the Mac; each run replaces `~/tidysafe-test`. What the script checks is in [SPEC-test.md](SPEC-test.md) §23.6. The `Makefile` holds the same checks for an optional checkout on a Mac.

**The language model before TidySafe is installed:** `brew install ollama && brew services start ollama`, then `ollama pull <model>` (§23.8). The installer of TidySafe later runs Ollama as a user of its own (App. K), and this step is no longer needed.

### Quality

`.\scripts\quality.ps1` measures the level of [SPEC-quality.md](SPEC-quality.md) on the PC and the Mac and writes [quality/REPORT.md](quality/REPORT.md).

### Fuzzing

What fuzzing does, how to run it on the PC, and what to do when a target fails: [GUIDE-ci.md](GUIDE-ci.md) section 6.

package extract

import (
	"context"
	"path/filepath"
)

// The tools parse untrusted files, so each runs in a file sandbox (§9.1, C124): it can read the
// system, Homebrew and its per-file work folder, write only into the work folder, start no other
// program and use no network. A defect in a parser then reaches neither the archive nor state_dir.

const sandboxExec = "/usr/bin/sandbox-exec"

const sandboxProfile = `(version 1)
(deny default)
(import "bsd.sb")
(allow process-exec (literal (param "TOOL")))
(allow file-read* (literal (param "TOOL")) (subpath "/opt/homebrew") (subpath "/usr/lib") (subpath "/usr/share") (subpath "/System") (subpath "/Library/Fonts") (subpath (param "WORK")))
(allow file-write* (subpath (param "WORK")) (literal "/dev/null"))
(deny network*)
`

// sipsProfile adds what sips needs to convert an image: the temporary folder macOS gives each user,
// where it writes its result first (the folders of other users are closed by their own rights), and
// the shared image memory of the system (IOSurface) for full-page HEIC; not the graphics driver.
const sipsProfile = `(allow file-read* file-write* (regex #"^/private/var/folders/[^/]+/[^/]+/T(/|$)"))
(allow iokit-open-user-client (iokit-user-client-class "IOSurfaceRootUserClient"))
`

// RunSandboxed is Run in the file sandbox, with dir as the work folder.
func (r *Runner) RunSandboxed(ctx context.Context, dir, tool string, args ...string) (Result, error) {
	argv, err := sandboxArgs(dir, tool, args)
	if err != nil {
		return Result{}, err
	}
	return r.Run(ctx, dir, sandboxExec, argv...)
}

// sandboxArgs are the arguments of sandbox-exec. The sandbox compares real paths, so symbolic links
// (/var, the tools of Homebrew) are resolved here.
func sandboxArgs(dir, tool string, args []string) ([]string, error) {
	work, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(tool)
	if err != nil {
		return nil, err
	}
	profile := sandboxProfile
	if real == "/usr/bin/sips" {
		profile += sipsProfile
	}
	return append([]string{"-D", "WORK=" + work, "-D", "TOOL=" + real, "-p", profile, real}, args...), nil
}

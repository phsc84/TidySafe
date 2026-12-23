// Package pcgui holds the native windows of the PC app (D35, D36): the maintenance window (§20.3.1)
// and the user interface (SPEC-gui §18). It draws what pcsetup and the Mac say and decides nothing.
// Window, layout and table follow RestoreSafe's internal/gui (commit c1e81bf, GPL-3.0).
//
// All windows of a process live on one thread. Work that can wait (network, files) runs in other
// goroutines, which hand their results back with window.post.
package pcgui

// Request is what a maintenance window was opened for.
type Request uint32

// Requests.
const (
	RequestMacUpdate Request = iota + 1
	RequestEditRules
	RequestEditSettings
	RequestSetup
	RequestUninstall
)

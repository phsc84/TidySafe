// Package win32 is a thin wrapper over the Win32 functions, structures and constants the window
// uses (SPEC-gui §18.2). It contains no logic: each function calls one Windows API and converts its
// failure into an error.
//
// Origin: copied from RestoreSafe (github.com/phsc84/RestoreSafe, internal/gui/win32, commit
// c1e81bf, GPL-3.0) for C136, without the folder picker; extended here. It depends on nothing but
// golang.org/x/sys/windows.
package win32

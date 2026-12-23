// Package win is the Windows layer of the PC app (SPEC §20.7, App. I.5): tray icon and menu,
// balloons, the hidden message window, the single-instance mutex, power and address-change
// events, DPAPI, registry entries, shortcuts, the caller's console and the browser launcher. Win32 only through
// golang.org/x/sys/windows (no cgo, no tray module, D8); everything else of the app is in pcapp.
package win

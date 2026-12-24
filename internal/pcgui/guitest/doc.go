// Package guitest prepares a test binary for the window's controls: it has no manifest of its own,
// so common controls 6 and per-monitor DPI awareness v2 are switched on here, as the manifest does
// for tidysafe-pc.exe. Only tests import it.
package guitest

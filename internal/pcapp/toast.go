package pcapp

import (
	"errors"
	"strings"
)

// Toasts (§20.7.4, C79): notifications stay in the Windows notification center. The Start menu
// shortcut carries the app ID and the toast activator ID (§20.3 step 9); a click opens the
// window through the tidysafe: protocol, so it needs no running app.
const (
	// AppID is the shortcut's System.AppUserModel.ID and the toast notifier's ID.
	AppID = "TidySafe.PC"
	// ToastActivatorCLSID is the shortcut's System.AppUserModel.ToastActivatorCLSID: fixed,
	// Windows needs it to keep the toast in the notification center; no COM activator is registered.
	ToastActivatorCLSID = "{45CBEFBA-EA7D-4198-983E-F7B0D0399D42}"
	// ToastGroup is the group of every TidySafe toast.
	ToastGroup = "TidySafe"
	// ShortcutName is the file name of the desktop and Start menu shortcuts.
	ShortcutName = "TidySafe.lnk"
)

// Kind is a notification's kind and its toast tag: a newer notification replaces the older one
// of the same kind (§20.7.4).
type Kind string

const (
	KindConnection Kind = "connection" // Mac not reachable, Connection restored, daemon down
	KindSummary    Kind = "summary"
	KindAttention  Kind = "attention"
	KindError      Kind = "error" // Blocked / Error, token rejected
	KindTest       Kind = "test"  // setup's and test-notify's test notification
)

// ErrNoChrome: Google Chrome is not installed; the window opens in Chrome only (D24, C85).
var ErrNoChrome = errors.New("chrome.exe not found in App Paths")

// NoChromeText is the message when Chrome is missing (§20.7.1).
const NoChromeText = "TidySafe needs Google Chrome: install it from google.com/chrome"

// ErrNotificationsOff is a Notifier's answer when the user or a policy turned TidySafe's
// notifications off in Windows: no balloon either, that is the user's choice (§20.7.4).
var ErrNotificationsOff = errors.New("notifications for TidySafe are turned off in Windows")

// ToastXML is the fixed ToastGeneric template with escaped text (§20.7.4): title and text,
// a click is tidysafe:open through protocol activation; no image, no sound setting, no buttons.
func ToastXML(title, text string) string {
	var b strings.Builder
	b.WriteString(`<toast launch="tidysafe:open" activationType="protocol"><visual><binding template="ToastGeneric">`)
	b.WriteString("<text>" + xmlEscape(title) + "</text>")
	if text != "" {
		b.WriteString("<text>" + xmlEscape(text) + "</text>")
	}
	b.WriteString("</binding></visual></toast>")
	return b.String()
}

var xmlReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// xmlEscape escapes text for an element or attribute and drops characters XML 1.0 forbids.
func xmlEscape(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF) {
			return r
		}
		return -1
	}, s)
	return xmlReplacer.Replace(s)
}

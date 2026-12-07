# DeskSafe changes for the alignment with TidySafe

For the DeskSafe project (github.com/phsc84/DeskSafe, checked at commit `eb6cf05`). TidySafe v0.9 was aligned to DeskSafe; most points are already true in DeskSafe and need no change. Three small changes remain.

## Already aligned (no change)

| Topic | DeskSafe | TidySafe v0.9 |
|---|---|---|
| Bind and Host check | `127.0.0.1` only, Host exactly `127.0.0.1:<port>` (SEC-1, SEC-3) | same |
| Origin check | SEC-4 | same |
| Look and shell | UI-1 to UI-3, `web/css/app.css` | copies `app.css` (origin noted), same shell and shortcuts |
| License, Go | GPL-3.0, Go 1.27, module `github.com/phsc84/desksafe` | GPL-3.0, Go 1.27, module `github.com/phsc84/tidysafe` |
| Shared code | copied with an origin note (`internal/dialog` from RestoreSafe) | same approach |

## Change 1 — Browser rule (AR-2, `internal/launch`)

Same rule in both tools: **Chrome if installed, else Edge, else the default browser.**

New text for AR-2:

> - **AR-2** On start the exe binds `127.0.0.1` on a random free port, creates a random 256-bit session token, and opens the interface in an app window (`--app=<url>`, window size 1000 × 720 DIP):
>   1. Google Chrome (`chrome.exe`), found via `App Paths` (HKLM, then HKCU);
>   2. else Microsoft Edge (`msedge.exe`), found the same way;
>   3. else the default browser (`ShellExecute`).
>
>   The same rule is used by TidySafe's PC scripts.

Code (`internal/launch/launch_windows.go`; not compiled here, please run `build.ps1`):

```diff
--- a/internal/launch/launch_windows.go	2026-12-05 08:53:30.726947868 +0100
+++ b/internal/launch/launch_windows.go	2026-12-05 09:09:21.714244199 +0100
@@ -10,23 +10,27 @@
 	"golang.org/x/sys/windows/registry"
 )
 
-// Open shows url in an Edge app window, or in the default browser when
-// Edge isn't installed.
+// Open shows url in an app window of Chrome, else Edge, else the default
+// browser (AR-2; the same rule as TidySafe).
 func Open(url string) error {
-	if edge := edgePath(); edge != "" {
-		cmd := exec.Command(edge, "--app="+url, fmt.Sprintf("--window-size=%d,%d", width, height))
+	for _, exe := range []string{"chrome.exe", "msedge.exe"} {
+		p := appPath(exe)
+		if p == "" {
+			continue
+		}
+		cmd := exec.Command(p, "--app="+url, fmt.Sprintf("--window-size=%d,%d", width, height))
 		if err := cmd.Start(); err == nil {
-			go cmd.Wait() //nolint:errcheck // reap; Edge may hand off to a running instance and exit
+			go cmd.Wait() //nolint:errcheck // reap; the browser may hand off to a running instance and exit
 			return nil
 		}
 	}
 	return windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(url), nil, nil, windows.SW_SHOWNORMAL)
 }
 
-// edgePath finds msedge.exe through App Paths.
-func edgePath() string {
+// appPath finds exe through App Paths (machine-wide first, then per user).
+func appPath(exe string) string {
 	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
-		k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\msedge.exe`, registry.QUERY_VALUE)
+		k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+exe, registry.QUERY_VALUE)
 		if err != nil {
 			continue
 		}
```

Also update the README (line 5: "shown in an Edge app window" → "shown in a browser app window (Chrome or Edge)"; layout: "Edge app window / default browser" → "browser app window (Chrome, Edge, default)") and decision 3:

> | 3 | Browser app window: Chrome, else Edge, else the default browser (same rule as TidySafe); no embedded engine (no WebView2, no Electron). | 2026-12-05 |

## Change 2 — SEC-5 matches the code

`internal/server/server.go` already sends `base-uri 'none'; form-action 'none'`, but SEC-5 doesn't list them. New text:

> - **SEC-5** Static responses carry `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'`, plus `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`. No inline scripts. TidySafe uses the same policy with `form-action 'self'`, because it submits forms.

## Change 3 — Note the shared styles (UI-1)

Add to UI-1:

> TidySafe copies this palette and shell (`internal/ui/static/app.css` there). When the token block in `web/css/app.css` changes, update TidySafe's copy too.

And a decision:

> | 9 | Aligned with TidySafe (the Mac document agent): same look and shell, browser rule, request guard and headers, `127.0.0.1`, license, Go version. Lifecycle, authentication and the JS requirement stay different. | 2026-12-05 |

## Optional — TidySafe launcher card

Not part of the alignment; only if you want it. A category "Home" in `web/js/tools.js` with one card "TidySafe" ("Open the activity of the document agent on the Mac"), whose page calls a new endpoint `POST /api/open-tidysafe`. The server runs `ShellExecute("tidysafe:open")`, the protocol registered by TidySafe's `install-pc.ps1`, which opens the tunnel and the TidySafe window. DeskSafe opens no network connection and stores nothing; without TidySafe installed, the card shows "TidySafe isn't installed on this PC."

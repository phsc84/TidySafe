# Guide: manual test

| | |
|---|---|
| Status | Living |
| Covers | The manual checklist (§23.9): what only a person can check, in one go, before 1.0 and again before go-live. Everything else is covered by automated tests ([SPEC-test.md](SPEC-test.md)) |

Report the number of the item and what you saw.

On the user's PC, with the Mac running. Notifications are checked where they appear: on screen and afterwards in the notification center (C79). A shortened `offline_notify_after_seconds` (minimum 60) is allowed for items 4 and 9; reset it afterwards. The app is restarted by the user (tray *Quit*, then the Start menu), not from a developer's shell.

1. Double-click `sandbox\tidysafe-pc.exe`. Setup's window has the focus; Windows asks once for the permission to copy the program to `C:\Program Files\TidySafe` (C138), and *No* changes nothing; the connection test says OK, the test notification appears and stays in the notification center, the window opens. All steps are in one list, also those before the password; the last page keeps them and shows the result below, scrolled into view, each line with a check mark (C140, C142).
2. Build a new version and double-click `sandbox\tidysafe-pc.exe` again: the running app quits, is replaced and starts again; nothing else changes.
3. Log off and on: tray icon, window opens without any prompt (G6).
4. Network off: *Offline* within 2 minutes; the open window keeps its page and shows the bar of §18.4, and recovers by itself; one notification after 10 minutes, "Connection restored" afterwards, which replaces it in the notification center.
5. Sleep and resume the PC: connected again within seconds, no notification.
6. Restart the Mac: reconnects by itself, *Daemon down* ends within 15 s after the daemon is back; no notification if back within 10 minutes.
7. Remove the PC's line from `authorized_keys`: *Error* and one notification; `tidysafe-pc.exe setup` repairs it after the installer ran. After `setup --new-key`, `authorized_keys` holds one line for this PC (C87).
8. Change `host_key` in `config.json`: *Blocked*, no retry, a message without scripts; setup shows both fingerprints and replaces the key only after *Both are the same* (C81).
9. Stop the daemon: *Daemon down*, one notification after 10 minutes.
10. `tidysafe stop` (kill switch): red icon and a notification within one poll, repeated after 60 minutes.
11. *Open* (tray click, shortcut, notification) brings the open window to the front, also when it was minimized, and opens no second one.
12. `key.dpapi` copied to another Windows account: unreadable, *Error: run setup again*.
13. Do not disturb on: no notification on screen, states still change.
14. **Versions** (C134): *Update the Mac…* shows the versions of the Mac and of the app with their dates and says whether there is an update; right after an update it says that the Mac is up to date. The window (bottom left) and *About* (for the PC app and the Mac) show the same date. When a newer `tidysafe-pc.exe` updates the PC, its first page shows the current and the new version (C152); for a program from before C192 the current version is "an earlier version", once. An older `tidysafe-pc.exe` warns that it is older than the Mac and setup offers no update; install the newest one again afterwards.
15. **Document without a day** (C133): with a rule that reads the month and a document of this sender in the archive named by year and month, upload a new one, e.g. a payslip, that also mentions the full date of something else. The proposal has the folder of the right year and the archive's name with the new `YYYY-MM`; *Only month and year* is ticked. A bank statement named by year and month, with a full date, does not show the box (C145). In `supervised` and `live`, the filed document has that name.

The windows for the Mac (C136):

16. *Update the Mac…*: the overview names only what changes; each step gets its check mark, *Sign in to the Mac* first (C140); *Details* shows the raw output; at the end *TidySafe is up to date*. No console appears.
17. *Edit Mac settings…*, from the *Settings* page and from the tray: change a label → in force at once, without a second password. A typing error in `mode` → problem with its line, a click goes there, nothing was saved. `dry_run` → `supervised` → password, overview with "write access", progress (only when the time for `supervised` has come).
18. *Edit rules…*, from the *Rules* page and from the tray: as 17, without the installer. In both editors (C188): the line numbers stay beside their lines while scrolling, the colors follow what you type, *Find* highlights all places, also after a click into the text, shows "2 of 5", its arrows go through them and its X clears it, and the text stops with the mouse wheel. A change shows *Unsaved changes* and an amber mark; *Save* keeps the editor open, says *Saved* and turns the mark green; save a second change right after it; *Close* with a change asks; nothing moves when a message appears (C189).
19. Pull the network cable while the language model starts: *The connection to the Mac was lost*; afterwards *Try again* completes the installation.
20. Setup on a PC without TidySafe data (`TIDYSAFE_PC_DATA`): all pages by keyboard only, and at 150 %.

The native interface (C137):

21. Uninstall Chrome or rename its *App Paths* key: nothing changes for TidySafe. `netstat -ano` shows no listening port of `tidysafe-pc.exe`.
22. File ten documents only by keyboard. Then ten by mouse. Choose a sender from the list and a day from the calendar: both are shown from their first character (C201). After the last waiting document is filed, *Needs your attention* no longer names it at once (C202).
23. While typing in a waiting document: pull the network cable, wait for the bar, plug it in: the text is still there, *File now* works.
24. The same document in two PCs, or corrected in the archive while it is open: *File now* refuses with a clear message.
25. *Open folder* for a filed document: Explorer shows it selected. *Save original…*, open it in the PDF reader: protected view.
26. 100, 150 and 200 %, a second screen, high contrast; Narrator reads a waiting document so that it can be filed.
27. **Sorting** (C139): click each header in *Rules* and in *Settings → Categories*, twice: the rows and the arrow follow, a selected rule stays selected, and the order is still there after a look at another page.
28. **Delete and move back** (C143), with unimportant documents: *Delete…*, then *Restore* on the page *Bin*: it waits again. Delete two more, *Empty bin…*: the page is empty, and the documents' pages say so. *Move back to Downloads*: the file is in Downloads and opens; its original has left `_ingested/` within 10 minutes and is in the Trash of the Mac. The folder is the one of *Settings → PC*: choose another with *Change folder…*, move a document back, and it is there (C231). A document uploaded after the update of C235, by *moving* it into the upload folder, has the modification time it had before the upload, in a folder of iCloud Drive too, and still a few seconds later (C244). The other settings of *PC* (C232): switch *Show notifications* off and look at the tray menu, switch it on there and look at the page; both show the same. Turn the network of the PC off: the page still opens and changes. *Edit PC settings…* in the tray menu opens this view, with the window open and closed (C241); in both views the path of the file stands below the description at the top (C242), on *Rules* too. Scroll both views of *Settings* with the wheel and with the bar: nothing flickers, and nothing is left behind (C233). Click through the sidebar, fold and unfold a section, file a document: each page changes at once, without flicker (C238), and *Settings* does not feel slow (C239). Do it at 150 % and on a second screen too.
29. A week of normal use. What was better in the web page?
30. **Upload** (C225–C228, C230), with `runtime.stable_after: 20s` and `runtime.scan_interval: 10s` in the settings and the window open. After *Update the Mac…*, the section `ingest` has neither of them any more. Then upload one document. It appears in *New* and *Waiting for you* together, and the notification says "1 to review", not "activity". Upload three at once: one notification. After *Mark as seen*, the card *New* says "Nothing new.", with the time right after its title and no line about events (C229). Change a setting of the Mac: the card says "1 change in the Log". Follow the link: the new entry is bold. Back on the Dashboard the line is gone, and new documents are still there (C243). Upload another one and click *Check for uploads* at once: it appears earlier than without the click (C236). While the Mac reads the archive after an update, an upload does not take longer (C234).
31. **Where the values were found** (C245), with waiting documents that matter for it: statements of several accounts, an invoice, a photo or scan. The page images frame sender, account and date, each in the color of the sign beside its field, and *Account* names the right account. Compare the framed date with the one in the form. Zoom with Ctrl and the wheel: the frames stay around their words. Change the date: its frame and sign go, and the line below the images says "Changed by you". For a value that is not framed, that line says why, and it is true.
32. Last, because it removes TidySafe (C146). First on a second PC, if there is one: Windows *Settings → Apps → Installed apps → TidySafe → Uninstall*, *Only this PC*: the program, its data folder, its shortcuts and its notifications are gone, and `secrets list` on the Mac does not name it. Then, with one unimportant document waiting, *The Mac and this PC* with *Save the history first*: the document is in *TidySafe – not filed* and opens, the history is in the home folder, `ls -le` of the archive shows no `tidysafe`, and the steps of the last page can be done as written.


#!/bin/bash
# Removes TidySafe from the Mac (SPEC-pc 20.3.3, C146). The PC app runs it; by hand, from ~/tidysafe-install:
#   sudo bash uninstall.sh                          everything
#   sudo bash uninstall.sh --scope pc --pc NAME     only the access of one PC
# Options for everything: --history yes  saves journal, rules and settings in your home folder first
#                         --tools yes    also removes Ollama, Poppler and Tesseract (Homebrew)
# It never deletes a document: what is still in TidySafe's own folders goes into a folder beside the
# archive before anything is removed. It can be run again and continues where it stopped.
set -u
APP=""; BEGUN=no; ENDED=no; LEFT=no
# --- app begin (tested by deploy/mac/install_test.go; mark and ask are those of install.sh) ---
# mark TYPE [FIELD...]: one line for the PC app (SPEC-pc 20.3.2, C136); nothing when run by hand.
mark() {
  [ -n "$APP" ] || return 0
  printf '\n@%s' "$APP"
  for mk_f in "$@"; do printf '\t%s' "$(printf '%s' "$mk_f" | LC_ALL=C tr '\000-\037\177' ' ')"; done
  printf '\n'
}
step() { mark step "$1"; [ -n "$APP" ] || printf '\n== %s\n' "$2"; }       # ID TITLE
ok()   { mark ok "$1";   [ -n "$APP" ] || printf '  ok: %s\n' "$1"; }
bad()  { LEFT=yes; mark warn "$1"; [ -n "$APP" ] || printf '  NOT DONE: %s\n' "$1"; } # something is left
kept() { mark kept "$1"; [ -n "$APP" ] || printf '  kept: %s\n' "$1"; }
todo() { mark todo "$1"; [ -n "$APP" ] || printf '  you can do: %s\n' "$1"; }
plan() { # new|warn TEXT
  mark plan "$1" "$2"; [ -z "$APP" ] || return 0
  case "$1" in new) printf '  - %s\n' "$2" ;; *) printf '  WARNING: %s\n' "$2" ;; esac
}
die()  { ENDED=yes; mark stop "$BEGUN" "$1"; [ -n "$APP" ] || printf '\nSTOPPED: %s\n' "$1" >&2; exit 1; }
# ask ID PROMPT: one line from the app or the terminal, in ANSWER.
ask() {
  mark ask "$1"; [ -n "$APP" ] || printf '%s' "$2"
  IFS= read -r ANSWER || die "The connection ended before the answer."
}
# --- app end ---

# --- fn begin (tested by deploy/mac/install_test.go) ---
# doc_count DIR...: what is in the folders and is not a folder; files of macOS and TidySafe's own do not count.
doc_count() {
  dc_n=0
  for dc_d in "$@"; do
    [ -d "$dc_d" ] || continue
    dc_n=$((dc_n + $(find "$dc_d" ! -type d ! -name .DS_Store ! -name '.tidysafe-*' -print0 | LC_ALL=C tr -cd '\000' | wc -c)))
  done
  echo $dc_n
}
# free_name PATH: PATH, or PATH with a number if something has that name already.
free_name() {
  fn_p=$1; fn_n=2
  while [ -e "$fn_p" ] || [ -L "$fn_p" ]; do fn_p="$1 $fn_n"; fn_n=$((fn_n + 1)); done
  printf '%s' "$fn_p"
}
# keep_docs TO DIR...: moves the folders that hold documents into the new folder TO, as they are. A folder
# without documents stays where it is. Nothing is overwritten or deleted.
keep_docs() {
  kd_to=$1; shift
  mkdir "$kd_to" || return 1
  for kd_d in "$@"; do
    [ -d "$kd_d" ] && [ ! -L "$kd_d" ] && [ "$(doc_count "$kd_d")" != 0 ] || continue
    kd_new="$kd_to/$(basename "$kd_d")"
    [ ! -e "$kd_new" ] && mv "$kd_d" "$kd_new" && [ ! -e "$kd_d" ] || return 1
    if [ -d "$kd_new/.trash" ] && [ ! -e "$kd_to/bin" ]; then mv "$kd_new/.trash" "$kd_to/bin" || return 1; fi
  done
}
# drop_empty DIR: removes a folder tree that holds no document; fails if there is one.
drop_empty() {
  [ -d "$1" ] || return 0
  [ "$(doc_count "$1")" = 0 ] || return 1
  find "$1" -type f \( -name .DS_Store -o -name '.tidysafe-*' \) -exec rm -f {} +
  find "$1" -depth -type d -exec rmdir {} \; 2>/dev/null
  [ ! -e "$1" ]
}
# drop_key_line FILE NAME: takes the line of one PC out of authorized_keys; the lines of the others stay.
drop_key_line() {
  [ -f "$1" ] || return 0
  dk_tmp=$(mktemp) || return 1
  awk -v c="tidysafe-pc@$2" '$NF != c' "$1" >"$dk_tmp" && cat "$dk_tmp" >"$1"; dk_rc=$?
  rm -f "$dk_tmp"; return $dk_rc
}
# key_names FILE: the names of the PCs in authorized_keys, one per line.
key_names() { [ ! -f "$1" ] || sed -nE 's/^.* tidysafe-pc@([A-Za-z0-9_-]+)$/\1/p' "$1"; }
# join: the lines of stdin as "a, b, c".
join() { awk 'NF { printf "%s%s", s, $0; s = ", " }'; }
# strip_acl GROUP DIR: takes every access entry of GROUP away, also inherited ones; the others stay.
strip_acl() {
  find -x "$2" -acl ! -type l -exec bash -c '
    g=$1; shift
    for f in "$@"; do
      for i in $(ls -ldeq "$f" | sed -nE "s/^ *([0-9]+): group:$g .*/\1/p" | sort -rn); do chmod "-a#" "$i" "$f"; done
    done' bash "$1" {} +
}
# acl_count GROUP PATH: how many entries of GROUP are left; ls -R does not show those of the folder itself.
acl_count() { { ls -ldeq "$2"; [ ! -d "$2" ] || ls -leRq "$2"; } 2>/dev/null | grep -cE "^ +[0-9]+: group:$1 "; }
# --- fn end ---

stopped() { die "You stopped the removal. Run it again to continue."; }
trap stopped INT TERM HUP
trap '[ $? = 0 ] || [ $ENDED = yes ] || die "An unexpected error; the details show the last command. No document was deleted; the removal can be run again."' EXIT

SCOPE=all; PC=""; TOOLS=no; HISTORY=no
while [ $# -gt 0 ]; do
  [ $# -ge 2 ] || die "$1 needs a value"
  case "$1" in
    --scope) SCOPE=$2 ;; --pc) PC=$2 ;; --tools) TOOLS=$2 ;; --history) HISTORY=$2 ;; --app) APP=$2 ;;
    *) die "unknown option $1" ;;
  esac
  shift 2
done
if [ -n "$APP" ]; then
  case "$APP" in *[!0-9a-f]*) APP=""; die "--app needs 32 hex digits" ;; esac
  [ "${#APP}" = 32 ] || { APP=""; die "--app needs 32 hex digits"; }
fi
case "$SCOPE" in all) ;; pc) case "$PC" in ""|*[!A-Za-z0-9_-]*) die "--scope pc needs --pc NAME" ;; esac ;; *) die "--scope is all or pc" ;; esac
case "$TOOLS$HISTORY" in yesyes|yesno|noyes|nono) ;; *) die "--tools and --history are yes or no" ;; esac
mark hello 1

[ "$(id -u)" = 0 ] || die "please run it with sudo"
ADMIN="${SUDO_USER:-}"; [ -n "$ADMIN" ] && [ "$ADMIN" != root ] || die "please run it with sudo from your admin account"
ADMIN_UID=$(id -u "$ADMIN"); AHOME=$(dscl . -read "/Users/$ADMIN" NFSHomeDirectory | awk '{print $2}')
[ -n "$ADMIN_UID" ] && [ -d "$AHOME" ] || die "The home folder of $ADMIN was not found."
SRC="$(cd "$(dirname "$0")" && pwd)"; cd "$SRC" || die "The installation folder on the Mac cannot be opened."
HOME_TS=/Users/tidysafe; ETC=/usr/local/etc/tidysafe; BIN=/usr/local/bin/tidysafe; RUN=/usr/local/var/tidysafe
LLM_HOME=/usr/local/var/tidysafe-llm; SIGN_DIR=/usr/local/var/tidysafe-signing; ANCHOR=/etc/pf.anchors/tidysafe
TU=tidysafe-tunnel; KEYS=/Users/$TU/.ssh/authorized_keys; SSHD=/etc/ssh/sshd_config.d/tidysafe.conf
AGENT="$AHOME/Library/LaunchAgents/local.tidysafe.ingest.plist"; BREW=/opt/homebrew/bin/brew
as_admin() { sudo -u "$ADMIN" -H "$@"; }
as_ts()    { (cd / && sudo -u tidysafe -H "$@"); }
has_user() { dscl . -read "/Users/$1" UniqueID >/dev/null 2>&1; }
has_group() { dscl . -read "/Groups/$1" PrimaryGroupID >/dev/null 2>&1; }

# --- only one PC ---
if [ "$SCOPE" = pc ]; then
  BEGUN=yes
  step revoke "Take away the access of this PC"
  if [ -f "$BIN" ] && has_user tidysafe; then
    if names=$(as_ts "$BIN" secrets list); then
      if printf '%s\n' "$names" | awk '{print $NF}' | grep -qxF "$PC"; then as_ts "$BIN" secrets remove pc-token "$PC" || bad "The access of $PC to TidySafe on the Mac could not be removed."; fi
    else bad "The list of the PCs on the Mac could not be read, so the access of $PC may still be there."; fi
  fi
  drop_key_line "$KEYS" "$PC" || bad "The key of $PC could not be removed on the Mac."
  # The installer would let this PC in again with what it left for it.
  if [ -f pc-tunnel.pub ] && [ "$(awk '{print $NF}' pc-tunnel.pub)" = "tidysafe-pc@$PC" ]; then rm -f pc-tunnel.pub pc-wants-token api-token; fi
  if key_names "$KEYS" | grep -qxF "$PC"; then bad "The key of $PC is still on the Mac."; fi
  [ $LEFT = yes ] || ok "The Mac does not let $PC in any more"
  if [ $LEFT = yes ]; then mark "done" pc no; else mark "done" pc yes; fi
  exit 0
fi

# --- everything: what is there ---
# The settings in force say where the documents are; a copy stays here until the end, for a second run.
POLICY=""; for f in "$ETC/policy.yaml" "$SRC/policy.yaml"; do if [ -f "$f" ]; then POLICY=$f; break; fi; done
val() { as_admin "$SRC/bin/tidysafe" policy value --policy "$POLICY" "$1"; } # SPEC 17.2, C136
ARCHIVE=""; WORK=""; UPLOAD=""; INBOX=""; REVIEW=""; DUPS=""; ID=""
if [ -n "$POLICY" ]; then
  [ -x bin/tidysafe ] || die "The file bin/tidysafe is missing in the installation folder on the Mac. Start the removal from the PC."
  ARCHIVE=$(val paths.archive_root) && ID=$(val paths.archive_root_id) && INBOX=$(val paths.inbox) && REVIEW=$(val paths.review) &&
    DUPS=$(val paths.duplicates) && UPLOAD=$(val ingest.source) || die "The settings on the Mac cannot be read, so it is not known where your documents are. The details say why."
  for f in "$ARCHIVE" "$INBOX" "$REVIEW" "$DUPS"; do case "$f" in /*/*) ;; *) die "A folder is missing in the settings on the Mac (paths)." ;; esac; done
  WORK=$(dirname "$INBOX")
  # Nothing of the user's may be in a folder that is deleted below.
  for f in "$ARCHIVE" "$UPLOAD"; do case "$f/" in "$HOME_TS"/*|"$ETC"/*|/usr/local/var/tidysafe*|"$AHOME"/tidysafe-install/*|"$AHOME"/tidysafe-test/*) die "The archive or the upload folder is in a folder of TidySafe itself ($f). Move it to another place first." ;; esac; done
elif [ -d "$HOME_TS/state" ]; then
  die "The settings are missing on the Mac, so it is not known where your documents are. Install TidySafe again, then remove it."
fi
DISK_THERE=yes; [ -z "$ARCHIVE" ] || [ -d "$ARCHIVE" ] || DISK_THERE=no
# Documents that are there while the archive is not cannot be moved beside it, and some folders are deleted below.
if [ $DISK_THERE = no ] && [ "$(doc_count "$INBOX" "$REVIEW" "$DUPS")" != 0 ]; then die "The disk with the archive is not connected, and there are documents that are not filed. Connect the disk, then remove TidySafe again. Nothing was removed."; fi
DOCS=0; TO=""
if [ -n "$ARCHIVE" ] && [ $DISK_THERE = yes ]; then
  DOCS=$(doc_count "$INBOX" "$REVIEW" "$DUPS")
  # Beside the archive, on the same volume: moving is a rename. If the archive is a volume of its own, in it.
  P=$(dirname "$ARCHIVE"); [ "$(stat -f %d "$P")" = "$(stat -f %d "$ARCHIVE")" ] || P=$ARCHIVE
  TO=$(free_name "$P/TidySafe – not filed")
fi
OTHERS=$(key_names "$KEYS" | grep -vxF "${PC:-.}" | join)
[ -n "$APP" ] || printf '\nThis will\n'
plan new "TidySafe stops, and its program, its users, its firewall rules and its start entries are removed"
[ "$DOCS" = 0 ] || plan new "Documents that are not filed ($DOCS in inbox, review, duplicates and bin) are moved to $TO"
[ -z "$ARCHIVE" ] || plan new "TidySafe's access rights and hidden entries in $(basename "$ARCHIVE") are removed; the documents stay as they are"
if [ "$HISTORY" = yes ]; then plan new "Journal, rules and settings are saved in a folder in your home folder on the Mac, then removed"
else plan new "Journal, rules and settings are deleted for good: nothing shows any more what TidySafe filed, and when"; fi
plan new "The language model of TidySafe is deleted"
if [ "$TOOLS" = yes ]; then plan new "Ollama, Poppler and Tesseract are removed from Homebrew"; fi
[ $DISK_THERE = yes ] || plan warn "The disk with the archive is not connected. Connect it first: otherwise TidySafe's access rights and documents that are not filed stay on it."
[ -z "$ARCHIVE" ] || plan warn "A backup program that looks at the change time of files may save the documents of the archive once more."
[ -z "$OTHERS" ] || plan warn "These PCs cannot use TidySafe any more either: $OTHERS"
ask confirm 'Remove TidySafe from this Mac? Type yes: '; [ "$ANSWER" = yes ] || die "Nothing was removed."
BEGUN=yes

step stop "Stop TidySafe"
halt() { # domain/label: ends a service and waits until it is gone
  launchctl bootout "$1" 2>/dev/null
  for _ in $(seq 1 60); do launchctl print "$1" >/dev/null 2>&1 || return 0; sleep 1; done
  return 1
}
halt "gui/$ADMIN_UID/local.tidysafe.ingest" && halt system/local.tidysafe.daemon || die "TidySafe does not stop. Restart the Mac, then remove it again. Nothing was removed."
rm -f "$AGENT" /Library/LaunchDaemons/local.tidysafe.daemon.plist
if [ -n "$POLICY" ] && [ "$POLICY" != "$SRC/policy.yaml" ]; then install -o "$ADMIN" -m 0600 "$POLICY" "$SRC/policy.yaml" || die "The settings could not be copied. Nothing was removed."; POLICY="$SRC/policy.yaml"; fi
ok "Stopped"

# Before anything is deleted: what the user keeps. A problem here ends the run.
step documents "Keep your documents"
if [ -n "$TO" ] && [ "$(doc_count "$INBOX" "$REVIEW" "$DUPS")" != 0 ]; then # counted again: one may just have arrived
  keep_docs "$TO" "$INBOX" "$REVIEW" "$DUPS" || die "The documents that are not filed could not be moved to $TO. Nothing was deleted."
  strip_acl tidysafe "$TO"; chown -R -h "$ADMIN:staff" "$TO"; chmod -R u+rwX "$TO"
  [ "$(doc_count "$INBOX" "$REVIEW" "$DUPS")" = 0 ] || die "Not all documents that are not filed could be moved to $TO. Nothing was deleted."
  kept "Documents that TidySafe had not filed ($(doc_count "$TO")): $TO"
fi
if [ "$HISTORY" = yes ] && [ -d "$HOME_TS/state/audit" ]; then
  H=$(free_name "$AHOME/TidySafe history $(date +%Y-%m-%d)")
  (umask 077; mkdir "$H") && cp -R "$HOME_TS/state/audit" "$H/journal" && diff -r "$HOME_TS/state/audit" "$H/journal" >/dev/null || die "The history could not be saved in $H. Nothing was deleted."
  for f in "$HOME_TS/rules/rules.yaml" "$SRC/policy.yaml" "$SRC/anchors.log"; do
    if [ -f "$f" ]; then cp "$f" "$H/" || die "The history could not be saved in $H. Nothing was deleted."; fi
  done
  chown -R "$ADMIN:staff" "$H"; chmod -R u+rwX,go= "$H"
  kept "The history (journal, rules, settings): $H"
fi
ok "Nothing of yours is deleted"

step archive "Take back the access to the archive"
if [ -n "$ARCHIVE" ] && [ $DISK_THERE = yes ]; then
  for d in "$INBOX" "$REVIEW" "$DUPS"; do drop_empty "$d" || bad "This folder could not be removed: $d"; done
  rm -f "$WORK/.DS_Store"; rmdir "$WORK" 2>/dev/null
  if [ -d "$WORK" ]; then kept "There is something in this folder that is not TidySafe's: $WORK"; strip_acl tidysafe "$WORK"; chown "$ADMIN:staff" "$WORK"; chmod u+rwx "$WORK"; fi
  M="$ARCHIVE/.tidysafe-root"
  if [ -f "$M" ] && [ ! -L "$M" ]; then
    if [ "$(tr '[:upper:]' '[:lower:]' <"$M" | tr -d '[:space:]')" = "$(printf '%s' "$ID" | tr '[:upper:]' '[:lower:]')" ]; then chflags nouchg "$M"; rm -f "$M"; fi
    [ ! -e "$M" ] || bad "The hidden file .tidysafe-root in $(basename "$ARCHIVE") could not be removed."
  fi
  if [ -d "$ARCHIVE/.tidysafe-probe" ] && [ ! -L "$ARCHIVE/.tidysafe-probe" ]; then
    rm -f "$ARCHIVE/.tidysafe-probe"/* "$ARCHIVE/.tidysafe-probe"/.[!.]* 2>/dev/null; rmdir "$ARCHIVE/.tidysafe-probe" || bad "The hidden folder .tidysafe-probe in $(basename "$ARCHIVE") could not be removed."
  fi
  # As the installer (own): an external disk as a whole, else the archive.
  DISK=$(df -P "$ARCHIVE" | awk 'NR==2{for(i=6;i<=NF;i++) printf "%s%s",$i,(i<NF?" ":"")}')
  case "$DISK" in /Volumes/*) set -- "$DISK"/* "$DISK"/.[!.]* ;; *) set -- "$ARCHIVE" ;; esac
  n=0
  for d in "$@"; do
    [ -e "$d" ] && [ ! -L "$d" ] || continue
    case "$(basename "$d")" in # folders of macOS itself
      .Trashes|.Spotlight-V100|.fseventsd|.DocumentRevisions-V100|.TemporaryItems|.PKInstallSandboxManager*|.DS_Store) continue ;;
    esac
    strip_acl tidysafe "$d"
    if has_user tidysafe; then find -x "$d" \( -user tidysafe -o -group tidysafe \) -exec chown -h "$ADMIN:staff" {} +; fi
    n=$((n + $(acl_count tidysafe "$d")))
  done
  if [ $n = 0 ]; then ok "No access right is left"; else bad "$n access entries for TidySafe are still in the archive."; fi
elif [ -n "$ARCHIVE" ]; then
  todo "The disk with the archive was not connected. TidySafe's folder $WORK is still on it: look into inbox, review and duplicates for documents before you delete it. Also delete the hidden entries .tidysafe-root and .tidysafe-probe in the archive."
fi
if [ -n "$UPLOAD" ] && [ -d "$UPLOAD" ]; then
  n=$(doc_count "$UPLOAD")
  if drop_empty "$UPLOAD"; then ok "The empty upload folder in iCloud Drive is removed"
  elif [ "$n" != 0 ]; then todo "The folder $(basename "$UPLOAD") in iCloud Drive still has $n files, the originals of what you uploaded. Delete the folder when you do not need them any more."
  else todo "Delete the empty folder $(basename "$UPLOAD") in iCloud Drive."; fi
fi

step llm "Remove the language model"
halt system/local.tidysafe.llm || bad "The language model does not stop. Restart the Mac, then try again."
rm -f /Library/LaunchDaemons/local.tidysafe.llm.plist; rm -rf /usr/local/var/tidysafe-llm "$AHOME/.tidysafe-model"
if [ "$TOOLS" = yes ] && [ -x "$BREW" ]; then
  for p in sh.brew.ollama homebrew.mxcl.ollama; do rm -f "$AHOME/Library/LaunchAgents/$p.plist.tidysafe"; done
  as_admin "$BREW" services stop ollama >/dev/null 2>&1
  for p in ollama tesseract-lang tesseract poppler; do
    as_admin "$BREW" list --formula "$p" >/dev/null 2>&1 || continue
    as_admin "$BREW" uninstall --formula "$p" || todo "Homebrew did not remove $p, probably because another program needs it. The details say why."
  done
  [ ! -d "$AHOME/.ollama" ] || todo "Ollama's folder .ollama in your home folder on the Mac may hold more language models. Delete it when you do not need them."
else
  for p in sh.brew.ollama homebrew.mxcl.ollama; do # the user's own server runs again, if it did before
    f="$AHOME/Library/LaunchAgents/$p.plist"
    if [ -f "$f.tidysafe" ]; then mv "$f.tidysafe" "$f" && launchctl bootstrap "gui/$ADMIN_UID" "$f"; fi
  done
  [ ! -x "$BREW" ] || todo "Ollama, Poppler and Tesseract stay, because other programs may use them. To remove them, enter in Terminal on the Mac: brew uninstall ollama tesseract-lang tesseract poppler"
fi

step system "Remove the program and its users"
# The firewall rules (SPEC App. G): pf itself stays on until the next restart, with Apple's rules only.
halt system/local.tidysafe.pf || bad "The start entry of the firewall rules does not stop."
pfctl -q -a com.apple/tidysafe -F all 2>/dev/null
rm -f /Library/LaunchDaemons/local.tidysafe.pf.plist "$ANCHOR" "$ANCHOR.new" "$SSHD" "$SSHD.new" "$BIN"
# The certificate of this Mac (C96)
security delete-keychain "$SIGN_DIR/signing.keychain-db" 2>/dev/null; rm -rf /usr/local/var/tidysafe-signing
if has_group com.apple.access_ssh && has_user $TU; then dseditgroup -o edit -d $TU -t user com.apple.access_ssh; fi
for u in tidysafe-tunnel tidysafe-llm tidysafe; do
  if has_user $u; then pkill -U "$(id -u $u)" 2>/dev/null; dscl . -delete /Users/$u; fi
  if has_group $u; then dscl . -delete /Groups/$u; fi
done
dscacheutil -flushcache

step files "Delete settings, keys and history"
[ "$(doc_count "$INBOX" "$REVIEW" "$DUPS")" = 0 ] || die "There are still documents that are not filed. Move them to another place, then remove TidySafe again."
rm -rf /Users/tidysafe-tunnel /Users/tidysafe /usr/local/etc/tidysafe /usr/local/var/tidysafe "$AHOME/tidysafe-test"
rm -f "$AHOME/Library/Logs/tidysafe-ingest.err"

step check "Check that nothing is left"
for f in "$HOME_TS" "$ETC" "$BIN" "$RUN" "$LLM_HOME" "$SIGN_DIR" "$ANCHOR" "$SSHD" "/Users/$TU" "$AGENT" "$AHOME/tidysafe-test" "$AHOME/.tidysafe-model" /Library/LaunchDaemons/local.tidysafe.*.plist; do
  if [ -e "$f" ] || [ -L "$f" ]; then bad "This could not be deleted on the Mac: $f"; fi
done
for u in tidysafe-tunnel tidysafe-llm tidysafe; do if has_user $u || has_group $u; then bad "The hidden user or group $u could not be deleted on the Mac."; fi; done
if pfctl -a com.apple/tidysafe -s rules 2>/dev/null | grep -q .; then bad "The firewall rules are still active. They are gone after a restart of the Mac."; fi

[ -z "$OTHERS" ] || todo "TidySafe is still installed on these PCs: $OTHERS. Remove it there too, in Windows under Settings, Apps, Installed apps."
launchctl asuser "$ADMIN_UID" sudo -u "$ADMIN" open "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles" 2>/dev/null
todo "At the Mac's screen, in System Settings, Privacy & Security, Full Disk Access: select tidysafe and remove it with the minus button. macOS lets no program do this. The page is open there if you are logged in."
todo "Remote Login on the Mac stays on. If you used it only for TidySafe, switch it off in System Settings, General, Sharing."
if pmset -g | grep -qE '^ *sleep +0( |$)'; then todo "The Mac does not go to sleep by itself; TidySafe may have set this. To change it, open System Settings, Energy on the Mac."; fi
todo "Backups made until now, for example by Time Machine, still hold TidySafe's settings with your account numbers, and its journal."
if [ $LEFT = no ]; then # the installer's folder has the settings too; it stays while something is left
  ok "Nothing is left"
  if [ "$SRC" = "$AHOME/tidysafe-install" ]; then cd /; rm -rf "$SRC"; [ ! -e "$SRC" ] || bad "The folder tidysafe-install in your home folder on the Mac could not be deleted. It holds your settings."
  else todo "Delete the folder $SRC on the Mac. It holds your settings."; fi
fi
if [ $LEFT = yes ]; then mark "done" all no; else mark "done" all yes; fi
if [ -z "$APP" ]; then
  if [ $LEFT = yes ]; then printf '\nNot everything could be removed, see NOT DONE above. Run it again. No document was deleted.\n'
  else printf '\nTidySafe is removed from this Mac. No document was deleted.\n'; fi
fi
exit 0

#!/bin/bash
# Installs or updates TidySafe on the Mac. Guide: docs/GUIDE-install.md.
#   sudo bash install.sh
# Run it from the folder with policy.yaml, rules.yaml, bin/tidysafe, the .plist files and the pf anchor. All
# paths come from policy.yaml. It can be run again at any time; existing data is kept.
# It does not change, move or rename documents; it only enters the admin user as their owner.
set -eu
HOME_TS="/Users/tidysafe"; ETC="/usr/local/etc/tidysafe"; BIN="/usr/local/bin/tidysafe"
DAEMON="local.tidysafe.daemon"; AGENT="local.tidysafe.ingest"
CERT="TidySafe Local Signing"
LLM_LABEL="local.tidysafe.llm"; LU=tidysafe-llm; LLM_HOME=/usr/local/var/tidysafe-llm # the model server (SPEC App. K)
READ_ACL="group:tidysafe allow list,search,readattr,readextattr,readsecurity"
WRITE_ACL="group:tidysafe allow list,add_file,search,delete,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity"
INHERIT=",file_inherit,directory_inherit"
# Documents belong to the admin user and the group staff, like the user's other files; the daemon
# reads them through this entry (SPEC-mac §22.4.6). New inbox copies inherit it, a moved file keeps it.
INBOX_ACL="group:tidysafe allow list,readattr,readextattr,readsecurity,file_inherit"
FILE_ACL="group:tidysafe allow read,readattr,readextattr,readsecurity"

APP=""; BEGUN=no; ENDED=no
# --- app begin (tested by deploy/mac/install_test.go) ---
# mark TYPE [FIELD...]: one line for the PC app (SPEC-pc 20.3.2, C136); nothing when run by hand.
mark() {
  [ -n "$APP" ] || return 0
  printf '\n@%s' "$APP"
  for mk_f in "$@"; do printf '\t%s' "$(printf '%s' "$mk_f" | LC_ALL=C tr '\000-\037\177' ' ')"; done
  printf '\n'
}
say()  { printf '\n-- %s\n' "$1"; }                                         # a part of a step, raw output only
step() { mark step "$1"; [ -n "$APP" ] || printf '\n== %s\n' "$2"; }       # ID TITLE
ok()   { mark ok "$1";   [ -n "$APP" ] || printf '  ok: %s\n' "$1"; }
warn() { mark warn "$1"; [ -n "$APP" ] || printf '  WARNING: %s\n' "$1"; }
info() { mark info "$1"; [ -n "$APP" ] || printf '  %s\n' "$1"; }
# plan new|same|warn|name TEXT: one line of the overview before the question.
plan() {
  mark plan "$1" "$2"; [ -z "$APP" ] || return 0
  case "$1" in new) printf '  - %s\n' "$2" ;; same) printf '    (as it is) %s\n' "$2" ;; name) printf '    %s\n' "$2" ;; *) printf '  WARNING: %s\n' "$2" ;; esac
}
die()  { ENDED=yes; mark stop "$BEGUN" "$1"; [ -n "$APP" ] || printf '\nSTOPPED: %s\n' "$1" >&2; exit 1; }
# ended CODE: at the end of the script. An error inside a function runs no ERR trap in bash, so without
# this the app would get no reason.
ended() { [ "$1" = 0 ] || [ $ENDED = yes ] || die "An unexpected error; the details show the last command. No document was changed; the installation can be run again."; }
# ask ID PROMPT: one line from the app or the terminal, in ANSWER.
ask() {
  mark ask "$1"; [ -n "$APP" ] || printf '%s' "$2"
  IFS= read -r ANSWER || die "The connection ended before the answer."
}
# --- app end ---
# --- pc begin (tested by deploy/mac/install_test.go) ---
# pc_name: the name of the PC that wants a token (SPEC 6.5), from its request, else from its key.
pc_name() {
  pn=$(head -n 1 pc-wants-token)
  [ -n "$pn" ] || pn=$(sed -nE 's/^[^ ]+ [^ ]+ tidysafe-pc@(.+)$/\1/p' pc-tunnel.pub 2>/dev/null || true)
  pn=$(printf '%s' "$pn" | LC_ALL=C tr -c 'A-Za-z0-9_-' '-' | cut -c 1-32)
  printf '%s' "${pn:-PC}"
}
# --- pc end ---
trap 'die "An unexpected error (line $LINENO). No document was changed; the installation can be run again."' ERR
trap 'ended $?' EXIT

# --settings in-force|new answers the question below for the PC app (SPEC 20.3.1, C113): the settings
# in force, or the ones here (Edit Mac settings… copied them). --app NONCE: the PC app shows what happens.
SETTINGS=""
while [ $# -gt 0 ]; do
  case "$1" in
    --settings) SETTINGS="${2:-}"; shift 2 || die "--settings needs in-force or new" ;;
    --app) APP="${2:-}"; shift 2 || die "--app needs a nonce" ;;
    *) die "unknown option $1 (sudo bash install.sh [--settings in-force|new])" ;;
  esac
done
case "$SETTINGS" in ""|in-force|new) ;; *) die "--settings is in-force or new, not $SETTINGS" ;; esac
if [ -n "$APP" ]; then
  case "$APP" in *[!0-9a-f]*) APP=""; die "--app needs 32 hex digits" ;; esac
  [ "${#APP}" = 32 ] || { APP=""; die "--app needs 32 hex digits"; }
  [ -n "$SETTINGS" ] || die "--app needs --settings"
fi
mark hello 1
PULL_PID=""; GET_PID=""
stopped() { for sp_p in $GET_PID $PULL_PID; do pkill -TERM -P "$sp_p" 2>/dev/null || true; kill "$sp_p" 2>/dev/null || true; done; die "You stopped the installation."; }
trap stopped INT TERM HUP

[ "$(id -u)" = 0 ] || die "please run it with sudo"
ADMIN="${SUDO_USER:-}"; [ -n "$ADMIN" ] && [ "$ADMIN" != root ] || die "please run it with sudo from your admin account"
ADMIN_UID=$(id -u "$ADMIN")
AHOME=$(dscl . -read "/Users/$ADMIN" NFSHomeDirectory | awk '{print $2}')
SRC="$(cd "$(dirname "$0")" && pwd)"; cd "$SRC"
for f in policy.yaml rules.yaml bin/tidysafe tidysafe.plist tidysafe-ingest.plist tidysafe-pf.plist tidysafe-llm.plist tidysafe.anchor; do [ -f "$f" ] || die "The file $f is missing in the installation folder on the Mac. Install again from the PC."; done
as_admin() { sudo -u "$ADMIN" -H "$@"; }
as_ts()    { (cd / && sudo -u tidysafe -H "$@"); }
# --- val begin (tested by deploy/mac/install_test.go) ---
# val KEY [FILE]: one setting, read by the program itself (SPEC 17.2, C136); a list has one entry per line.
val() { as_admin "$SRC/bin/tidysafe" policy value --policy "${2:-$SRC/policy.yaml}" "$1"; }
# expect KEY VALUE: a value this script entered into policy.yaml really counts there.
expect() { [ "$(val "$1")" = "$2" ] || die "$1 could not be entered in the settings. Write this line as in the example, then install again."; }
# --- val end ---
BREW=/opt/homebrew/bin/brew; OLLAMA=/opt/homebrew/bin/ollama
SIGN_DIR=/usr/local/var/tidysafe-signing; KC="$SIGN_DIR/signing.keychain-db"; KC_PASS="$SIGN_DIR/keychain-password"
PF_LABEL=local.tidysafe.pf; PF_ANCHOR=/etc/pf.anchors/tidysafe
# bootout returns before the old version has ended (it finishes its current step, up to 30 s);
# starting the new one before that fails with "Bootstrap failed: 5".
stop_service() { # domain/label
  launchctl bootout "$1" 2>/dev/null || true
  for _ in $(seq 1 60); do launchctl print "$1" >/dev/null 2>&1 || return 0; sleep 1; done
  die "The running version does not stop ($1). Restart the Mac, then install again."
}
start_service() { # domain, plist
  for _ in 1 2 3 4 5; do if launchctl bootstrap "$1" "$2"; then return 0; fi; echo "  macOS is not ready yet, trying again"; sleep 3; done
  return 1
}

# --- key-line begin (tested by deploy/mac/install_test.go) ---
# put_key_line FILE OPTIONS KEY: one line per PC in the tunnel user's authorized_keys (SPEC 20.2
# step 4, C87). A line with the same key, or with the same comment (tidysafe-pc@<COMPUTERNAME>:
# the same PC with a new key), is replaced; the lines of other PCs are kept. The file keeps its
# owner and mode, because it is rewritten in place.
put_key_line() {
  pkl_body=$(printf '%s\n' "$3" | awk '{print $2}')
  pkl_comment=$(printf '%s\n' "$3" | awk '{print $3}')
  pkl_tmp=$(mktemp)
  awk -v b="$pkl_body" -v c="$pkl_comment" '!($3 == b || (c != "" && $4 == c))' "$1" >"$pkl_tmp"
  printf '%s %s\n' "$2" "$3" >>"$pkl_tmp"
  cat "$pkl_tmp" >"$1"
  rm -f "$pkl_tmp"
}
# --- key-line end ---

# --- fill begin (tested by deploy/mac/install_test.go) ---
# fill_settings FILE UID HOME ID: the values of policy.yaml that the Mac knows, where the file still
# holds the example (C96): the archive ID, the admin user's number, and ADMIN in the iCloud path.
# A value somebody entered is never changed. Prints what it filled; rewrites the file in place.
fill_settings() {
  fs_tmp=$(mktemp)
  awk -v uid="$2" -v home="$3" -v id="$4" '
    /^ +archive_root_id: *"00000000-0000-4000-8000-000000000000"/ { sub(/"00000000-0000-4000-8000-000000000000"/, "\"" id "\""); print "archive_root_id" > "/dev/stderr" }
    /^ +allowed_uids: *\[501\]/ && uid != "501" { sub(/\[501\]/, "[" uid "]"); print "allowed_uids" > "/dev/stderr" }
    index($0, "/Users/ADMIN/") { gsub(/\/Users\/ADMIN\//, home "/"); print "ingest.source" > "/dev/stderr" }
    { print }' "$1" 2>"$fs_tmp.what" >"$fs_tmp"
  cat "$fs_tmp" >"$1"
  sort -u "$fs_tmp.what" | sed 's/^/  filled in: /'
  rm -f "$fs_tmp" "$fs_tmp.what"
}
# --- fill end ---

# --- disk-top begin (tested by deploy/mac/install_test.go) ---
# macOS gives the top folder of an external disk to root. As long as the disk ignores ownership, that
# means nothing; afterwards you could not create a folder there any more, also not from the PC (C200).
# Only the folder itself changes, nothing in it.
disk_top_right() { [ "$(stat -f %u "$1")" = "$ADMIN_UID" ]; }
own_disk_top() { disk_top_right "$1" || chown "$ADMIN:staff" "$1"; }
# --- disk-top end ---

# --- retired begin (tested by deploy/mac/install_test.go) ---
# drop_retired FILE: takes the settings the program no longer has out of policy.yaml, because it refuses
# a setting it does not know: username, ssh_host and api below ui (C150), scan_interval and stable_after
# below ingest (C230; those below runtime count for uploads too). Prints what it took out; rewrites the
# file in place. Can go once no installation is older than C230.
drop_retired() {
  dr_tmp=$(mktemp)
  awk '
    /^[^ #]/ { sec = $0; sub(/:.*/, "", sec); drop = 0; depth = 0; old = ""
      if (sec == "ui") old = "^ +(username|ssh_host|api):"
      if (sec == "ingest") old = "^ +(scan_interval|stable_after):" }
    old != "" && /^ +[^ #]/ {
      match($0, /^ +/); if (!depth) depth = RLENGTH
      if (RLENGTH <= depth) { drop = ($0 ~ old); if (drop) { split($1, k, ":"); print sec "." k[1] > "/dev/stderr" } }
    }
    !drop || /^ *(#.*)?$/ { print }' "$1" 2>"$dr_tmp.what" >"$dr_tmp"
  cat "$dr_tmp" >"$1"; cat "$dr_tmp.what"
  rm -f "$dr_tmp" "$dr_tmp.what"
}
# --- retired end ---

# --- llm begin (tested by deploy/mac/install_test.go) ---
# manifests_of MODEL: where Ollama keeps the list of files of a model, below its models folder. Newer
# versions have a second index, manifests-v2, whose entries are links into blobs/, and find the model
# only through it.
manifests_of() {
  mo_tag=latest; mo_name=$1
  case "$1" in *:*) mo_tag=${1##*:}; mo_name=${1%:*} ;; esac
  case "$mo_name" in */*/*) ;; */*) mo_name="registry.ollama.ai/$mo_name" ;; *) mo_name="registry.ollama.ai/library/$mo_name" ;; esac
  case "$mo_name" in
    registry.ollama.ai/*) echo "manifests-v2/ollama.com/${mo_name#*/}/$mo_tag" ;;
    *) echo "manifests-v2/$mo_name/$mo_tag" ;;
  esac
  echo "manifests/$mo_name/$mo_tag"
}
# has_model DIR MODEL [FROM]: the models folder DIR has the model, in every index in which FROM has it.
has_model() {
  hm_rc=1
  for hm_m in $(manifests_of "$2"); do
    if [ -f "$1/$hm_m" ]; then hm_rc=0; elif [ -n "${3:-}" ] && [ -f "$3/$hm_m" ]; then return 1; fi
  done
  return $hm_rc
}
# copy_model FROM TO MODEL: copies one model between two models folders and checks each file against its
# name, which is its hash. The indexes come last, so an interrupted copy does not count as a model.
copy_model() {
  has_model "$1" "$3" || return 1
  mkdir -p "$2/blobs" || return 1
  for cm_m in $(manifests_of "$3"); do
    [ -f "$1/$cm_m" ] || continue
    readlink "$1/$cm_m" || true # the list itself is a blob then
    cat "$1/$cm_m" || return 1; echo
  done >"$2/.index"
  # An index may name further lists (one for each variant of the model): their files belong to it too.
  grep -oE 'sha256[:-][0-9a-f]{64}' "$2/.index" | cut -c8- | sort -u | while read -r cm_h; do
    cm_f="$1/blobs/sha256-$cm_h"
    if [ -f "$cm_f" ] && [ "$(wc -c <"$cm_f")" -lt 4000000 ] && [ "$(head -c 16 "$cm_f" | tr -d '\0')" = '{"schemaVersion"' ]; then cat "$cm_f"; echo; fi
  done >"$2/.more"
  cat "$2/.index" "$2/.more" | grep -oE 'sha256[:-][0-9a-f]{64}' | cut -c8- | sort -u >"$2/.files"
  while read -r cm_h; do
    [ -f "$1/blobs/sha256-$cm_h" ] || continue # a variant that was never downloaded
    [ -f "$2/blobs/sha256-$cm_h" ] && continue
    # -c: a clone on the same disk needs no space; where that is not possible, an ordinary copy
    cp -c "$1/blobs/sha256-$cm_h" "$2/blobs/.new" 2>/dev/null || cp "$1/blobs/sha256-$cm_h" "$2/blobs/.new" || return 1
    [ "$(shasum -a 256 <"$2/blobs/.new" | cut -c1-64)" = "$cm_h" ] || { rm -f "$2/blobs/.new"; echo "  damaged file of the model: $cm_h"; return 1; }
    mv "$2/blobs/.new" "$2/blobs/sha256-$cm_h" || return 1
  done <"$2/.files"
  rm -f "$2/.files" "$2/.index" "$2/.more"
  for cm_m in $(manifests_of "$3"); do
    [ -f "$1/$cm_m" ] || continue
    mkdir -p "$2/$(dirname "$cm_m")" && cp -P "$1/$cm_m" "$2/$cm_m" && [ -f "$2/$cm_m" ] || return 1
  done
}
# digest_from MODEL: the digest of a model in the answer of /api/tags on stdin.
digest_from() {
  case "$1" in *:*) df_name=$1 ;; *) df_name=$1:latest ;; esac
  tr '{' '\n' | grep -F "\"name\":\"$df_name\"" | sed -nE 's/.*"digest":"(sha256:)?([0-9a-f]{64})".*/\2/p' | head -1
}
# set_digest FILE DIGEST OLDMODEL OLDDIGEST MODEL NOWDIGEST: pins MODEL in policy.yaml (C119) if no digest is
# there, or still the one that belonged to another model.
set_digest() {
  SD_SET=no
  if [ -n "$6" ] && { [ "$6" != "$4" ] || [ "$5" = "$3" ]; }; then return 0; fi
  [ "$6" != "$2" ] || return 0
  SD_SET=yes; sd_tmp=$(mktemp); sed -E "s/^( +model_digest: *)(\"[^\"]*\"|[^ #]*)/\1\"$2\"/" "$1" >"$sd_tmp"; cat "$sd_tmp" >"$1"; rm -f "$sd_tmp"
}
# version_ok HAVE NEED: 0.40.21 is not older than 0.40.3.
version_ok() { [ "$(printf '%s\n%s\n' "$1" "$2" | sort -t. -k1,1n -k2,2n -k3,3n | head -1)" = "$2" ]; }
# --- llm end ---

# --- settings ---
# The installed files are the ones in force and may have been edited. If the ones here differ, the
# user decides; the one not used is kept as *.other.
same_or_ask() { # file here, installed file, policy|rules
  [ -f "$2" ] || return 0
  if cmp -s "$1" "$2"; then return 0; fi
  echo; echo "$1 here differs from the one in force ($2)."
  case "$SETTINGS:$3" in
    new:policy) a=here ;;
    new:*|in-force:*) a="" ;; # rules.yaml: the rules in force, which rules made in the window change (C107)
    *) ask settings 'Use the one in force (Enter), or the one here (type here)? '; a=$ANSWER ;;
  esac
  if [ "$a" = here ]; then echo "  using the one here"; return 0; fi
  install -o "$ADMIN" -m 0600 "$1" "$1.other"; install -o "$ADMIN" -m 0600 "$2" "$1"; echo "  using the one in force"
}
if [ ! -f "$ETC/policy.yaml" ]; then # first installation: what the Mac knows (C96)
  A=$(val paths.archive_root); NEW_ID=""
  if [ -n "$A" ] && [ -f "$A/.tidysafe-root" ]; then NEW_ID=$(tr -d '[:space:]' <"$A/.tidysafe-root"); fi
  [ -n "$NEW_ID" ] || NEW_ID=$(uuidgen)
  fill_settings policy.yaml "$ADMIN_UID" "$AHOME" "$NEW_ID"
fi
same_or_ask policy.yaml "$ETC/policy.yaml" policy; same_or_ask rules.yaml "$HOME_TS/rules/rules.yaml" rules
CHANGED=no; if [ -f "$ETC/policy.yaml" ] && ! cmp -s policy.yaml "$ETC/policy.yaml"; then CHANGED=yes; fi
RETIRED=$(drop_retired policy.yaml)

# A PC was set up (the PC app tidysafe-pc.exe, SPEC 20.3): its key is here, and pc-wants-token if
# it needs a token.
PC_KEY=""
if [ -f pc-tunnel.pub ]; then
  PC_KEY=$(cat pc-tunnel.pub)
  printf '%s\n' "$PC_KEY" | grep -qE '^ssh-ed25519 [A-Za-z0-9+/=]+( [A-Za-z0-9@._-]+)?$' || die "The key of this PC is damaged. Run setup on the PC again."
fi

as_admin bin/tidysafe rules check --policy "$SRC/policy.yaml" "$SRC/rules.yaml" || die "The settings or rules are not valid; the details say where."
ARCHIVE=$(val paths.archive_root); ID=$(val paths.archive_root_id); INBOX=$(val paths.inbox); REVIEW=$(val paths.review); DUPS=$(val paths.duplicates)
UPLOAD=$(val ingest.source); SOCKET=$(val control.socket); RUN=$(dirname "$SOCKET"); WORK=$(dirname "$INBOX"); MODE=$(val runtime.mode)
FOLDERS=(); while IFS= read -r f; do FOLDERS+=("$f"); done < <(val paths.archive_folders)
for v in "$ARCHIVE" "$ID" "$INBOX" "$REVIEW" "$DUPS" "$UPLOAD" "$SOCKET"; do [ -n "$v" ] || die "A folder is missing in the settings (paths, ingest.source or control.socket)."; done
[ "${#FOLDERS[@]}" -gt 0 ] || die "The settings do not say which folders of the archive TidySafe may use (paths.archive_folders)."
[ "$ID" != "00000000-0000-4000-8000-000000000000" ] || die "The ID of the archive in the settings is still the one of the example (paths.archive_root_id)."
[ "$(dirname "$REVIEW")" = "$WORK" ] && [ "$(dirname "$DUPS")" = "$WORK" ] || die "In the settings, inbox, review and duplicates must be in the same folder (paths)."
[ "$(val paths.state_dir)" = "$HOME_TS/state" ] && [ "$(val paths.rules_repo)" = "$HOME_TS/rules" ] || die "In the settings, state_dir and rules_repo must be in $HOME_TS (paths)."
[ "$(val control.allowed_uids)" = "$ADMIN_UID" ] || die "In the settings, control.allowed_uids must be [$ADMIN_UID], the number of your user."

# --- what has to be there before (GUIDE-install.md, part A) ---
[ -d "$ARCHIVE" ] || die "The archive folder $ARCHIVE is missing. Is the disk connected?"
for d in "${FOLDERS[@]}"; do [ -d "$ARCHIVE/$d" ] && [ ! -L "$ARCHIVE/$d" ] || die "The folder $ARCHIVE/$d is missing. Create it, or take it out of the settings (paths.archive_folders)."; done
DISK=$(df -P "$ARCHIVE" | awk 'NR==2{for(i=6;i<=NF;i++) printf "%s%s",$i,(i<NF?" ":"")}')
# What the installer sets up itself (C96); each is listed before the "yes".
OWNERS=on; diskutil info "$DISK" | grep -qE 'Owners: +Enabled' || OWNERS=off
MAKE_UPLOAD=no
if [ ! -d "$UPLOAD" ]; then
  [ -d "$(dirname "$UPLOAD")" ] || die "iCloud Drive is off on the Mac, or the upload folder in the settings is wrong (ingest.source): $(dirname "$UPLOAD") is missing."
  MAKE_UPLOAD=yes
fi
[ -x "$BREW" ] || die "Homebrew is missing on the Mac. Install it (brew.sh shows how), then install again."
PKGS=(); for p in poppler tesseract tesseract-lang ollama; do as_admin "$BREW" list --formula "$p" >/dev/null 2>&1 || PKGS+=("$p"); done
MODEL=$(val classification.llm.model)
ollama_up() { curl -s -m 3 -o /dev/null http://127.0.0.1:11434/api/version; }
PROVIDER=$(val classification.llm.provider)
[ "$PROVIDER" = ollama ] || die "The installer sets up Ollama for the language model, but the settings name $PROVIDER (classification.llm.provider)."
OLLAMA_MIN=0.40.21 # the oldest version this was tested with
OLD_MODELS="$AHOME/.ollama/models"
OLD_MODEL=""; OLD_DIGEST=""
if [ -f "$ETC/policy.yaml" ]; then
  OLD_MODEL=$(val classification.llm.model "$ETC/policy.yaml" || true); OLD_DIGEST=$(val classification.llm.model_digest "$ETC/policy.yaml" || true)
fi
PULL=yes; if has_model "$LLM_HOME/models" "$MODEL" || has_model "$OLD_MODELS" "$MODEL"; then PULL=no; fi
ENERGY=no # desktop Macs only (they have autorestart): no sleep, start after a power failure (A1)
if pmset -g | grep -qE '^ *autorestart '; then
  pmset -g | grep -qE '^ *sleep +0( |$)' && pmset -g | grep -qE '^ *autorestart +1( |$)' || ENERGY=yes
fi
case "$MODE" in
  dry_run)    ACCESS=read;  WHAT="Nothing is filed; TidySafe only shows what it would do" ;;
  supervised) ACCESS=write; WHAT="Nothing is filed without your approval" ;;
  live)       ACCESS=write; WHAT="Clear documents are filed without asking; the others wait for you" ;;
  *) die "$MODE is not a mode. Possible: dry_run, supervised, live (runtime.mode)." ;;
esac
case "$DISK" in /Volumes/*) OWN="$DISK" ;; *) OWN="$ARCHIVE" ;; esac   # an external disk as a whole

# The overview (SPEC-pc 20.3.1, C136): each line is compared with the Mac as it is; "new" is only what
# is missing or different.
[ -n "$APP" ] || printf '\nThis will\n'
plan_if() { if "$1"; then plan same "$3"; else plan new "$2"; fi; } # CHECK NEW SAME
has_user() { dscl . -read "/Users/$1" UniqueID >/dev/null 2>&1; }
mode_name() { case "$1" in dry_run) echo "dry run" ;; *) echo "$1" ;; esac; }
INSTALLED=""; if [ -x "$BIN" ]; then INSTALLED=$("$BIN" version 2>/dev/null || true); fi
if [ -z "$INSTALLED" ]; then plan new "TidySafe is installed and runs in the background"
elif [ "$INSTALLED" = "$(as_admin bin/tidysafe version 2>/dev/null || true)" ]; then plan same "TidySafe has the version of this installer"
else plan new "TidySafe is replaced by the version of this installer"; fi
OLD_MODE=""; if [ -f "$ETC/policy.yaml" ]; then OLD_MODE=$(val runtime.mode "$ETC/policy.yaml" || true); fi
if [ -z "$OLD_MODE" ]; then plan new "Mode: $(mode_name "$MODE"). $WHAT"
elif [ "$OLD_MODE" = "$MODE" ]; then plan same "Mode: $(mode_name "$MODE"). $WHAT"
else plan new "Mode: $(mode_name "$OLD_MODE") → $(mode_name "$MODE"). $WHAT"; fi
if [ $CHANGED = yes ]; then plan new "Your changed settings are in force"; fi
[ -z "$RETIRED" ] || plan new "Settings TidySafe no longer has are taken out: $(echo $RETIRED)"
[ ! -f pc-wants-token ] || plan new "This PC gets an access of its own for its window and notifications"
user_there() { has_user tidysafe && dseditgroup -o checkmember -m "$ADMIN" tidysafe >/dev/null 2>&1; }
plan_if user_there "TidySafe gets a hidden user of its own, and you may read its folders" "TidySafe has a hidden user of its own"
folders_there() { [ -d "$HOME_TS/state" ] && [ -d "$RUN" ] && [ -d "$INBOX" ] && [ -d "$REVIEW" ] && [ -d "$DUPS" ]; }
plan_if folders_there "Folders for incoming documents are created in $WORK" "The folders for incoming documents are there"
owned() { [ $OWNERS = on ] && { [ "$OWN" != "$DISK" ] || disk_top_right "$DISK"; } && [ -z "$(find -x "$ARCHIVE" -maxdepth 2 ! -name '.tidysafe-*' \( ! -user "$ADMIN" -o ! -group staff \) -print 2>/dev/null | head -1)" ]; }
[ $OWNERS = on ] || plan new "macOS respects the owners of files on $DISK"
plan_if owned "You are entered as the owner of the files on $OWN; content, names and dates stay as they are" "Your files belong to you; single new ones are corrected"
acl_is() { # FOLDER: the entry for the user tidysafe that the mode needs
  case "$ACCESS:$(ls -led "$ARCHIVE/$1" 2>/dev/null | grep 'group:tidysafe' || true)" in
    write:*add_file*) return 0 ;; read:*add_file*) return 1 ;; read:*group:tidysafe*) return 0 ;; esac; return 1
}
access_there() { for af_d in "${FOLDERS[@]}"; do acl_is "$af_d" || return 1; done; }
ACCESS_TEXT="$ACCESS access to ${#FOLDERS[@]} folders in $(basename "$ARCHIVE")"
plan_if access_there "TidySafe gets $ACCESS_TEXT" "TidySafe has $ACCESS_TEXT"
marker_there() { [ -f "$ARCHIVE/.tidysafe-root" ] && [ -d "$ARCHIVE/.tidysafe-probe" ]; }
plan_if marker_there "Two small hidden entries are put into $(basename "$ARCHIVE"), by which TidySafe recognizes it" "The hidden entries in $(basename "$ARCHIVE") are there"
agent_there() { [ -f "$AHOME/Library/LaunchAgents/$AGENT.plist" ] && [ $MAKE_UPLOAD = no ]; }
plan_if agent_there "Files you put into $(basename "$UPLOAD") in iCloud Drive come into TidySafe's inbox" "The upload folder in iCloud Drive is connected"
cert_there() { [ -f "$KC" ] && [ -f "$KC_PASS" ]; }
plan_if cert_there "A certificate for this Mac is created, with which the program is signed" "The program is signed with the certificate of this Mac"
pf_there() { [ -f "/Library/LaunchDaemons/$PF_LABEL.plist" ] && [ -f "$PF_ANCHOR" ]; }
plan_if pf_there "The firewall lets TidySafe talk to the language model and to your PC only" "The firewall rules are there"
[ ${#PKGS[@]} = 0 ] || plan new "Programs for reading documents are installed with Homebrew: ${PKGS[*]}"
if [ $PULL = yes ]; then plan new "The language model $MODEL is downloaded (about 8 GB, once)"
elif has_model "$LLM_HOME/models" "$MODEL"; then plan same "The language model $MODEL is there"
else plan new "The language model $MODEL is copied"; fi
llm_there() { has_user "$LU" && [ -f "/Library/LaunchDaemons/$LLM_LABEL.plist" ]; }
plan_if llm_there "The language model runs as a hidden user of its own, without documents and network" "The language model runs as a hidden user of its own"
if [ -n "$PC_KEY" ]; then
  pc_there() { grep -qF "$(printf '%s' "$PC_KEY" | awk '{print $2}')" /Users/tidysafe-tunnel/.ssh/authorized_keys 2>/dev/null; }
  plan_if pc_there "This PC may open TidySafe on the Mac: no login, no commands, no files" "This PC may open TidySafe"
fi
[ $ENERGY = no ] || plan new "The Mac does not sleep and starts again after a power failure"
[ -n "$APP" ] || printf '  Names in your settings:\n'
val accounts | while IFS= read -r n; do plan name "Account: $n"; done
val clients | while IFS= read -r n; do plan name "Client number: $n"; done
ask confirm 'Continue? Type yes: '; [ "$ANSWER" = yes ] || die "The installation was not started."
BEGUN=yes

step prepare "Prepare the Mac"
if [ ${#PKGS[@]} != 0 ]; then as_admin "$BREW" install "${PKGS[@]}" || die "Homebrew could not install ${PKGS[*]}; the details say why."; fi
for t in pdfinfo pdftotext pdftoppm tesseract; do [ -x "$(val "paths.tools.$t")" ] || die "The program $t is not where the settings say (paths.tools)."; done
if ! version_ok "$(as_admin "$OLLAMA" --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | tail -1)" "$OLLAMA_MIN"; then
  as_admin "$BREW" upgrade ollama || true
  version_ok "$(as_admin "$OLLAMA" --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | tail -1)" "$OLLAMA_MIN" || die "Ollama on the Mac is older than $OLLAMA_MIN and could not be updated; the details say why."
fi
if [ $PULL = yes ]; then # with a server of the admin user that runs only for this
  echo "downloading $MODEL"; PULL_DIR="$AHOME/.tidysafe-model"; as_admin mkdir -p "$PULL_DIR"
  pull_env() { as_admin env OLLAMA_HOST=127.0.0.1:11435 OLLAMA_MODELS="$PULL_DIR" "$@"; }
  pull_env "$OLLAMA" serve >/dev/null 2>&1 & PULL_PID=$!
  for _ in $(seq 1 30); do curl -s -m 2 -o /dev/null http://127.0.0.1:11435/api/version && break; sleep 1; done
  pull_env "$OLLAMA" pull "$MODEL" & GET_PID=$!
  while kill -0 "$GET_PID" 2>/dev/null; do
    sleep 5; info "$(du -sk "$PULL_DIR" 2>/dev/null | awk '{printf "%.1f GB downloaded", $1/1048576}')"
  done
  pulled=yes; wait "$GET_PID" || pulled=no
  GET_PID=""
  pkill -TERM -P "$PULL_PID" 2>/dev/null || true; kill "$PULL_PID" 2>/dev/null || true; wait "$PULL_PID" 2>/dev/null || true
  PULL_PID=""
  [ $pulled = yes ] || die "The language model $MODEL could not be downloaded. Install again; the download continues where it stopped."
  OLD_MODELS="$PULL_DIR"
fi
ok "Reading tools, Ollama and $MODEL"
if [ $OWNERS = off ]; then diskutil enableOwnership "$DISK" >/dev/null || die "macOS could not switch on file ownership for $DISK."; ok "File ownership on for $DISK"; fi
diskutil info "$DISK" | grep -qE 'Owners: +Enabled' || die "The disk $DISK still ignores the owners of files. Switch it on in the Finder: Get Info of the disk, at the bottom."
if [ $MAKE_UPLOAD = yes ]; then as_admin mkdir "$UPLOAD"; ok "Folder $(basename "$UPLOAD") in iCloud Drive"; fi
if [ $ENERGY = yes ]; then pmset -a sleep 0 autorestart 1; ok "No sleep, start after a power failure"; fi

dir() { # path owner:group mode
  [ ! -L "$1" ] || die "$1 is a link to another place. Remove it, then install again."
  mkdir -p "$1"; chown "$2" "$1"; chmod "$3" "$1"
}

step program "Install TidySafe"
say "Signature"
# macOS ties the disk permission to the signature. Signed with a certificate of its own, every
# version is the same program for macOS (the signature requires the identifier and this
# certificate); without it, the permission is asked for after each update. The certificate is made
# here and kept in a keychain only root can open (C96): codesign needs no trust in it, so nothing
# has to be done at the screen. Its folder is in the Time Machine backup.
kc_open() { security unlock-keychain -p "$(cat "$KC_PASS")" "$KC" 2>/dev/null; }
has_cert() { security find-identity -p codesigning "$KC" 2>/dev/null | grep -qF "\"$CERT\""; }
make_cert() (
  set -e; umask 077
  security delete-keychain "$KC" 2>/dev/null || true
  T=$(mktemp -d "$SIGN_DIR/new.XXXXXX"); trap 'rm -rf "$T"' EXIT
  openssl rand -hex 24 >"$KC_PASS"; P12=$(openssl rand -hex 16)
  printf '[req]\ndistinguished_name=dn\nx509_extensions=ext\nprompt=no\n[dn]\nCN=%s\n[ext]\nbasicConstraints=critical,CA:false\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=critical,codeSigning\n' "$CERT" >"$T/c.cnf"
  openssl req -x509 -newkey rsa:2048 -nodes -keyout "$T/k.pem" -out "$T/c.pem" -days 7300 -config "$T/c.cnf" 2>/dev/null
  openssl pkcs12 -export -inkey "$T/k.pem" -in "$T/c.pem" -out "$T/id.p12" -passout "pass:$P12" -name "$CERT"
  security create-keychain -p "$(cat "$KC_PASS")" "$KC"
  security set-keychain-settings "$KC" # no automatic locking
  kc_open
  security import "$T/id.p12" -k "$KC" -P "$P12" -T /usr/bin/codesign >/dev/null
  security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$(cat "$KC_PASS")" "$KC" >/dev/null
)
rm -f bin/tidysafe.signed; PROGRAM="bin/tidysafe"; SIGNED=no
dir "$SIGN_DIR" root:wheel 0700
if [ -f "$KC" ] && [ -f "$KC_PASS" ] && kc_open && has_cert; then echo "certificate: kept"
elif make_cert && kc_open && has_cert; then echo "certificate: created (it stays the same for every update)"
fi
if has_cert; then
  install -o root -m 0700 bin/tidysafe bin/tidysafe.signed
  codesign --force --sign "$CERT" --keychain "$KC" --identifier local.tidysafe --timestamp=none bin/tidysafe.signed 2>/dev/null || true
  if codesign --verify --strict bin/tidysafe.signed 2>/dev/null && codesign -d -r- bin/tidysafe.signed 2>&1 | grep -q 'identifier "local.tidysafe" and certificate leaf'; then
    PROGRAM="bin/tidysafe.signed"; SIGNED=yes; echo "signed with \"$CERT\""
  fi
fi
[ $SIGNED = yes ] || warn "The program could not be signed. TidySafe works without it, but macOS asks for the access to the disk after each update."

say "User and group"
free_id() { for i in $(seq 450 499); do
  dscl . -list /Users UniqueID | awk '{print $2}' | grep -qx "$i" && continue
  dscl . -list /Groups PrimaryGroupID | awk '{print $2}' | grep -qx "$i" && continue
  echo "$i"; return; done; echo "no free user number" >&2; return 1; }
if ! dscl . -read /Groups/tidysafe PrimaryGroupID >/dev/null 2>&1; then
  i=$(free_id); dscl . -create /Groups/tidysafe; dscl . -create /Groups/tidysafe PrimaryGroupID "$i"
  dscl . -create /Groups/tidysafe RealName TidySafe; dscl . -create /Groups/tidysafe Password '*'
fi
GID_TS=$(dscl . -read /Groups/tidysafe PrimaryGroupID | awk '{print $2}')
if ! dscl . -read /Users/tidysafe UniqueID >/dev/null 2>&1; then
  i=$GID_TS; if dscl . -list /Users UniqueID | awk '{print $2}' | grep -qx "$i"; then i=$(free_id); fi
  dscl . -create /Users/tidysafe
  dscl . -create /Users/tidysafe UserShell /usr/bin/false; dscl . -create /Users/tidysafe RealName TidySafe
  dscl . -create /Users/tidysafe UniqueID "$i"; dscl . -create /Users/tidysafe PrimaryGroupID "$GID_TS"
  dscl . -create /Users/tidysafe NFSHomeDirectory "$HOME_TS"; dscl . -create /Users/tidysafe Password '*'
  dscl . -create /Users/tidysafe IsHidden 1
fi
dseditgroup -o edit -a tidysafe -t user tidysafe; dseditgroup -o edit -a "$ADMIN" -t user tidysafe
dscacheutil -flushcache; sleep 1
id tidysafe
dseditgroup -o checkmember -m "$ADMIN" tidysafe
# The model server (SPEC App. K): in no other group, so it can open nothing of the admin user or TidySafe.
if ! dscl . -read "/Groups/$LU" PrimaryGroupID >/dev/null 2>&1; then
  i=$(free_id); dscl . -create "/Groups/$LU"; dscl . -create "/Groups/$LU" PrimaryGroupID "$i"
  dscl . -create "/Groups/$LU" RealName "TidySafe model server"; dscl . -create "/Groups/$LU" Password '*'
fi
LG=$(dscl . -read "/Groups/$LU" PrimaryGroupID | awk '{print $2}')
if ! dscl . -read "/Users/$LU" UniqueID >/dev/null 2>&1; then
  i=$LG; if dscl . -list /Users UniqueID | awk '{print $2}' | grep -qx "$i"; then i=$(free_id); fi
  dscl . -create "/Users/$LU"; dscl . -create "/Users/$LU" UserShell /usr/bin/false
  dscl . -create "/Users/$LU" RealName "TidySafe model server"
  dscl . -create "/Users/$LU" UniqueID "$i"; dscl . -create "/Users/$LU" PrimaryGroupID "$LG"
  dscl . -create "/Users/$LU" NFSHomeDirectory "$LLM_HOME/home"; dscl . -create "/Users/$LU" Password '*'
  dscl . -create "/Users/$LU" IsHidden 1
fi
dscacheutil -flushcache; sleep 1; id "$LU"

say "Program and folders"
stop_service "system/$DAEMON"; stop_service "gui/$ADMIN_UID/$AGENT"
for d in /usr/local/bin /usr/local/etc /usr/local/var; do [ -d "$d" ] || dir "$d" root:wheel 0755; done
install -o root -g wheel -m 0755 "$PROGRAM" "$BIN"; rm -f bin/tidysafe.signed; "$BIN" version
dir "$ETC" "$ADMIN:tidysafe" 0750
if [ -f "$ETC/policy.yaml" ] && ! cmp -s policy.yaml "$ETC/policy.yaml"; then cp -p "$ETC/policy.yaml" "$ETC/policy.yaml.$(date +%Y%m%d-%H%M%S)"; fi
install -o "$ADMIN" -g tidysafe -m 0640 policy.yaml "$ETC/policy.yaml"
dir "$RUN" tidysafe:tidysafe 0750
dir "$HOME_TS" tidysafe:tidysafe 0750; dir "$HOME_TS/rules" tidysafe:tidysafe 0750
dir "$HOME_TS/state" tidysafe:tidysafe 0700; dir "$HOME_TS/state/log" tidysafe:tidysafe 0700
dir "$WORK" tidysafe:tidysafe 0750; dir "$INBOX" tidysafe:tidysafe 0770
dir "$REVIEW" tidysafe:tidysafe 0750; dir "$DUPS" tidysafe:tidysafe 0750

say "Language model"
# The server can read the model and not change it: /api/pull, /api/create and /api/delete fail.
dir "$LLM_HOME" "root:$LU" 0750; dir "$LLM_HOME/models" "root:$LU" 0750
dir "$LLM_HOME/home" "$LU:$LU" 0700; dir "$LLM_HOME/log" "$LU:$LU" 0700
if has_model "$LLM_HOME/models" "$MODEL" "$OLD_MODELS"; then echo "  $MODEL is there"
else
  echo "  copying $MODEL and checking its files (about a minute)"
  copy_model "$OLD_MODELS" "$LLM_HOME/models" "$MODEL" || die "The language model could not be copied; the details say why. Is there enough space on the Mac?"
fi
chown -R "root:$LU" "$LLM_HOME/models"; find "$LLM_HOME/models" -type d -exec chmod 0750 {} +; find "$LLM_HOME/models" -type f -exec chmod 0640 {} +
[ $PULL = no ] || rm -rf "$AHOME/.tidysafe-model"

say "Rules (local git repository, no remote)"
R="$HOME_TS/rules/rules.yaml"
if cmp -s rules.yaml "$R"; then echo "unchanged"; else install -o tidysafe -g tidysafe -m 0640 rules.yaml "$R"; fi
[ -d "$HOME_TS/rules/.git" ] || as_ts git init -q -b main "$HOME_TS/rules"
as_ts git -C "$HOME_TS/rules" config user.name TidySafe; as_ts git -C "$HOME_TS/rules" config user.email tidysafe@localhost
as_ts git -C "$HOME_TS/rules" add rules.yaml
as_ts git -C "$HOME_TS/rules" diff --cached --quiet || as_ts git -C "$HOME_TS/rules" commit -q -m "Rules from the installation"

step access "Give access to your documents"
say "Documents in TidySafe's folders: group staff, read access for TidySafe"
# The upload agent gives its copies the group staff (§22.4.6); copies from older versions have the
# group tidysafe. Each keeps TidySafe's read access through its own entry, then gets the group.
chmod -a "$INBOX_ACL" "$INBOX" 2>/dev/null || true; chmod +a "$INBOX_ACL" "$INBOX"
fix_group() { # files of the admin user with the group tidysafe below $1 (not the marker)
  find -x "$1" -path "$ARCHIVE/.tidysafe-root" -prune -o -type f -user "$ADMIN" -group tidysafe \
    -exec sh -c 'a=$1; shift; chmod +a "$a" "$@" && chgrp staff "$@"' sh "$FILE_ACL" {} + ||
    echo "  some files in $(basename "$1") could not be changed (see above)"
}
for d in "$INBOX" "$REVIEW" "$DUPS"; do fix_group "$d"; done
echo "  done"

say "Owner of everything on $OWN (may take a minute)"
# Files created while a disk ignored ownership have the owner "unknown" (99), and macOS treats
# everybody as their owner: the access rights below would mean nothing. Folders TidySafe creates in
# the archive belong to the user tidysafe until this runs again. Only entries with another owner or
# group are changed: a change of owner gives a file a new change time, and backup programs that
# compare it (RestoreSafe) would then save every file again.
own() {
  fix_group "$1"
  find -x "$1" \( -path "$ARCHIVE/.tidysafe-root" -o -path "$ARCHIVE/.tidysafe-probe" \) -prune -o \
    \( ! -user "$ADMIN" -o ! -group staff \) -exec chown -h "$ADMIN:staff" {} + ||
    echo "  some entries in $(basename "$1") could not be changed (see above)"
  [ "$(as_ts stat -f %u "$1")" = "$ADMIN_UID" ] || die "macOS does not enter you as the owner of $1."
}
if [ "$OWN" = "$ARCHIVE" ]; then own "$ARCHIVE"; else
  own_disk_top "$DISK" || echo "  the top folder of $DISK could not be changed (see above)"
  for d in "$DISK"/* "$DISK"/.[!.]*; do
    [ -e "$d" ] && [ ! -L "$d" ] || continue
    case "$(basename "$d")" in   # folders of macOS itself
      .Trashes|.Spotlight-V100|.fseventsd|.DocumentRevisions-V100|.TemporaryItems|.PKInstallSandboxManager*|.DS_Store) continue ;;
    esac
    [ "$d" = "$WORK" ] || own "$d"
  done
fi
echo "  done"

say "Archive: marker and $ACCESS access"
M="$ARCHIVE/.tidysafe-root"
if [ -e "$M" ]; then [ "$(tr '[:upper:]' '[:lower:]' <"$M")" = "$(echo "$ID" | tr '[:upper:]' '[:lower:]')" ] || die "This archive belongs to another installation of TidySafe ($M)."
else echo "$ID" >"$M"; chown "$ADMIN:tidysafe" "$M"; chmod 0640 "$M"; chflags hidden,uchg "$M"; fi
dir "$ARCHIVE/.tidysafe-probe" tidysafe:tidysafe 0750; chflags hidden "$ARCHIVE/.tidysafe-probe"
chmod -a "$READ_ACL" "$ARCHIVE" 2>/dev/null || true; chmod +a "$READ_ACL" "$ARCHIVE"
count() { # mine|closed folder...: entries owned by tidysafe, or not readable for it
  as_ts perl -e 'use File::Find; my($what,$root,@f)=@ARGV; my $n=0; find({no_chdir=>1,wanted=>sub{ my @s=lstat($_); return if !@s || -l _; if($what eq "mine"){ $n++ if $s[4]==$<; return } my $ok=-d _ ? opendir(my $d,$_) : open(my $f,"<",$_); $n++ unless $ok }}, map{"$root/$_"} @f); print $n' "$1" "$ARCHIVE" "${@:2}"; }
writable() { # folder: can tidysafe create a file in it?
  local t="$ARCHIVE/$1/.tidysafe-write-test"
  if as_ts touch "$t" 2>/dev/null; then rm -f "$t"; return 0; fi; return 1
}
access_ok() { # folder: tidysafe reads everything in it, and can write exactly in the modes that file
  [ "$(count closed "$1")" = 0 ] || return 1
  if writable "$1"; then [ "$ACCESS" = write ]; else [ "$ACCESS" = read ]; fi
}
set_access() { # folder: exactly one entry. chmod -a takes single rights away, so remove first, then add
  for a in "$WRITE_ACL" "$READ_ACL"; do chmod -R -a "$a$INHERIT" "$1" 2>/dev/null || true; done
  if [ "$ACCESS" = write ]; then chmod -R +a "$WRITE_ACL$INHERIT" "$1"; else chmod -R +a "$READ_ACL$INHERIT" "$1"; fi
}
# Set only where the access is not yet right (first installation, change of mode): every change
# gives each file a new change time (see the owner step). New files inherit the entry.
for d in "${FOLDERS[@]}"; do
  if access_ok "$d"; then echo "  $ACCESS access (already set): $d"
  else set_access "$ARCHIVE/$d"; echo "  $ACCESS access: $d"; fi
done
ok "$ACCESS access to ${#FOLDERS[@]} folders"

step verify "Check the access"
n=$(count mine "${FOLDERS[@]}"); [ "$n" = 0 ] || die "$n files in the archive folders have no real owner."
ok "Your files belong to $ADMIN"
n=$(count closed "${FOLDERS[@]}"); [ "$n" = 0 ] || die "TidySafe cannot read $n files in the archive folders."
ok "TidySafe can read everything in the ${#FOLDERS[@]} folders"
for d in "${FOLDERS[@]}"; do
  if [ "$ACCESS" = read ] && writable "$d"; then die "TidySafe could change files in $d, which it must not in this mode."; fi
  if [ "$ACCESS" = write ] && ! writable "$d"; then die "TidySafe cannot file documents into $d."; fi
done
t="$INBOX/.tidysafe-group-test"; rm -f "$t"   # like an upload: your file, group staff (§22.4.6)
as_admin sh -c 'echo test >"$1" && chgrp staff "$1"' sh "$t" || { rm -f "$t"; die "No test file could be created in the inbox."; }
r=$(as_ts cat "$t" 2>/dev/null || true); g=$(stat -f %Sg "$t"); rm -f "$t"
[ "$r" = test ] && [ "$g" = staff ] || die "TidySafe cannot read an uploaded file in its inbox."
ok "Uploaded documents stay yours, and TidySafe can read them"
if [ "$ACCESS" = read ]; then ok "It cannot change anything in the archive"; else ok "It can file documents there"; fi
for d in "$ARCHIVE"/*/; do b=$(basename "$d"); k=0; for f in "${FOLDERS[@]}"; do [ "$f" = "$b" ] && k=1; done
  [ $k = 1 ] || ! as_ts ls "$d" >/dev/null 2>&1 || die "TidySafe could read the folder $b, which it must not. Take the rights of all other users away from it in the Finder (Get Info)."; done
ok "Limited as intended: no access to the other folders in $(basename "$ARCHIVE")"
if [ "$OWN" = "$DISK" ]; then
  for d in "$DISK"/*/; do d="${d%/}"; case "$ARCHIVE/" in "$d"/*) continue ;; esac; [ "$d" = "$WORK" ] && continue
    if as_ts ls "$d" >/dev/null 2>&1; then echo "  note: open to every user by its own rights: $d"; fi; done
fi

step protect "Firewall and access for this PC"
if [ -f pc-wants-token ]; then # the PC app fetches the token from here and deletes it
  say "Access of this PC"
  install -o "$ADMIN" -m 0600 /dev/null api-token
  as_ts "$BIN" secrets set pc-token "$(pc_name)" | grep -oE 'ts_[A-Za-z0-9_-]{20,}' | head -1 >api-token
  [ -s api-token ] || { rm -f api-token; die "The access of this PC could not be created; the details say why."; }
  rm -f pc-wants-token; echo "new token created; the PC fetches it"
fi

say "Firewall for TidySafe (pf)"
# SPEC App. G (C93): the anchor with the port of ui.bind, loaded as com.apple/tidysafe by its own
# LaunchDaemon at boot and every 5 minutes; /etc/pf.conf is not changed.
PORT=$(val ui.bind); PORT=${PORT##*:}
sed -E "s/port 8484 to/port $PORT to/; s/( 5900) 8484 /\1 $PORT /" tidysafe.anchor >"$PF_ANCHOR.new"; chown root:wheel "$PF_ANCHOR.new"; chmod 0644 "$PF_ANCHOR.new"
pf_err=$(pfctl -q -n -a com.apple/tidysafe -f "$PF_ANCHOR.new" 2>&1) || { printf '%s\n' "$pf_err"; rm -f "$PF_ANCHOR.new"; die "The firewall rules are not valid; the details say why."; }
mv "$PF_ANCHOR.new" "$PF_ANCHOR"
stop_service "system/$PF_LABEL"
install -o root -g wheel -m 0644 tidysafe-pf.plist "/Library/LaunchDaemons/$PF_LABEL.plist"
start_service system "/Library/LaunchDaemons/$PF_LABEL.plist" || die "macOS does not load the firewall rules at its start."
pf_ok() { # pfctl shows a block rule as two, one for tcp and one for udp, and users by their number
  r=$(pfctl -a com.apple/tidysafe -s rules 2>/dev/null)
  t=$(id -u tidysafe); l=$(id -u "$LU")
  for want in "port = 11434 user = $t " "port = $PORT to 127.0.0.1 user = $t " "block drop out quick proto tcp all user = $t" "block drop out quick proto udp all user = $t" \
    "to any port = $PORT user = $l" "pass out quick on lo0 inet proto tcp from 127.0.0.1 to 127.0.0.1 user = $l " "block drop out quick proto tcp all user = $l" "block drop out quick proto udp all user = $l"; do
    printf '%s\n' "$r" | grep -qF "$want" || return 1
  done
  pfctl -s info 2>/dev/null | grep -q 'Status: Enabled'
}
for _ in $(seq 1 10); do pf_ok && break; sleep 1; done
if ! pf_ok; then # C102: load them directly, with the entry's commands, then check again
  echo "  the rules are not active yet; loading them directly"
  pfctl -q -a com.apple/tidysafe -f "$PF_ANCHOR" 2>/dev/null || true
  pfctl -s info 2>/dev/null | grep -q 'Status: Enabled' || pfctl -q -E 2>/dev/null || true
  for _ in $(seq 1 20); do pf_ok && break; sleep 1; done
fi
if ! pf_ok; then
  echo "  loaded in com.apple/tidysafe:"; pfctl -a com.apple/tidysafe -s rules 2>/dev/null | sed 's/^/    /'
  echo "  pf: $(pfctl -s info 2>/dev/null | grep -m1 'Status:')"
  die "The firewall rules are not active. Install again; if it stops here again, restart the Mac first."
fi
ok "The firewall rules are active"

step model "Start the language model"
port_owner() { lsof -nP -iTCP:11434 -sTCP:LISTEN -Fu 2>/dev/null | sed -n 's/^u//p' | head -1; }
llm_answers() { # a short question, as TidySafe asks it: user tidysafe, through the firewall
  as_ts /usr/bin/curl -s -m 180 http://127.0.0.1:11434/api/chat -d "{\"model\":\"$MODEL\",\"stream\":false,\"think\":false,\"options\":{\"num_predict\":5},\"messages\":[{\"role\":\"user\",\"content\":\"Say yes.\"}]}" 2>/dev/null | grep -q '"done":true'
}
old_server() { # start Ollama as the admin user again
  for p in sh.brew.ollama homebrew.mxcl.ollama; do
    if [ -f "$AHOME/Library/LaunchAgents/$p.plist.tidysafe" ]; then mv "$AHOME/Library/LaunchAgents/$p.plist.tidysafe" "$AHOME/Library/LaunchAgents/$p.plist"; fi
    if [ -f "$AHOME/Library/LaunchAgents/$p.plist" ]; then start_service "gui/$ADMIN_UID" "$AHOME/Library/LaunchAgents/$p.plist" || true; fi
  done
  for _ in $(seq 1 30); do ollama_up && return 0; sleep 1; done; return 1
}
LLM_UID=$(id -u "$LU")
stop_service "system/$LLM_LABEL"
for p in sh.brew.ollama homebrew.mxcl.ollama; do # the server of the admin user; its entry is kept beside it
  stop_service "gui/$ADMIN_UID/$p"
  if [ -f "$AHOME/Library/LaunchAgents/$p.plist" ]; then mv "$AHOME/Library/LaunchAgents/$p.plist" "$AHOME/Library/LaunchAgents/$p.plist.tidysafe"; fi
done
for _ in $(seq 1 20); do [ -z "$(port_owner)" ] && break; sleep 1; done
LLM_OK=no
if [ -n "$(port_owner)" ]; then echo "  another program uses port 11434 (the Ollama app? quit it and remove it from the login items)"
else
  install -o root -g wheel -m 0644 tidysafe-llm.plist "/Library/LaunchDaemons/$LLM_LABEL.plist"
  start_service system "/Library/LaunchDaemons/$LLM_LABEL.plist" || true
  for _ in $(seq 1 60); do ollama_up && break; sleep 1; done
  if [ "$(port_owner)" = "$LLM_UID" ]; then info "loading, up to 3 minutes"; if llm_answers; then LLM_OK=yes; fi; fi
fi
if [ $LLM_OK = yes ]; then
  # What the server must not be able to do (I11, D34).
  as_llm() { (cd / && sudo -u "$LU" "$@"); }
  open=""
  for d in "${FOLDERS[@]}"; do if as_llm ls "$ARCHIVE/$d" >/dev/null 2>&1; then open="$open, $d"; fi; done
  for d in "$INBOX" "$REVIEW" "$HOME_TS/state" "$ETC" "$RUN" "$AHOME"; do if as_llm ls "$d" >/dev/null 2>&1; then open="$open, $d"; fi; done
  if as_llm touch "$LLM_HOME/models/.test" 2>/dev/null; then rm -f "$LLM_HOME/models/.test"; open="$open, its own model (writable)"; fi
  if as_llm /usr/bin/curl -s -m 4 -o /dev/null https://example.com; then open="$open, the Internet"; fi
  if as_llm /usr/bin/nc -z -G 3 127.0.0.1 22 >/dev/null 2>&1; then open="$open, the SSH server"; fi
  ok "It answers TidySafe"
  if [ -z "$open" ]; then ok "Isolated as intended: no access to documents, settings or the network"
  else
    warn "The language model can still reach: ${open#, }. For a folder: take the rights of all other users away in the Finder (Get Info), then install again."
  fi
else
  echo "  the model server does not work as $LU; its last lines:"; tail -3 "$LLM_HOME/log/ollama.err" 2>/dev/null | cut -c1-200 | sed 's/^/    /' || true
  launchctl bootout "system/$LLM_LABEL" 2>/dev/null || true; rm -f "/Library/LaunchDaemons/$LLM_LABEL.plist"
  for m in $(manifests_of "$MODEL"); do rm -f "$LLM_HOME/models/$m"; done # the next run copies it again
  old_server || die "The language model does not start; the details say why."
  warn "The language model does not work as a user of its own and runs as $ADMIN again, as before. TidySafe works; its Dashboard shows this."
fi
DIGEST=$(curl -s -m 10 http://127.0.0.1:11434/api/tags | digest_from "$MODEL")
[ -n "$DIGEST" ] || die "Ollama does not know the language model $MODEL."
NOW_DIGEST=$(val classification.llm.model_digest)
set_digest policy.yaml "$DIGEST" "$OLD_MODEL" "$OLD_DIGEST" "$MODEL" "$NOW_DIGEST"
[ $SD_SET = no ] || expect classification.llm.model_digest "$DIGEST"
if ! cmp -s policy.yaml "$ETC/policy.yaml"; then install -o "$ADMIN" -g tidysafe -m 0640 policy.yaml "$ETC/policy.yaml"; ok "The model is pinned in the settings"; fi

step start "Start TidySafe"
say "Startup checks"
as_ts "$BIN" doctor || die "A check before the start failed, so TidySafe was not started; the details say which."

say "Start"
install -o root -g wheel -m 0644 tidysafe.plist "/Library/LaunchDaemons/$DAEMON.plist"
start_service system "/Library/LaunchDaemons/$DAEMON.plist" || die "macOS does not start TidySafe."
status() { (cd / && as_admin "$BIN" status); }
answers() { for _ in $(seq 1 20); do if status >/dev/null 2>&1; then return 0; fi; sleep 1; done; return 1; }
OPENED=no
until answers; do
  echo; echo "TidySafe cannot start yet:"; tail -3 "$HOME_TS/state/log/launchd.err" 2>/dev/null | cut -c1-220 || true
  tail -20 "$HOME_TS/state/log/launchd.err" 2>/dev/null | grep -qi 'not permitted' || die "TidySafe does not start. The last lines of its log are in the details."
  if [ $OPENED = no ]; then # the right page of System Settings on the Mac's screen (C96)
    launchctl asuser "$ADMIN_UID" sudo -u "$ADMIN" open "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles" 2>/dev/null && OPENED=yes || OPENED=failed
  fi
  [ -n "$APP" ] || cat <<T

macOS has to allow TidySafe to use the external disk.
On the Mac: System Settings > Privacy & Security > Full Disk Access
(if you are logged in at the Mac, this page is open there now)
  1. if tidysafe is in the list: switch it on (if it is on already: off and on again)
  2. if it is not in the list: plus button > Cmd+Shift+G > $BIN > Open, switch on
  3. if this text comes again after step 1: remove tidysafe with the minus button, then step 2
T
  [ $SIGNED = no ] || echo "The program is signed now, so this should be the last time."
  ask disk-access 'Press Enter when done (or type stop): '; [ "$ANSWER" != stop ] || die "TidySafe is installed, but macOS does not let it use the disk yet."
  launchctl kickstart -k "system/$DAEMON" || true
done
sed "s#/Users/ADMIN/#$AHOME/#g" tidysafe-ingest.plist >"$AHOME/Library/LaunchAgents/$AGENT.plist"
chown "$ADMIN:staff" "$AHOME/Library/LaunchAgents/$AGENT.plist"; chmod 0644 "$AHOME/Library/LaunchAgents/$AGENT.plist"
start_service "gui/$ADMIN_UID" "$AHOME/Library/LaunchAgents/$AGENT.plist" || warn "The upload folder in iCloud Drive is not watched yet: log in at the Mac's screen, then install again."
for _ in $(seq 1 20); do if status | grep -q 'agent running'; then break; fi; sleep 2; done
status
# The interface answers through the firewall (App. G): its replies are packets of the user tidysafe.
ui_code() { curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/healthz" 2>/dev/null || true; }
for _ in $(seq 1 10); do [ "$(ui_code)" != 000 ] && break; sleep 1; done
[ "$(ui_code)" != 000 ] || die "TidySafe runs, but it does not answer the PC: the firewall drops its replies. Restart the Mac, then install again."
ok "TidySafe runs and answers"

# After the start: a problem here does not stop TidySafe.
if [ -n "$PC_KEY" ]; then
  step pc "Connect this PC"
  TU=tidysafe-tunnel; TH="/Users/$TU"
  if ! dscl . -read "/Groups/$TU" PrimaryGroupID >/dev/null 2>&1; then
    i=$(free_id); dscl . -create "/Groups/$TU"; dscl . -create "/Groups/$TU" PrimaryGroupID "$i"; dscl . -create "/Groups/$TU" Password '*'
  fi
  TG=$(dscl . -read "/Groups/$TU" PrimaryGroupID | awk '{print $2}')
  if ! dscl . -read "/Users/$TU" UniqueID >/dev/null 2>&1; then
    i=$TG; if dscl . -list /Users UniqueID | awk '{print $2}' | grep -qx "$i"; then i=$(free_id); fi
    dscl . -create "/Users/$TU"
    dscl . -create "/Users/$TU" RealName "TidySafe tunnel"
    dscl . -create "/Users/$TU" UniqueID "$i"; dscl . -create "/Users/$TU" PrimaryGroupID "$TG"
    dscl . -create "/Users/$TU" NFSHomeDirectory "$TH"; dscl . -create "/Users/$TU" Password '*'
    dscl . -create "/Users/$TU" IsHidden 1
  fi
  # Not /usr/bin/false: pam_opendirectory refuses SSH for that shell (C74). Set on every run, which
  # repairs older installs; the shell never runs (ForceCommand, command= in the key line).
  dscl . -create "/Users/$TU" UserShell /sbin/nologin
  [ "$(dscl . -read "/Users/$TU" UserShell | awk '{print $2}')" = /sbin/nologin ] || die "The access of the PC could not be set up safely ($TU has another shell)."
  # Remote Login for selected users only (GUIDE-install.md, A2): the tunnel user has to be one of them.
  if dscl . -read /Groups/com.apple.access_ssh >/dev/null 2>&1; then dseditgroup -o edit -a "$TU" -t user com.apple.access_ssh; fi
  dir "$TH" root:wheel 0755; dir "$TH/.ssh" root:wheel 0755 # the user itself can change nothing here
  K="$TH/.ssh/authorized_keys"; [ ! -L "$K" ] || die "$K is a link to another place. Remove it, then install again."
  touch "$K"; chown root:wheel "$K"; chmod 0644 "$K"
  PORT=$(val ui.bind); PORT=${PORT##*:}
  put_key_line "$K" "restrict,port-forwarding,permitopen=\"127.0.0.1:$PORT\",command=\"/usr/bin/false\"" "$PC_KEY"
  C=/etc/ssh/sshd_config.d/tidysafe.conf
  sed "s/127\.0\.0\.1:8484/127.0.0.1:$PORT/" tidysafe-sshd.conf >"$C.new"; chown root:wheel "$C.new"; chmod 0644 "$C.new"; mv "$C.new" "$C"
  if ! /usr/sbin/sshd -t; then rm -f "$C"; die "The SSH settings for this PC are not valid; they were removed again."; fi
  # What sshd really applies to this user (I15).
  E=$(/usr/sbin/sshd -T -C user=$TU,host=pc,addr=127.0.0.1 | tr '[:upper:]' '[:lower:]')
  for want in "permitopen 127.0.0.1:$PORT" "allowtcpforwarding local" "permittty no" "x11forwarding no" "allowagentforwarding no" "allowstreamlocalforwarding no" \
    "passwordauthentication no" "permittunnel no" "gatewayports no" "forcecommand /usr/bin/false"; do
    printf '%s\n' "$E" | grep -qxF "$want" || { rm -f "$C" "$K"; die "SSH on the Mac does not limit the access of the PC as it must ($want); the access was removed again."; }
  done
  ok "The key of this PC opens only TidySafe"
fi
if [ $MAKE_UPLOAD = yes ]; then
  warn "Once, at the Mac: Finder > iCloud Drive > right-click $(basename "$UPLOAD") > Keep Downloaded."
fi
mark done "$MODE" "$SIGNED"
say "Installed. TidySafe runs in $MODE. Signed: $SIGNED."
[ ! -f api-token ] && [ -z "$PC_KEY" ] || echo "Back on the PC, the PC app finishes the setup (or run tidysafe-pc.exe again)."

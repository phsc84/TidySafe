#!/bin/bash
# Go-live checks on the target (SPEC §23.7, C100): crash, kill switch, halted, unmounted volume,
# pf, model server and tunnel, then doctor as both users. Guide: docs/INSTALL-MAC.md, B7.
#   sudo bash golive-check.sh
# It interrupts TidySafe for a few minutes and puts everything back, also when it is stopped
# half-way (Ctrl+C). It changes no document and no setting.
set -u
BIN=/usr/local/bin/tidysafe; ETC=/usr/local/etc/tidysafe; POLICY="$ETC/policy.yaml"
DAEMON=local.tidysafe.daemon; PLIST="/Library/LaunchDaemons/$DAEMON.plist"
[ "$(id -u)" = 0 ] && [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != root ] || { echo "please run it with sudo from your admin account"; exit 1; }
[ -x "$BIN" ] && [ -f "$POLICY" ] || { echo "TidySafe is not installed"; exit 1; }
ADMIN=$SUDO_USER
val() { sed -n "s/^  $1: *//p" "$POLICY" | head -1 | sed -E 's/[[:space:]]+#.*$//; s/^"(.*)"$/\1/; s/[[:space:]]+$//'; }
STATE=$(val state_dir); ARCHIVE=$(val archive_root); PORT=$(val bind); PORT=${PORT##*:}
DISK=$(df -P "$ARCHIVE" | awk 'NR==2{for(i=6;i<=NF;i++) printf "%s%s",$i,(i<NF?" ":"")}')
# mount needs the device: the path under /Volumes is gone while the disk is unmounted
DEV=$(diskutil info "$DISK" 2>/dev/null | awk -F: '/Device Identifier/{gsub(/ /,"",$2); print $2; exit}')

# The daemon answers only users in control.allowed_uids (the admin user, never root).
as_admin()  { (cd / && sudo -u "$ADMIN" -H "$@"); }
as_ts()     { (cd / && sudo -u tidysafe -H "$@"); }
status()    { as_admin "$BIN" status 2>&1; }
running()   { status | grep -q '^state: *running'; }
kill_set()  { status | grep -q '^kill switch: *SET'; }
test_halt() { status | grep -q 'HALTED.*golive_check'; }
pid()       { launchctl print "system/$DAEMON" 2>/dev/null | awk '$1=="pid" && $2=="=" {print $3; exit}'; }
new_pid()   { local p; p=$(pid); [ -n "$p" ] && [ "$p" != "$P1" ]; }
stopped()   { ! launchctl print "system/$DAEMON" >/dev/null 2>&1; }
# Health events of the archive in the journal, by seq. JCS sorts the keys: component, detail, ok
# inside data, and seq after data. A restarted daemon logs its first probe round as a change too,
# so only an event after the unmount counts as "missing", and only one after that as "back".
archive_seq() { # true|false: the highest seq of an archive health event with that ok, 0 if none
  local s
  s=$(cat "$STATE"/audit/*.jsonl 2>/dev/null |
    sed -nE 's/.*"data":\{"component":"archive","detail":"[^"]*","ok":'"$1"'\}.*"seq":([0-9]+).*/\1/p' | sort -n | tail -1)
  echo "${s:-0}"
}
last_seq()  { cat "$STATE"/audit/*.jsonl 2>/dev/null | sed -nE 's/.*"seq":([0-9]+).*/\1/p' | sort -n | tail -1; }
more_down() { DOWN_SEQ=$(archive_seq false); [ "$DOWN_SEQ" -gt "$SEQ0" ]; }
more_up()   { [ "$(archive_seq true)" -gt "$DOWN_SEQ" ]; }
wait_for()  { # seconds, command...: true as soon as the command succeeds
  local n=$1; shift
  for _ in $(seq 1 "$n"); do "$@" && return 0; sleep 1; done; return 1
}
PASS=0; FAIL=0; SKIP=0
pass() { echo "  PASS  $1"; PASS=$((PASS+1)); }
fail() { echo "  FAIL  $1"; FAIL=$((FAIL+1)); }
skip() { echo "  SKIP  $1"; SKIP=$((SKIP+1)); }
say()  { printf '\n== %s\n' "$1"; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT

# Put back whatever a check left behind (Ctrl+C included).
UNMOUNTED=no; KILL_BY_US=no; HALT_BY_US=no
restore() {
  if [ $UNMOUNTED = yes ]; then diskutil mount "$DEV" >/dev/null 2>&1; UNMOUNTED=no; fi
  stopped && launchctl bootstrap system "$PLIST" 2>/dev/null
  if [ $KILL_BY_US = yes ] || [ $HALT_BY_US = yes ]; then
    wait_for 60 sh -c "cd / && sudo -u '$ADMIN' '$BIN' status >/dev/null 2>&1" || true
    as_admin "$BIN" resume >/dev/null 2>&1 || true
    KILL_BY_US=no; HALT_BY_US=no
  fi
}
trap 'echo; echo "interrupted: putting everything back"; restore; rm -rf "$T"; exit 130' INT TERM

say "Before"
status | sed 's/^/  /'
running || { echo "TidySafe must be running, not HALTED, before the checks"; exit 1; }
! kill_set || { echo "the kill switch is set; run: tidysafe resume"; exit 1; }
[ -n "$DEV" ] || { echo "the disk of the archive is not known to diskutil: $DISK"; exit 1; }
echo
read -r -p 'TidySafe is interrupted for about 10 minutes. Continue? Type yes: ' a; [ "$a" = yes ] || exit 1

say "1. Crash: launchd restarts TidySafe, the journal stays intact"
P1=$(pid)
launchctl kill SIGKILL "system/$DAEMON"
if wait_for 90 new_pid && wait_for 30 running; then pass "killed (pid $P1), restarted by launchd (pid $(pid))"
else fail "TidySafe did not come back within 2 minutes"; fi
if as_ts "$BIN" verify-log --policy "$POLICY" >"$T/verify" 2>&1; then pass "the journal verifies: $(tail -1 "$T/verify")"
else fail "verify-log: $(tail -3 "$T/verify")"; fi

say "2. Kill switch: tidysafe stop, then resume"
KILL_BY_US=yes; as_admin "$BIN" stop >/dev/null 2>&1
if wait_for 10 kill_set; then pass "stop: the kill switch is SET"; else fail "stop: status does not show the kill switch"; fi
as_admin "$BIN" resume >/dev/null 2>&1
if ! kill_set && [ ! -e "$(val kill_switch_file)" ]; then pass "resume: the kill switch is gone"; KILL_BY_US=no
else fail "resume: the kill switch is still set"; fi

say "3. Halted: survives a restart, only resume ends it"
launchctl bootout "system/$DAEMON" 2>/dev/null; wait_for 60 stopped || true
HALT_BY_US=yes
printf '{"reason":"golive_check","since":"%s","detail":"written by golive-check.sh","seq":0}\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" |
  as_ts sh -c "umask 077; cat >'$STATE/halt.json'"
launchctl bootstrap system "$PLIST"
if wait_for 60 test_halt; then pass "after the start: HALTED (golive_check)"; else fail "after the start: not HALTED: $(status | head -1)"; fi
P1=$(pid); launchctl kickstart -k "system/$DAEMON"
if wait_for 60 new_pid && wait_for 30 test_halt; then pass "after a restart: still HALTED"; else fail "after a restart: not HALTED any more"; fi
as_admin "$BIN" resume >/dev/null 2>&1
if wait_for 30 running && [ ! -e "$STATE/halt.json" ]; then pass "resume: running again"; HALT_BY_US=no
else fail "resume: $(status | head -1)"; fi

say "4. Unmounted volume: no crash, no halt, the archive is reported missing, then back"
SEQ0=$(last_seq); SEQ0=${SEQ0:-0}; DOWN_SEQ=0; P1=$(pid)
if diskutil unmount "$DISK" >"$T/unmount" 2>&1; then
  UNMOUNTED=yes
  if wait_for 150 more_down; then pass "the health probe reports the archive missing"
  else fail "no health event for the missing archive within 150 s"; fi
  if [ "$(pid)" = "$P1" ] && running; then pass "TidySafe kept running (pid $P1), not HALTED"
  else fail "TidySafe crashed or halted: $(status | head -1)"; fi
  diskutil mount "$DEV" >/dev/null 2>&1; UNMOUNTED=no
  if [ -d "$ARCHIVE" ] && wait_for 150 more_up && running; then pass "the disk is back, the archive is reported available again"
  else fail "after mounting again: the archive is not reported available within 150 s"; fi
else
  skip "the disk could not be unmounted: $(tr '\n' ' ' <"$T/unmount")"
  # who keeps the disk busy: lsof lists the open files on the volume's filesystem
  holders=$(lsof -nP +f -- "$DISK" 2>/dev/null | awk 'NR>1{p=$9; for(i=10;i<=NF;i++) p=p" "$i; print $1" (pid "$2"): "p}' | sort -u | head -20)
  if [ -n "$holders" ]; then
    printf '        open files on %s:\n' "$DISK"; printf '%s\n' "$holders" | sed 's/^/          /'
  fi
  printf '        close what holds the disk (Finder windows; for smbd switch File Sharing off in System Settings > General > Sharing), then run this again\n'
fi

say "5. pf: TidySafe reaches nothing outside, its web page answers"
if as_ts /usr/bin/curl -s -m 5 -o /dev/null https://example.com; then fail "the user tidysafe reached https://example.com"
else pass "the user tidysafe reaches no web site"; fi
code=$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$PORT/" 2>/dev/null || true)
if [ "$code" != 000 ]; then pass "the web page answers (HTTP $code)"; else fail "the web page does not answer"; fi

say "6. Model server: a user of its own, without documents, settings or network"
as_llm() { (cd / && sudo -u tidysafe-llm "$@"); }
owner=$(lsof -nP -iTCP:11434 -sTCP:LISTEN -Fu 2>/dev/null | sed -n 's/^u//p' | head -1)
if ! id tidysafe-llm >/dev/null 2>&1 || [ "$owner" != "$(id -u tidysafe-llm 2>/dev/null)" ]; then fail "the server on port 11434 does not run as tidysafe-llm (uid ${owner:-none})"
else
  pass "it runs as tidysafe-llm"
  open=no
  while IFS= read -r d; do
    if as_llm ls "$ARCHIVE/$d" >/dev/null 2>&1; then open=yes; fail "it can open the archive folder $d"; fi
  done < <(awk '/^  archive_folders:/{on=1;next} on&&/^    - /{sub(/^    - */,""); sub(/[ \t]+#.*$/,""); gsub(/^"|"$/,""); print; next} {on=0}' "$POLICY")
  for d in "$(val inbox)" "$(val review)" "$STATE" "$ETC" "$(dirname "$(val socket)")" "$(dscl . -read "/Users/$ADMIN" NFSHomeDirectory | awk '{print $2}')"; do
    if as_llm ls "$d" >/dev/null 2>&1; then open=yes; fail "it can open $d"; fi
  done
  [ $open = yes ] || pass "it can open no archive folder, inbox, state, settings or home folder"
  if as_llm touch /usr/local/var/tidysafe-llm/models/.test 2>/dev/null; then rm -f /usr/local/var/tidysafe-llm/models/.test; fail "it can change its own model"
  else pass "it cannot change its own model"; fi
  if as_llm /usr/bin/curl -s -m 5 -o /dev/null https://example.com; then fail "it reached https://example.com"
  else pass "it reaches no web site"; fi
  if as_llm /usr/bin/curl -s -m 5 -o /dev/null "http://127.0.0.1:$PORT/healthz"; then fail "it reached the web page of TidySafe"
  else pass "it does not reach the web page of TidySafe"; fi
fi

say "7. Tunnel: no password, no terminal, only the forward to the web page"
o=$(ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 tidysafe-tunnel@127.0.0.1 true 2>&1)
if printf '%s' "$o" | grep -q 'Permission denied (publickey)'; then pass "only a key opens it (sshd offers publickey only)"
else fail "unexpected answer of sshd: $(printf '%s' "$o" | tail -1)"; fi
E=$(/usr/sbin/sshd -T -C user=tidysafe-tunnel,host=pc,addr=127.0.0.1 2>/dev/null | tr '[:upper:]' '[:lower:]')
ok=yes
for want in "permitopen 127.0.0.1:$PORT" "allowtcpforwarding local" "permittty no" "forcecommand /usr/bin/false" "passwordauthentication no"; do
  printf '%s\n' "$E" | grep -qxF "$want" || { ok=no; fail "sshd does not apply \"$want\""; }
done
[ $ok = no ] || pass "sshd: only a forward to 127.0.0.1:$PORT, no terminal, no command"

say "8. Doctor as both users"
if as_ts "$BIN" doctor >"$T/doctor" 2>&1; then pass "as the user tidysafe: $(tail -1 "$T/doctor")"
else fail "as the user tidysafe:"; grep -E '^S[0-9]+ +(fail|warn) ' "$T/doctor" | sed 's/^/        /'; fi
if as_admin "$BIN" doctor >"$T/doctor" 2>&1; then pass "as $ADMIN: $(tail -1 "$T/doctor")"
else fail "as $ADMIN:"; grep -E '^S[0-9]+ +(fail|warn) ' "$T/doctor" | sed 's/^/        /'; fi

restore
say "After"
status | sed 's/^/  /'
say "Result: $PASS passed, $FAIL failed, $SKIP skipped"
[ $FAIL = 0 ]

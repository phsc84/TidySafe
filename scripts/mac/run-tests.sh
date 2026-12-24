#!/bin/bash
# Runs ON THE MAC. Staged and started by scripts/mac-test.ps1 from the PC (SPEC §23.6, D28):
# executes the cross-compiled test binaries and the CLI smoke checks. No source checkout, no
# system changes: everything stays in this directory and in mktemp directories.
# Usage: bash run-tests.sh [MODEL]   (MODEL: optional Ollama model for llm-check)
set -u
cd "$(dirname "$0")" || exit 1
model="${1:-}"
fail=0
ok()   { printf '  ok    %s\n' "$1"; }
bad()  { printf '  FAIL  %s\n' "$1"; fail=1; }
warn() { printf '  warn  %s\n' "$1"; }

echo "== Mac: $(sw_vers -productName) $(sw_vers -productVersion), $(uname -m), user $(id -un)"
[ "$(uname -m)" = "arm64" ] || bad "not an arm64 Mac (SPEC D7)"

chmod +x bin/tidysafe tests/*.test 2>/dev/null
mkdir -p logs

echo "== Test binaries"
[ -e "$(echo tests/*.test | cut -d' ' -f1)" ] || bad "no test binaries staged"
# Four at a time; each leaves its output and exit code in logs/.
run_one='
  name=$(basename "$1" .test)
  work=$(mktemp -d "${TMPDIR:-/tmp}/tidysafe-test.XXXXXX")
  bin="$PWD/$1"
  (cd "$work" && "$bin" -test.v -test.count=1 -test.timeout=10m) >"logs/$name.log" 2>&1
  echo $? >"logs/$name.rc"
  rm -rf "$work"'
ls tests/*.test 2>/dev/null | xargs -n 1 -P 4 bash -c "$run_one" run_one
for t in tests/*.test; do
  [ -e "$t" ] || break
  name=$(basename "$t" .test)
  rc=$(cat "logs/$name.rc" 2>/dev/null || echo 99)
  passed=$(grep -c -- '^--- PASS' "logs/$name.log")
  skipped=$(grep -c -- '--- SKIP' "logs/$name.log")
  failed=$(grep -c -- '--- FAIL' "logs/$name.log")
  line="$name: $passed passed, $failed failed, $skipped skipped"
  # Coverage: none in binaries built with the race detector.
  cover=$(sed -n 's/^coverage: \([0-9]*\)\.[0-9]*% .*/\1/p' "logs/$name.log" | tail -1)
  floor=$(awk -v n="$name" '$1 == n {print $2}' coverage-floors.txt)
  [ -z "$cover" ] || line="$line, $cover % covered"
  if [ "$rc" -ne 0 ]; then
    bad "$line (exit $rc)"
    grep -E -- '--- FAIL|panic:|DATA RACE|_test.go:[0-9]+' "logs/$name.log" | head -20 | sed 's/^/        /'
  elif [ -n "$cover" ] && [ -n "$floor" ] && [ "$cover" -lt "$floor" ]; then
    bad "$line; at least $floor % expected (scripts/mac/coverage-floors.txt)"
  elif [ "$skipped" -ne 0 ]; then
    # On the Mac nothing may skip: platform tests exist to run here (SPEC §23.1).
    bad "$line"
    grep -- '--- SKIP' "logs/$name.log" | head -10 | sed 's/^/        /'
  else
    ok "$line"
  fi
done

# Nothing started by a test may outlive it (a test binary that calls itself once kept restarting).
sleep 2
left=$(pgrep -f "^$PWD/tests/" | wc -l | tr -d ' ')
if [ "$left" -eq 0 ]; then
  ok "no test process left running"
else
  bad "$left test processes still running; stopping them"
  rm -f tests/*.test
  for _ in 1 2 3 4 5; do pkill -KILL -f "^$PWD/tests/"; sleep 1; done
fi

echo "== CLI"
if out=$(bin/tidysafe version 2>&1); then ok "$out"; else bad "version: $out"; fi
audit=$(mktemp -d "${TMPDIR:-/tmp}/tidysafe-audit.XXXXXX")
if out=$(bin/tidysafe verify-log --audit-dir "$audit" 2>&1); then ok "verify-log (empty journal): ${out%%$'\n'*}"; else bad "verify-log: $out"; fi
rm -rf "$audit"
bin/tidysafe llm-check --endpoint http://10.10.10.10:11434 --model x >/dev/null 2>&1
rc=$?
if [ "$rc" -eq 2 ]; then ok "llm-check refuses a non-loopback endpoint (I11)"; else bad "llm-check accepted a non-loopback endpoint (exit $rc)"; fi

echo "== Model server"
# netstat, because lsof does not show the programs of another user, and the server runs as tidysafe-llm.
listen=$(netstat -anp tcp 2>/dev/null | awk '$NF == "LISTEN" && $4 ~ /[.]11434$/ {sub(/[.]11434$/, ":11434", $4); print $4}' | sort -u | tr '\n' ' ')
if [ -z "$listen" ]; then
  warn "nothing listens on port 11434 (Ollama not running?)"
elif printf '%s' "$listen" | grep -vqE '^((127\.0\.0\.1|::1):11434 )+$'; then
  bad "Ollama listens on $listen; it must be 127.0.0.1 only"
else
  ok "Ollama listens on $listen"
fi
if [ -n "$model" ]; then
  if bin/tidysafe llm-check --model "$model" >logs/llm-check.log 2>&1; then
    ok "llm-check --model $model"
    sed 's/^/        /' logs/llm-check.log
  else
    bad "llm-check --model $model"
    sed 's/^/        /' logs/llm-check.log
  fi
else
  warn "llm-check skipped (pass -Model to scripts/mac-test.ps1)"
fi

echo "== Logs: ~/$(basename "$PWD")/logs"
if [ "$fail" -ne 0 ]; then echo "RESULT: FAILED"; exit 1; fi
echo "RESULT: OK"

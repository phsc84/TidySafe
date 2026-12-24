#!/bin/bash
# Runs ON THE MAC. Staged and started by scripts/quality.ps1 from the PC (SPEC-quality section 7):
# measures the coverage of all tests, then runs the mutants of the critical packages in a sandbox.
# Nothing is installed; everything stays in this folder and in one folder below /private/tmp.
set -u
cd "$(dirname "$0")" || exit 1
here="$(pwd -P)"
fail=0
chmod +x quality tests/*.test mutants/*/package.test.exe 2>/dev/null
mkdir -p logs

if [ -d tests ]; then
  echo "== Coverage"
  # Four at a time, as in run-tests.sh.
  run_one='
    name=$(basename "$1" .test)
    work=$(mktemp -d "${TMPDIR:-/tmp}/tidysafe-quality.XXXXXX")
    bin="$PWD/$1"; out="$PWD/logs/$name"
    (cd "$work" && "$bin" -test.count=1 -test.timeout=10m -test.coverprofile="$out.cover") >"$out.log" 2>&1 ||
      { echo "  FAIL  $name"; grep -E -- "--- FAIL|panic:|_test.go:[0-9]+" "$out.log" | head -10; touch logs/failed; }
    rm -rf "$work"'
  rm -f logs/failed
  ls tests/*.test | xargs -n 1 -P 4 bash -c "$run_one" run_one
  [ ! -e logs/failed ] || fail=1
  cat logs/*.cover >mac.cover
  echo "  $(ls logs/*.cover | wc -l | tr -d ' ') packages"
fi

if [ -d mutants ]; then
  echo "== Mutants"
  tmp="$(mktemp -d /private/tmp/tsq.XXXXXX)" || exit 1
  # The last rule that fits decides. /tmp/tsi* and /tmp/tsp* are folders the tests of the daemon make
  # for their sockets, whose paths must be short. Ports: 22 ssh, 8484 the daemon, 11434 the model server.
  cat >mutants.sb <<EOF
(version 1)
(allow default)
(deny file-write*)
(allow file-write* (subpath "$here/mutants") (subpath "$tmp") (regex #"^/private/tmp/ts[ip][0-9]+(/|\$)") (literal "/dev/null") (literal "/dev/dtracehelper") (literal "/dev/tty"))
(deny network*)
(allow network-bind network-inbound (local ip "localhost:*"))
(allow network-outbound (remote ip "localhost:*"))
(deny network-outbound (remote ip "localhost:22") (remote ip "localhost:8484") (remote ip "localhost:11434"))
(allow network* (subpath "$tmp") (regex #"^/private/tmp/ts[ip][0-9]+/"))
(deny signal)
(allow signal (target same-sandbox))
EOF
  # No file over 2 GB, for a mutant that writes without end.
  (ulimit -f 4194304; TMPDIR="$tmp" sandbox-exec -f mutants.sb ./quality run -dir mutants -j 4) || fail=1
  # Nothing a mutant started may go on.
  pkill -KILL -f "^$here/mutants/"
  chmod -R u+rwX "$tmp" # some tests make files and folders read-only
  rm -rf "$tmp"
fi
exit $fail

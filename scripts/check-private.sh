#!/usr/bin/env bash
# Privacy guard (SPEC §4.3, invariant I14).
# Fails if git-tracked files contain private runtime data, private keys,
# real-looking IBANs or e-mail addresses outside the allowed example domains.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

allow="scripts/privacy-allowlist.txt"
self="scripts/check-private.sh"
fail=0
report() { printf 'privacy-guard: %s\n' "$1" >&2; fail=1; }

# 1. Forbidden files; the pictures of the program icon are the only PNG files allowed
forbidden='(^|/)(policy|rules|secrets)\.ya?ml$|\.jsonl$|\.db(-wal|-shm)?$|\.(pdf|jpe?g|png|tiff?|heic)$|(^|/)\.tidysafe-root$|(^|/)state/|(^|/)audit/|(^|/)anchors\.log$|(^|/)id_[a-z0-9]+$|_tunnel$'
icon_png='assets/icon/TidySafe_light_(384|768|1536)px\.png'
while IFS= read -r f; do
  [ -n "$f" ] && report "forbidden file is tracked: $f"
done < <(git ls-files | grep -vxE "$icon_png" | grep -E "$forbidden" || true)

# 2. Private key material
if git grep -nI -e '-----BEGIN OPENSSH PRIVATE KEY-----' -e '-----BEGIN [A-Z ]*PRIVATE KEY-----' -- . ":(exclude)$self" ":(exclude)docs/SPEC-core.md" >/dev/null; then
  report "private key material found (git grep 'PRIVATE KEY')"
fi

# 3. IBAN-like tokens not on the allowlist
iban_re='[A-Z]{2}[0-9]{2}( ?[A-Z0-9]{4}){3,7}( ?[A-Z0-9]{1,3})?'
hits=$(git grep -nIoE "$iban_re" -- . ":(exclude)$allow" ":(exclude)$self" || true)
while IFS= read -r line; do
  [ -z "$line" ] && continue
  loc="${line%:*}"
  tok="${line##*:}"
  norm=$(printf '%s' "$tok" | tr -d ' ')
  grep -qxF "$norm" "$allow" || report "IBAN-like value not allowlisted at $loc: $norm"
done <<< "$hits"

# 4. E-mail addresses outside example domains / allowlist
mail_re='[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'
ok_domains='@(example\.(org|com|net)|users\.noreply\.github\.com)$'
hits=$(git grep -nIoE "$mail_re" -- . ":(exclude)$allow" ":(exclude)$self" || true)
while IFS= read -r line; do
  [ -z "$line" ] && continue
  loc="${line%:*}"
  addr="${line##*:}"
  if ! printf '%s' "$addr" | grep -qE "$ok_domains" && ! grep -qxF "$addr" "$allow"; then
    report "e-mail address not allowed at $loc: $addr"
  fi
done <<< "$hits"

if [ "$fail" -ne 0 ]; then
  echo "privacy-guard: FAILED — remove the data or (for fictitious values) add them to $allow" >&2
  exit 1
fi
echo "privacy-guard: OK"

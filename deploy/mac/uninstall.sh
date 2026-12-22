#!/bin/bash
# Stops TidySafe and removes the program, its firewall rules, its certificate, its access rights and
# its hidden entries in the archive:
#   sudo bash uninstall.sh     (from the folder with policy.yaml; guide: docs/INSTALL-MAC.md)
# Kept, because they may hold documents or the journal: the folder with inbox, review and
# duplicates, /Users/tidysafe, /usr/local/etc/tidysafe, and the user and group tidysafe. The model server
# (user tidysafe-llm and its copy of the model) is removed; Ollama runs as your user again if it did before.
set -u
cd "$(dirname "$0")" || exit 1
[ "$(id -u)" = 0 ] && [ -n "${SUDO_USER:-}" ] || { echo "please run it with sudo from your admin account"; exit 1; }
[ -f policy.yaml ] || { echo "policy.yaml is missing here"; exit 1; }
val() { sed -n "s/^  $1: *//p" policy.yaml | head -1 | sed -E 's/[[:space:]]+#.*$//; s/^"(.*)"$/\1/; s/[[:space:]]+$//'; }
ARCHIVE=$(val archive_root); WORK=$(dirname "$(val inbox)")
[ -d "$ARCHIVE" ] || { echo "the archive is not there (disk connected?): $ARCHIVE"; exit 1; }
READ_ACL="group:tidysafe allow list,search,readattr,readextattr,readsecurity"
WRITE_ACL="group:tidysafe allow list,add_file,search,delete,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity"
read -r -p 'Stop TidySafe and remove it? Type yes: ' a; [ "$a" = yes ] || exit 1
AHOME=$(dscl . -read "/Users/$SUDO_USER" NFSHomeDirectory | awk '{print $2}')
launchctl bootout "gui/$(id -u "$SUDO_USER")/local.tidysafe.ingest" 2>/dev/null; launchctl bootout system/local.tidysafe.daemon 2>/dev/null
for _ in $(seq 1 60); do launchctl print system/local.tidysafe.daemon >/dev/null 2>&1 || break; sleep 1; done
rm -f "$AHOME/Library/LaunchAgents/local.tidysafe.ingest.plist" /Library/LaunchDaemons/local.tidysafe.daemon.plist /usr/local/bin/tidysafe
# The firewall rules (SPEC App. G): pf itself stays on until the next restart, with Apple's rules only.
launchctl bootout system/local.tidysafe.pf 2>/dev/null; pfctl -q -a com.apple/tidysafe -F all 2>/dev/null
rm -f /Library/LaunchDaemons/local.tidysafe.pf.plist /etc/pf.anchors/tidysafe
# The model server (SPEC App. K): its user, its copy of the model, its log
launchctl bootout system/local.tidysafe.llm 2>/dev/null
for _ in $(seq 1 60); do launchctl print system/local.tidysafe.llm >/dev/null 2>&1 || break; sleep 1; done
rm -f /Library/LaunchDaemons/local.tidysafe.llm.plist; rm -rf /usr/local/var/tidysafe-llm
dscl . -delete /Users/tidysafe-llm 2>/dev/null; dscl . -delete /Groups/tidysafe-llm 2>/dev/null
for p in sh.brew.ollama homebrew.mxcl.ollama; do
  f="$AHOME/Library/LaunchAgents/$p.plist"
  [ -f "$f.tidysafe" ] && mv "$f.tidysafe" "$f" && launchctl bootstrap "gui/$(id -u "$SUDO_USER")" "$f" 2>/dev/null
done
# The signing certificate of this Mac (C96)
security delete-keychain /usr/local/var/tidysafe-signing/signing.keychain-db 2>/dev/null; rm -rf /usr/local/var/tidysafe-signing
awk '/^  archive_folders:/{on=1;next} on&&/^    - /{sub(/^    - */,""); sub(/[ \t]+#.*$/,""); gsub(/^"|"$/,""); print; next} {on=0}' policy.yaml |
  while IFS= read -r d; do for a in "$READ_ACL" "$WRITE_ACL"; do chmod -R -a "$a,file_inherit,directory_inherit" "$ARCHIVE/$d" 2>/dev/null; done; done
chmod -a "$READ_ACL" "$ARCHIVE" 2>/dev/null
left=$(ls -leR "$ARCHIVE" 2>/dev/null | grep -c 'group:tidysafe'); echo "access entries left in the archive: $left"
[ -f "$ARCHIVE/.tidysafe-root" ] && chflags nouchg "$ARCHIVE/.tidysafe-root" && rm "$ARCHIVE/.tidysafe-root"
rmdir "$ARCHIVE/.tidysafe-probe" 2>/dev/null
rm -f /etc/ssh/sshd_config.d/tidysafe.conf /Users/tidysafe-tunnel/.ssh/authorized_keys # no way in for the PC any more
echo "Done. Your documents are unchanged. Documents may still be in $WORK (inbox, review)."
echo "By hand, if you want: remove tidysafe under Privacy & Security > Full Disk Access."

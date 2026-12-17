package pcsetup

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// FindHostKey returns the ssh-ed25519 key of host:port in a known_hosts file, in authorized_keys
// format (§20.3 step 3). Hashed names (|1|salt|hash) are compared with the salt of each line.
// A @revoked line for the host is an error; @cert-authority lines are ignored.
func FindHostKey(knownHosts []byte, host string, port int) (string, error) {
	addr := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	var found ssh.PublicKey
	for _, line := range bytes.Split(knownHosts, []byte("\n")) {
		marker, hosts, key, _, _, err := ssh.ParseKnownHosts(line)
		if err != nil || key == nil {
			continue // comments, blank or unreadable lines
		}
		if !matchesAny(hosts, addr) {
			continue
		}
		if marker == "revoked" {
			return "", errors.New("known_hosts marks a key of " + addr + " as revoked")
		}
		if marker == "" && key.Type() == ssh.KeyAlgoED25519 && found == nil {
			found = key
		}
	}
	if found == nil {
		return "", errors.New("no ssh-ed25519 key for " + addr + " in known_hosts")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(found))), nil
}

func matchesAny(hosts []string, addr string) bool {
	for _, h := range hosts {
		if h == addr || hashedMatch(h, addr) {
			return true
		}
	}
	return false
}

// hashedMatch checks a HashKnownHosts entry: |1|base64(salt)|base64(HMAC-SHA1(salt, addr)), the
// form knownhosts.HashHostname writes.
func hashedMatch(entry, addr string) bool {
	parts := strings.Split(entry, "|")
	if len(parts) != 4 || parts[0] != "" || parts[1] != "1" {
		return false
	}
	salt, err1 := base64.StdEncoding.DecodeString(parts[2])
	want, err2 := base64.StdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	m := hmac.New(sha1.New, salt)
	m.Write([]byte(addr))
	return hmac.Equal(m.Sum(nil), want)
}

// sameKey compares two keys in authorized_keys format, ignoring comments.
func sameKey(a, b string) bool {
	ka, _, _, _, err1 := ssh.ParseAuthorizedKey([]byte(a))
	kb, _, _, _, err2 := ssh.ParseAuthorizedKey([]byte(b))
	return err1 == nil && err2 == nil && bytes.Equal(ka.Marshal(), kb.Marshal())
}

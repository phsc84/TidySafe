package pcsetup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/phsc84/tidysafe/internal/pcapp"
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
		return "", ErrNoKnownHost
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

// errScanned ends the handshake once the host key is known.
// ErrNoKnownHost: known_hosts has no ssh-ed25519 key for the Mac (a PC set up after C112).
var ErrNoKnownHost = errors.New("no ssh-ed25519 key for the Mac in known_hosts")

var errScanned = errors.New("host key read")

// ScanHostKey returns the ssh-ed25519 host key the Mac presents in the SSH handshake, without
// logging in (§20.3 step 3, C81): the host key callback keeps the key and ends the handshake.
func ScanHostKey(ctx context.Context, addr string) (ssh.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	var key ssh.PublicKey
	cfg := &ssh.ClientConfig{
		Config:            pcapp.SSHAlgorithms(),
		User:              "tidysafe-tunnel",
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			key = k
			return errScanned
		},
	}
	_, _, _, err = ssh.NewClientConn(conn, addr, cfg)
	if key == nil {
		if err == nil {
			err = errors.New("no host key in the handshake")
		}
		return nil, err
	}
	return key, nil
}

// ReplaceKnownHost removes the ssh-ed25519 lines of host:port (in clear or hashed, without a
// marker) from a known_hosts file and appends one line with key (§20.3 step 3, C81). Other
// hosts, other key types and @revoked or @cert-authority lines are kept as they are.
func ReplaceKnownHost(knownHosts []byte, host string, port int, key ssh.PublicKey) []byte {
	addr := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	var out []byte
	for _, line := range bytes.SplitAfter(knownHosts, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		marker, hosts, k, _, _, err := ssh.ParseKnownHosts(line)
		if err == nil && k != nil && marker == "" && k.Type() == ssh.KeyAlgoED25519 && matchesAny(hosts, addr) {
			continue
		}
		out = append(out, line...)
		if !bytes.HasSuffix(line, []byte("\n")) {
			out = append(out, '\n')
		}
	}
	return append(out, knownhosts.Line([]string{addr}, key)+"\n"...)
}

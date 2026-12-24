package pcsetup

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// ScanHostKey reads the host key from the handshake and never logs in (C81).
func TestScanHostKey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
		t.Error("the scan tried to log in")
		return nil, nil
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		ssh.NewServerConn(c, cfg) // ends when the client gives up after the key
	}()
	k, err := ScanHostKey(context.Background(), ln.Addr().String())
	if err != nil || !bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) {
		t.Fatalf("got %v, %v", k, err)
	}
	if _, err := ScanHostKey(context.Background(), "127.0.0.1:1"); err == nil {
		t.Error("no server, no error")
	}
}

func TestReplaceKnownHost(t *testing.T) {
	newKey, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(hostKeyLine(t)))
	other := "other.example.org " + hostKeyLine(t)
	rsa := "10.10.10.10 ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQC7"
	kh := "# comment\n" + other + "\n" + "10.10.10.10 " + hostKeyLine(t) + "\n" + rsa + "\n[10.10.10.10]:2222 " + hostKeyLine(t)
	got := string(ReplaceKnownHost([]byte(kh), "10.10.10.10", 22, newKey))
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 5 || lines[0] != "# comment" || lines[1] != other || lines[2] != rsa || !strings.HasPrefix(lines[3], "[10.10.10.10]:2222 ") {
		t.Fatalf("got\n%s", got)
	}
	if k, err := FindHostKey([]byte(got), "10.10.10.10", 22); err != nil || !sameKey(k, string(ssh.MarshalAuthorizedKey(newKey))) {
		t.Errorf("new key not found: %v", err)
	}
}

// sameKey compares two keys in authorized_keys format, ignoring comments.
func sameKey(a, b string) bool {
	ka, _, _, _, err1 := ssh.ParseAuthorizedKey([]byte(a))
	kb, _, _, _, err2 := ssh.ParseAuthorizedKey([]byte(b))
	return err1 == nil && err2 == nil && bytes.Equal(ka.Marshal(), kb.Marshal())
}

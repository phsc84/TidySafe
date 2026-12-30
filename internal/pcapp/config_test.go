package pcapp

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func testHostKeyLine(t *testing.T) string {
	t.Helper()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func validConfig(t *testing.T) Config {
	c := DefaultConfig()
	c.Host, c.HostKey = "10.10.10.10", testHostKeyLine(t)
	return c
}

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	c := validConfig(t)
	c.ShowNotifications = false
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(path)
	if err != nil || got != c {
		t.Fatalf("got %+v, %v", got, err)
	}
	if c.UIAddr() != "127.0.0.1:8484" || c.SSHAddr() != "10.10.10.10:22" {
		t.Errorf("addresses %s %s", c.UIAddr(), c.SSHAddr())
	}
	// Missing keys get the defaults; a BOM (Notepad) is fine.
	got, err = ParseConfig([]byte("\ufeff{\"host\":\"mac.example.org\",\"host_key\":\"" + c.HostKey + "\"}"))
	if err != nil || got.UIPort != 8484 || got.PollIntervalSeconds != 10 || !got.OpenAtLogon {
		t.Fatalf("defaults: %+v, %v", got, err)
	}
}

func TestConfigErrorsNameTheKey(t *testing.T) {
	base := validConfig(t)
	other := testHostKeyLine(t)
	rsa := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQC7 x"
	cases := []struct {
		json string
		key  string
	}{
		{`{"host":"h","host_key":"` + base.HostKey + `","colour":1}`, "colour"},
		{`{"host":"h","host_key":"` + base.HostKey + `","ui_port":"8484"}`, "ui_port"},
		{`{"host":"h","host_key":"` + base.HostKey + `","ui_port":50000}`, "ui_port"},
		{`{"host":"h","host_key":"` + base.HostKey + `","ui_port":80}`, "ui_port"},
		{`{"host":"h","host_key":"` + base.HostKey + `","poll_interval_seconds":4}`, "poll_interval_seconds"},
		{`{"host":"h","host_key":"` + base.HostKey + `","ssh_port":0}`, "ssh_port"},
		{`{"host":"h","host_key":"` + base.HostKey + `","v":2}`, "v"},
		{`{"host":"h","host_key":"` + base.HostKey + `","admin_host":"-oProxyCommand=x"}`, "admin_host"},
		{`{"host":"h","host_key":"` + base.HostKey + `","offline_notify_after_seconds":5}`, "offline_notify_after_seconds"},
		{`{"host":"h; rm","host_key":"` + base.HostKey + `"}`, "host"},
		{`{"host":"h"}`, "host_key"},
		{`{"host":"h","host_key":"` + rsa + `"}`, "host_key"},
		{`{"host":"h","host_key":"` + other + ` trailing junk here"}`, ""}, // a comment is allowed
		{`{"host":"h","host_key":"` + base.HostKey + `"} {}`, "(file)"},
	}
	for _, c := range cases {
		_, err := ParseConfig([]byte(c.json))
		var ce *ConfigError
		if c.key == "" {
			if err != nil {
				t.Errorf("%s: unexpected %v", c.json, err)
			}
			continue
		}
		if !errors.As(err, &ce) || ce.Key != c.key {
			t.Errorf("%s: got %v, want key %s", c.json, err, c.key)
		}
	}
}

// fakeDPAPI stands for DPAPI: a blob from another "account" cannot be read.
type fakeDPAPI struct{ account byte }

func (f fakeDPAPI) Protect(p []byte) ([]byte, error) {
	out := append([]byte{'D', f.account}, p...)
	for i := 2; i < len(out); i++ {
		out[i] ^= 0x5a
	}
	return out, nil
}

func (f fakeDPAPI) Unprotect(b []byte) ([]byte, error) {
	if len(b) < 2 || b[0] != 'D' || b[1] != f.account {
		return nil, errors.New("the data is invalid")
	}
	out := append([]byte(nil), b[2:]...)
	for i := range out {
		out[i] ^= 0x5a
	}
	return out, nil
}

func TestKeyAndTokenAtRest(t *testing.T) {
	dir := t.TempDir()
	files := Files{Dir: dir}
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	p := fakeDPAPI{account: 1}
	if err := SaveKey(p, files.Key(), k); err != nil {
		t.Fatal(err)
	}
	blob, _ := os.ReadFile(files.Key())
	if bytes.Contains(blob, []byte("PRIVATE KEY")) || bytes.Contains(blob, k.Seed()) {
		t.Fatal("key.dpapi holds the key in clear text (D30)")
	}
	got, err := LoadKey(p, files.Key())
	if err != nil || !got.Equal(k) {
		t.Fatalf("LoadKey: %v", err)
	}
	if _, err := LoadKey(fakeDPAPI{account: 2}, files.Key()); !errors.Is(err, ErrUnreadable) {
		t.Errorf("another account: %v, want ErrUnreadable (§23.9 item 12)", err)
	}
	line, err := PublicLine(k, "tidysafe-pc@PC1")
	if err != nil || !strings.HasPrefix(line, "ssh-ed25519 AAAA") || !strings.HasSuffix(line, " tidysafe-pc@PC1") {
		t.Errorf("public line %q, %v", line, err)
	}

	tok := "ts_" + strings.Repeat("aB3-_", 5)
	if err := SaveToken(p, files.Token(), tok); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadToken(p, files.Token()); err != nil || got != tok {
		t.Errorf("LoadToken: %q %v", got, err)
	}
	if _, err := LoadToken(fakeDPAPI{account: 2}, files.Token()); !errors.Is(err, ErrUnreadable) {
		t.Errorf("token of another account: %v", err)
	}
	for _, bad := range []string{"", "ts_short", "xx_" + strings.Repeat("a", 30), "ts_" + strings.Repeat("a", 20) + " "} {
		if ValidToken(bad) || SaveToken(p, files.Token(), bad) == nil {
			t.Errorf("token %q accepted", bad)
		}
	}
}

func TestState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if _, ok := LoadState(path); ok {
		t.Fatal("missing state.json is a first run")
	}
	now := time.Date(2026, 12, 4, 13, 31, 8, 0, time.UTC)
	s := State{LastSeq: 1046, Attention: []string{"review_open"}, LastSummaryBalloon: now,
		LastCriticalBalloon: map[string]time.Time{"halted": now}}
	if err := SaveState(path, s); err != nil {
		t.Fatal(err)
	}
	got, ok := LoadState(path)
	if !ok || got.LastSeq != 1046 || !got.LastSummaryBalloon.Equal(now) || !got.LastCriticalBalloon["halted"].Equal(now) {
		t.Fatalf("got %+v", got)
	}
	os.WriteFile(path, []byte("{broken"), 0o600)
	if _, ok := LoadState(path); ok {
		t.Error("broken state.json must be a first run")
	}
}

func TestRotatingLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	l := NewRotatingLog(path, 100)
	for range 30 {
		l.Write([]byte("0123456789\n"))
	}
	l.Close()
	a, _ := os.Stat(path)
	b, err := os.Stat(path + ".1")
	if err != nil || a.Size() > 100 || b.Size() > 100 {
		t.Fatalf("sizes: %v %v %v", a, b, err)
	}
	if _, err := os.Stat(path + ".2"); err == nil {
		t.Error("more than two files")
	}
}

// The old default that setup wrote into every file counts as the new one; another value is a choice (C227).
func TestConfigOldPollInterval(t *testing.T) {
	for have, want := range map[int]int{120: 10, 90: 90, 5: 5} {
		c := DefaultConfig()
		c.Host, c.HostKey, c.PollIntervalSeconds = "h", testHostKeyLine(t), have
		path := t.TempDir() + "/config.json"
		if err := SaveConfig(path, c); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadConfig(path); err != nil || got.PollIntervalSeconds != want {
			t.Errorf("%d: %d %v, want %d", have, got.PollIntervalSeconds, err, want)
		}
	}
}

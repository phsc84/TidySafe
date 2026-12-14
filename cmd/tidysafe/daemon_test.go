package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// installation is a complete temporary installation that passes the startup checks (§6.7).
func installation(t *testing.T, bind string) (policy, root string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sock, err := os.MkdirTemp("/tmp", "tsd") // sun_path is limited to 104 bytes
	must(err)
	t.Cleanup(func() { os.RemoveAll(sock) })
	for _, d := range []string{"inbox", "review", "duplicates", "archive/.tidysafe-probe", "state", "rules/.git", "etc", "tools"} {
		must(os.MkdirAll(filepath.Join(root, d), 0o750))
	}
	for _, n := range []string{"pdfinfo", "pdftotext", "pdftoppm", "tesseract", "git", "sips"} {
		must(os.WriteFile(filepath.Join(root, "tools", n), []byte("#!/bin/sh\n"), 0o555))
	}
	must(os.WriteFile(filepath.Join(root, "archive", ".tidysafe-root"), []byte("00000000-0000-4000-8000-000000000000\n"), 0o640))
	must(os.WriteFile(filepath.Join(root, "rules", ".git", "config"), []byte("[core]\n\tbare = false\n"), 0o640))
	must(os.WriteFile(filepath.Join(root, "rules", "rules.yaml"), configs.RulesExample, 0o640))
	sf := filepath.Join(root, "state", "secrets.yaml")
	must(secrets.SetUIPassword(sf, os.Getuid(), []byte("correct horse battery")))
	_, err = secrets.NewAPIToken(sf, os.Getuid(), nil)
	must(err)

	src := strings.NewReplacer("/opt/homebrew/bin/", root+"/tools/", "/usr/bin/git", root+"/tools/git", "/usr/bin/sips", root+"/tools/sips",
		"/Volumes/Data/tidysafe/", root+"/", "/Volumes/Data/Archive", root+"/archive", "/Users/tidysafe/", root+"/",
		"/usr/local/etc/tidysafe/STOP", root+"/etc/STOP", "/usr/local/var/tidysafe/control.sock", sock+"/c.sock",
		"allowed_uids: [501]", fmt.Sprintf("allowed_uids: [%d]", os.Getuid()), "bind: 127.0.0.1:8484", "bind: "+bind,
		"  enabled: true\n  source:", "  enabled: false\n  source:").Replace(string(configs.PolicyExample))
	policy = filepath.Join(root, "etc", "policy.yaml")
	must(os.WriteFile(policy, []byte(src), 0o440))
	must(os.Chmod(filepath.Join(root, "etc"), 0o550)) // S6: not writable for the daemon user
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "etc"), 0o750) })
	return policy, root
}

// httpGet is a plain request: no package but llm may use an HTTP client (I11).
func httpGet(addr, path, auth string) string {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return ""
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n", path, addr)
	if auth != "" {
		fmt.Fprintf(c, "Authorization: Basic %s\r\n", base64.StdEncoding.EncodeToString([]byte(auth)))
	}
	io.WriteString(c, "\r\n")
	b, _ := io.ReadAll(c)
	return string(b)
}

// The whole daemon with its web UI: start, login, dashboard, refused second start, SIGTERM.
func TestDaemonServesUI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the daemon runs on macOS only (SPEC D7)")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	policy, root := installation(t, addr)
	var stderr bytes.Buffer
	if rc := cmdDaemon([]string{"--policy", policy}, &stderr); rc != exitError || !strings.Contains(stderr.String(), "address already in use") {
		t.Fatalf("port taken: %d %s", rc, stderr.String())
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "state", "audit")); len(entries) != 0 {
		t.Error("a daemon without its port must not write the journal")
	}
	ln.Close()

	done := make(chan int, 1)
	stderr.Reset()
	go func() { done <- cmdDaemon([]string{"--policy", policy}, &stderr) }()
	up := false
	for range 100 {
		if strings.HasPrefix(httpGet(addr, "/healthz", ""), "HTTP/1.1 200") {
			up = true
			break
		}
		select {
		case rc := <-done:
			t.Fatalf("daemon ended: %d %s", rc, stderr.String())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if !up {
		t.Fatal("the web UI does not answer")
	}
	if r := httpGet(addr, "/", ""); !strings.HasPrefix(r, "HTTP/1.1 401") {
		t.Errorf("without login: %.100s", r)
	}
	if r := httpGet(addr, "/", "admin:correct horse battery"); !strings.HasPrefix(r, "HTTP/1.1 200") || !strings.Contains(r, "Need your decision") {
		t.Errorf("dashboard: %.300s", r)
	}
	if self, err := os.FindProcess(os.Getpid()); err != nil || self.Signal(syscall.SIGTERM) != nil {
		t.Fatal("SIGTERM not sent")
	}
	select {
	case rc := <-done:
		if rc != exitOK {
			t.Errorf("SIGTERM: exit %d %s", rc, stderr.String())
		}
	case <-time.After(40 * time.Second):
		t.Fatal("the daemon does not stop")
	}
	if httpGet(addr, "/healthz", "") != "" {
		t.Error("the port is still open")
	}
}

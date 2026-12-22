package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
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
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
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

// editRulesOverSocket does what Edit rules… of the PC app does (§14.5, C132): rules get, a faulty and a
// correct rules put, the latter larger than the old request limit of 64 KiB.
func editRulesOverSocket(t *testing.T, policy, file string) {
	t.Helper()
	var out, errs bytes.Buffer
	if rc := cmdRulesEdit("get", []string{"--policy", policy}, nil, &out, &errs); rc != exitOK {
		t.Fatalf("rules get: %d %s", rc, errs.String())
	}
	var cur control.RulesSaveArgs
	if err := json.Unmarshal(out.Bytes(), &cur); err != nil || cur.Text != string(configs.RulesExample) || len(cur.Version) != 64 {
		t.Fatalf("rules get: %v %q", err, cur.Version)
	}
	put := func(text string) pipeline.RulesSaved {
		t.Helper()
		in, _ := json.Marshal(control.RulesSaveArgs{Text: text, Version: cur.Version})
		out.Reset()
		if rc := cmdRulesEdit("put", []string{"--policy", policy}, bytes.NewReader(in), &out, &errs); rc != exitOK {
			t.Fatalf("rules put: %d %s", rc, errs.String())
		}
		var s pipeline.RulesSaved
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := put(strings.Replace(cur.Text, "priority: 50", "prority: 50", 1)); len(s.Problems) == 0 || s.Problems[0].Line == 0 || strings.Contains(s.Problems[0].Text, "rules.Rule") {
		t.Errorf("faulty rules: %+v", s)
	}
	if b, _ := os.ReadFile(file); string(b) != cur.Text {
		t.Error("faulty rules were written")
	}
	next := strings.Replace(cur.Text, "priority: 50", "priority: 51", 1) + "# " + strings.Repeat("ü<", 40<<10) + "\n"
	if s := put(next); len(s.Problems) != 0 || s.Rules == 0 || s.Unchanged || len(s.Changed) != 1 {
		t.Errorf("correct rules: %+v", s)
	}
	if b, _ := os.ReadFile(file); string(b) != next {
		t.Error("the rules were not written")
	}
	errs.Reset()
	in, _ := json.Marshal(control.RulesSaveArgs{Text: cur.Text, Version: cur.Version}) // the version is an old one now
	if rc := cmdRulesEdit("put", []string{"--policy", policy}, bytes.NewReader(in), &out, &errs); rc != exitRefused || !strings.Contains(errs.String(), "changed meanwhile") {
		t.Errorf("old version: %d %s", rc, errs.String())
	}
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
	if r := httpGet(addr, "/", "admin:correct horse battery"); !strings.HasPrefix(r, "HTTP/1.1 200") || !strings.Contains(r, "Waiting for you") {
		t.Errorf("dashboard: %.300s", r)
	}
	editRulesOverSocket(t, policy, filepath.Join(root, "rules", "rules.yaml"))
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

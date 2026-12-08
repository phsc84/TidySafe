package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/journal"
)

// fakeOllama answers /api/tags and /api/chat and records the chat request.
func fakeOllama(t *testing.T) (url string, lastChat func() string) {
	t.Helper()
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"m:1b","model":"m:1b","digest":"d9"}]}`)
		case "/api/chat":
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			json.NewEncoder(w).Encode(map[string]any{"done": true, "done_reason": "stop", "prompt_eval_count": 10,
				"message": map[string]string{"content": `{"category":"rechnung","issuer":"Musterwerk Energie AG","document_date":"2026-11-03","doc_type":"invoice","amount":null,"confidence":0.9}`}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() string { return body }
}

func TestLLMCheckCategoriesFromPolicy(t *testing.T) {
	url, lastChat := fakeOllama(t)

	// Without --policy: the example policy's categories, sorted by precedence (§7.5).
	rc, out, stderr := runCLI("llm-check", "--endpoint", url, "--model", "m:1b")
	if rc != exitOK || !strings.Contains(out, "category: rechnung") || !strings.Contains(out, "digest d9") {
		t.Fatalf("llm-check: %d %q %q", rc, out, stderr)
	}
	if b := lastChat(); !before(b, "steuern", "versicherung", "kreditauszug", "kontoauszug", "rechnung") {
		t.Errorf("categories not sent in precedence order: %s", b)
	}

	// With --policy: categories and model from the policy; precedence changed there.
	src := strings.Replace(string(configs.PolicyExample), "    precedence: 90", "    precedence: 5", 1)
	src = strings.Replace(src, `    model: "choose-after-tidysafe-eval"`, `    model: "m:1b"`, 1)
	src = strings.Replace(src, "    endpoint: http://127.0.0.1:11434", "    endpoint: "+url, 1)
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	os.WriteFile(policy, []byte(src), 0o640)
	if rc, out, stderr := runCLI("llm-check", "--policy", policy); rc != exitOK {
		t.Fatalf("llm-check --policy: %d %q %q", rc, out, stderr)
	}
	if b := lastChat(); !before(b, "rechnung", "steuern") {
		t.Errorf("policy precedence not used (rechnung has 5 now): %s", b)
	}

	if rc, _, stderr := runCLI("llm-check", "--endpoint", url); rc != exitUsage || !strings.Contains(stderr, "--model is required") {
		t.Errorf("no model: %d %q", rc, stderr)
	}
	if rc, _, _ := runCLI("llm-check", "--endpoint", "http://10.10.10.10:11434", "--model", "x"); rc != exitUsage {
		t.Errorf("non-loopback endpoint: exit %d, want 2 (I11)", rc)
	}
}

func TestVerifyLogFromPolicy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the journal needs unix file locking (SPEC D7); run on the Mac")
	}
	state := t.TempDir()
	j, _, err := journal.Open(filepath.Join(state, "audit"), clock.NewFake(time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		j.Append(journal.Event{Event: "run_started", Actor: "daemon"})
	}
	j.Close()
	src := strings.ReplaceAll(string(configs.PolicyExample), "/Users/tidysafe/state", state)
	policy := filepath.Join(t.TempDir(), "policy.yaml")
	os.WriteFile(policy, []byte(src), 0o640)

	if rc, out, stderr := runCLI("verify-log", "--policy", policy); rc != exitOK || !strings.Contains(out, "OK: 3 records") {
		t.Errorf("verify-log --policy: %d %q %q", rc, out, stderr)
	}
	if rc, out, _ := runCLI("verify-log", "--audit-dir", filepath.Join(state, "audit")); rc != exitOK || !strings.Contains(out, "OK: 3 records") {
		t.Errorf("verify-log --audit-dir: %d %q", rc, out)
	}
	if rc, _, _ := runCLI("verify-log", "--policy", filepath.Join(state, "missing.yaml")); rc != exitError {
		t.Errorf("missing policy: exit %d, want 1", rc)
	}
}

// before reports whether all words occur in s, each first occurring after the previous one.
func before(s string, words ...string) bool {
	last := -1
	for _, w := range words {
		i := strings.Index(s, `"`+w+`"`)
		if i < 0 || i < last {
			return false
		}
		last = i
	}
	return true
}

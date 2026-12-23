package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Any file gives well-formed entries or an error, and no entry fits an invented token.
func FuzzLoad(f *testing.F) {
	f.Add("pc_tokens:\n  - { name: TEST-PC, sha256: \"" + strings.Repeat("a", 64) + "\", created: \"2026-12-01T08:00:00Z\" }\n")
	f.Add("")
	path := filepath.Join(f.TempDir(), "secrets.yaml")
	f.Fuzz(func(t *testing.T, s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Skip(err)
		}
		got, err := Load(path, os.Getuid())
		if err != nil {
			return
		}
		for _, p := range got.PCTokens {
			if !nameRE.MatchString(p.Name) || !hashRE.MatchString(p.SHA256) {
				t.Errorf("entry %+v", p)
			}
		}
		if _, ok := got.PC(TokenPrefix + "invented"); ok {
			t.Error("an invented token fits")
		}
	})
}

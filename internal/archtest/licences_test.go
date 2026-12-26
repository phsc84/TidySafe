package archtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReleaseHasLicences: a release has the licences of what is built in, and
// CI compares the list of them with the programs. go tool ci does that only
// in a project with scripts/licences.json.
func TestReleaseHasLicences(t *testing.T) {
	for file, want := range map[string][]string{
		"licences.json":     {"./cmd/"},
		"build-common.ps1":  {"THIRD_PARTY_LICENSES", "go tool licences write"},
		"build-release.ps1": {"New-Licenses"},
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", "scripts", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range want {
			if !strings.Contains(string(b), s) {
				t.Errorf("scripts/%s doesn't have %q", file, s)
			}
		}
	}
}

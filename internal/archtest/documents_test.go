package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var linkRE = regexp.MustCompile(`\]\(([^)#\s]+)(?:#[^)\s]*)?\)`)

// TestDocuments: the index names every document in docs, and no link in a
// document leads to a missing file (SPEC-docs section 5).
func TestDocuments(t *testing.T) {
	root := filepath.Join("..", "..")
	docs := filepath.Join(root, "docs")
	indexed := map[string]bool{"README.md": true}
	for _, link := range links(t, filepath.Join(docs, "README.md")) {
		indexed[link] = true
	}

	files, err := filepath.Glob(filepath.Join(root, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(docs, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		files = append(files, path)
		rel, err := filepath.Rel(docs, path)
		if err != nil {
			return err
		}
		if !indexed[filepath.ToSlash(rel)] {
			t.Errorf("docs/README.md does not name %s", filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		for _, link := range links(t, file) {
			if _, err := os.Stat(filepath.Join(filepath.Dir(file), filepath.FromSlash(link))); err != nil {
				t.Errorf("%s links to %s, which does not exist", filepath.ToSlash(file), link)
			}
		}
	}
}

// links returns the relative links of a document.
func links(t *testing.T, file string) []string {
	t.Helper()
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, m := range linkRE.FindAllStringSubmatch(string(text), -1) {
		if !strings.Contains(m[1], ":") {
			found = append(found, m[1])
		}
	}
	return found
}

// Appendix C of SPEC-mac is the example of the settings, word for word (C269).
func TestPolicyAppendix(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	if !strings.Contains(read("docs/SPEC-mac.md"), "```yaml\n"+read("configs/policy.example.yaml")+"```\n") {
		t.Error("Appendix C of docs/SPEC-mac.md is not configs/policy.example.yaml")
	}
}

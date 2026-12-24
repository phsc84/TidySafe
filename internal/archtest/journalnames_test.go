package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/journal/event"
)

// paths adds the names of all fields of a type, nested ones as "learned.payment".
func paths(t reflect.Type, prefix string, into map[string]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "":
			paths(f.Type, prefix, into)
		case name != "" && name != "-":
			into[prefix+name] = true
			paths(f.Type, prefix+name+".", into)
		}
	}
}

// Every field that SQL or the log reads by its name is one that some event has (RF-42): a typing error
// would otherwise only show as an empty value.
func TestNamesInQueries(t *testing.T) {
	known := map[string]bool{}
	for _, d := range event.All {
		paths(reflect.TypeOf(d), "", known)
	}
	readers := []*regexp.Regexp{
		regexp.MustCompile(`data\s*->>?\s*'(?:\$\.)?([a-z0-9_.]+)'`),
		regexp.MustCompile(`json_(?:extract|array_length|type)\([^()']*data\s*,\s*'\$\.([a-z0-9_.]+)'`),
		regexp.MustCompile(`\bd\.(?:str|list|place)\("([a-z0-9_]+)"\)`),
		regexp.MustCompile(`\bd\["([a-z0-9_]+)"\]`),
		regexp.MustCompile(`\.Data\["([a-z0-9_]+)"\]`),
	}
	untyped := regexp.MustCompile(`Data:\s*map\[string\]any\{\s*"`)
	found := 0
	err := filepath.WalkDir(filepath.Join("..", ".."), func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.Contains(filepath.ToSlash(p), "/testutil/") {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if untyped.Match(src) {
			t.Errorf("%s journals an event without a type of this package", p)
		}
		for _, re := range readers {
			for _, m := range re.FindAllSubmatch(src, -1) {
				found++
				if !known[string(m[1])] {
					t.Errorf("%s reads %q, which no event has", p, m[1])
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 100 {
		t.Errorf("only %d names found: do the patterns still fit?", found)
	}
}

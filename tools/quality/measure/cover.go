package measure

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// Profile holds the blocks of one or more coverage profiles. A block that
// one of them reached counts as reached: tests that skip on one system run
// on the other.
type Profile map[string]block

type block struct {
	statements int
	reached    bool
}

// Read adds a profile written by go test -coverprofile.
func (p Profile) Read(r io.Reader) error {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		var key string
		var statements int
		var count uint64
		if _, err := fmt.Sscan(line, &key, &statements, &count); err != nil {
			return fmt.Errorf("coverage profile: unexpected line %s: %w", strconv.Quote(line), err)
		}
		p[key] = block{statements, count > 0 || p[key].reached}
	}
	return sc.Err()
}

// Coverage is a number of statements and how many of them ran.
type Coverage struct {
	Statements int `json:"statements"`
	Reached    int `json:"reached"`
}

// Percent is 100 without statements: there is nothing left to test.
func (c Coverage) Percent() float64 {
	if c.Statements == 0 {
		return 100
	}
	return 100 * float64(c.Reached) / float64(c.Statements)
}

// Packages returns the coverage of each package, by its path in the module.
func (p Profile) Packages(module string) map[string]Coverage {
	out := map[string]Coverage{}
	for key, b := range p {
		file, _, _ := strings.Cut(key, ".go:")
		pkg := strings.TrimPrefix(strings.TrimPrefix(path.Dir(file), module), "/")
		c := out[pkg]
		c.Statements += b.statements
		if b.reached {
			c.Reached += b.statements
		}
		out[pkg] = c
	}
	return out
}

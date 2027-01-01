package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/phsc84/tidysafe/internal/yamltext"
)

// ErrInvalid marks a policy that failed decoding or validation. The old configuration stays
// active and config_rejected is logged (§7.4).
var ErrInvalid = errors.New("config: invalid policy")

// ValidationError lists every problem found, so the user can fix them in one pass.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return ErrInvalid.Error() + ":\n  - " + strings.Join(e.Problems, "\n  - ")
}

func (e *ValidationError) Unwrap() error { return ErrInvalid }

// Loaded is a validated policy with the data the journal and the fingerprint need.
type Loaded struct {
	Policy   *Policy
	SHA256   string   // policy_sha256: hex SHA-256 of the file bytes (§8.5, config_loaded)
	Warnings []string // accepted but noteworthy, e.g. an unknown mode treated as dry_run (I8)
}

// Load reads and validates the policy file. Ownership and mode are checked at startup (I6, §6.7).
func Load(path string) (*Loaded, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return Parse(data)
}

// Parse decodes and validates policy bytes.
func Parse(data []byte) (*Loaded, error) {
	p := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true) // unknown keys are errors (§7.1)
	if err := dec.Decode(&p); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &ValidationError{Problems: []string{"the policy is empty"}}
		}
		return nil, &ValidationError{Problems: []string{decodeProblem(err)}}
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, &ValidationError{Problems: []string{"the policy must be a single YAML document"}}
	}
	if line := strayMerge(data); line > 0 {
		return nil, &ValidationError{Problems: []string{fmt.Sprintf("yaml: line %d: << is not a value", line)}}
	}
	warnings, problems := validate(&p)
	if len(problems) > 0 {
		return nil, &ValidationError{Problems: problems}
	}
	sum := sha256.Sum256(data)
	return &Loaded{Policy: &p, SHA256: hex.EncodeToString(sum[:]), Warnings: warnings}, nil
}

// strayMerge returns the line of a << that stands as a value, 0 if there is none. The decoder takes it as no
// value, so the setting would keep its default without a word.
func strayMerge(data []byte) int {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil {
		return 0 // the strict decoding has found it already
	}
	var walk func(n *yaml.Node, value bool) int
	walk = func(n *yaml.Node, value bool) int {
		if value && n.Kind == yaml.ScalarNode && n.Tag == "!!merge" {
			return n.Line
		}
		for i, c := range n.Content {
			if line := walk(c, n.Kind != yaml.MappingNode || i%2 == 1); line > 0 {
				return line
			}
		}
		return 0
	}
	return walk(&doc, false)
}

func decodeProblem(err error) string {
	return "yaml: " + strings.Join(yamltext.Problems(err), "; ")
}

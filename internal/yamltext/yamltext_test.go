package yamltext

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v4"
)

// own names the line itself, as the durations of the policy and the match nodes of the rules do.
type own struct{}

func (*own) UnmarshalYAML(n *yaml.Node) error { return fmt.Errorf("line %d: not that", n.Line) }

// Each problem has one line in front: the one where the user has to look.
func TestProblems(t *testing.T) {
	type file struct {
		A int      `yaml:"a"`
		B bool     `yaml:"b"`
		L []string `yaml:"l"`
		O own      `yaml:"o"`
	}
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"two wrong values", "a: x\nb: 5\n", []string{"line 1: cannot construct !!str `x` into int", "line 2: cannot construct !!int `5` into bool"}},
		{"the line stands there once", "a: 1\no: x\n", []string{"line 2: not that"}},
		{"double key", "a: 1\nb: true\na: 2\n", []string{`line 3: mapping key "a" already defined at line 1`}},
		{"open bracket: where it begins", "a: 1\nl: [x, y\nb: true\n\n\n", []string{"line 2: did not find expected ',' or ']'"}},
		{"open quote: where it begins", "a: 1\nl:\n  - \"x\nb: true\n\n\n", []string{"line 3: found unexpected end of stream"}},
		{"indentation: where it goes wrong", "a: 1\nl:\n    - x\n  b: true\n", []string{"line 4: did not find expected key"}},
		{"unknown anchor", "a: 1\nb: *x\n", []string{"line 2: unknown anchor 'x' referenced"}},
	} {
		var f file
		err := yaml.Unmarshal([]byte(c.text), &f)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if got := Problems(fmt.Errorf("file: %w", err)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	if got := Problems(errors.New("yaml: something")); !reflect.DeepEqual(got, []string{"something"}) {
		t.Errorf("another error: %q", got)
	}
}

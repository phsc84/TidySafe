package rules

import (
	"strings"
	"testing"
)

// Messages of the YAML decoder in words (C130), with the line kept for the editor.
func TestPlainYAML(t *testing.T) {
	const head = "version: 1\nrules:\n  - id: r-0001\n    enabled: true\n    priority: 100\n    match: { field: text, contains: Strom }\n"
	for _, c := range []struct{ text, want string }{
		{head + "    set: { category: rechnung, issuer: Muster }\n    catgory: x\n",
			`line 8: "catgory" is not a field that can stand here; possible are id, enabled, priority, match, set, date, meta`},
		{head + "    set: { catgory: rechnung }\n", `"catgory" is not a field that can stand here; possible are category, issuer`},
		{strings.Replace(head, "enabled: true", "enabled: maybe", 1), `line 4: "maybe" does not fit here; expected is true or false`},
		{strings.Replace(head, "priority: 100", "priority: high", 1), `line 5: "high" does not fit here; expected is a whole number`},
		{"version: 1\nrules: none\n", `line 2: "none" does not fit here; expected is a list`},
		{"version: 1\nrules:\n  - id: r-0001\n    set: [a]\n", `line 4: a list does not fit here; expected is a group of fields`},
		{head + "    enabled: false\n", `line 7: "enabled" stands here twice; the first is in line 4`},
		{"version: 1\nrules: [\n", "this is not valid YAML; check indentation"},
		{"version: 1\nrules:\n  - id: r-0001\n   enabled: true\n", "this is not valid YAML; check indentation"},
		{"version: 1\nrules:\n\t- id: r-0001\n", "this is not valid YAML; check indentation"},
		{"version: 1\nrules: \"x\n", "this is not valid YAML; check indentation"},
	} {
		_, err := Parse([]byte(c.text), map[string]bool{"rechnung": true})
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "rules.") || strings.Contains(err.Error(), "!!") {
			t.Errorf("%q:\n got %v\nwant %s", c.text, err, c.want)
		}
	}
}

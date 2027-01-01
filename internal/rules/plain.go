package rules

import (
	"reflect"
	"regexp"
	"strings"
)

// The YAML decoder names Go types ("field catgory not found in type rules.Rule"). Edit rules… (C132)
// and the refusal on *Rules* show its messages to the user, so they are put in words here (C130).
// "line N:" at the start of a message stays: the editor reads the line from it (§14.5).

var (
	unknownFieldRE = regexp.MustCompile(`field (.+) not found in type rules\.(\w+)`)
	wrongTypeRE    = regexp.MustCompile("cannot construct !!(\\w+)(?: `(.*)`)? into (\\S+)")
	doubleKeyRE    = regexp.MustCompile(`mapping key (".*") already defined at line (\d+)`)
	syntaxRE       = regexp.MustCompile(`^((?:line \d+: )?)((?:did not find|could not find|found|mapping values|block|unknown anchor|unexpected|invalid) .*)$`)
)

// yamlTypes are the parts of the rules file with a fixed list of fields.
var yamlTypes = map[string]reflect.Type{"File": reflect.TypeFor[File](), "Rule": reflect.TypeFor[Rule](), "Set": reflect.TypeFor[Set](),
	"DateSpec": reflect.TypeFor[DateSpec](), "Meta": reflect.TypeFor[Meta]()}

func plainYAML(msg string) string {
	msg = unknownFieldRE.ReplaceAllStringFunc(msg, func(s string) string {
		m := unknownFieldRE.FindStringSubmatch(s)
		out := `"` + m[1] + `" is not a field that can stand here`
		if f := yamlFields(m[2]); f != "" {
			out += "; possible are " + f
		}
		return out
	})
	msg = wrongTypeRE.ReplaceAllStringFunc(msg, func(s string) string {
		m := wrongTypeRE.FindStringSubmatch(s)
		got := map[string]string{"seq": "a list", "map": "a group of fields"}[m[1]]
		if got == "" {
			got = `"` + m[2] + `"`
		}
		return got + " does not fit here; expected is " + expected(m[3])
	})
	msg = doubleKeyRE.ReplaceAllString(msg, "$1 stands here twice; the first is in line $2")
	return syntaxRE.ReplaceAllString(msg, "${1}this is not valid YAML; check indentation, quotes and brackets here and in the line above ($2)")
}

func yamlFields(name string) string {
	t, ok := yamlTypes[name]
	if !ok {
		return ""
	}
	var out []string
	for i := range t.NumField() {
		if tag, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ","); tag != "" && tag != "-" {
			out = append(out, tag)
		}
	}
	return strings.Join(out, ", ")
}

func expected(goType string) string {
	switch {
	case goType == "bool":
		return "true or false"
	case strings.HasPrefix(goType, "int") || strings.HasPrefix(goType, "uint"):
		return "a whole number"
	case strings.HasPrefix(goType, "[]"):
		return `a list (each entry starts with "- ")`
	case goType == "string":
		return "a text"
	}
	return "a group of fields (name: value)"
}

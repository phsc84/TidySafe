package measure

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var unreachable = regexp.MustCompile(`^(.+?):\d+:\d+: unreachable func: (.+)$`)

// Dead returns the functions that deadcode reports for every system, as
// "file function", without those that allowed matches: code for one system is
// always unreachable on the other.
func Dead(systems [][]string, allowed string) ([]string, error) {
	keep, err := regexp.Compile(allowed)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for i, lines := range systems {
		var names []string
		for _, line := range lines {
			if m := unreachable.FindStringSubmatch(line); m != nil {
				names = append(names, strings.ReplaceAll(filepath.ToSlash(m[1]), `\`, "/")+" "+m[2])
			} else {
				names = append(names, line)
			}
		}
		if i == 0 {
			out = append(out, names...)
			continue
		}
		out = slices.DeleteFunc(out, func(n string) bool { return !slices.Contains(names, n) })
	}
	return slices.DeleteFunc(out, func(n string) bool { return allowed != "" && keep.MatchString(n) }), nil
}

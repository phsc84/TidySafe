package pipeline

import (
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/phsc84/tidysafe/internal/extract"
)

// TestMain lets the test binary act as `tidysafe internal-exec` for the tool runner (§9.1);
// without this hook a tool call would start the test binary's own tests again.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "internal-exec" {
		os.Exit(internalExec(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func internalExec(args []string) int {
	var cpu, nofile int
	var fsize int64
	for len(args) >= 2 && args[0] != "--" {
		v, _ := strconv.ParseInt(args[1], 10, 64)
		switch args[0] {
		case "--cpu":
			cpu = int(v)
		case "--fsize":
			fsize = v
		case "--nofile":
			nofile = int(v)
		}
		args = args[2:]
	}
	if len(args) < 2 {
		return 2
	}
	fmt.Fprintln(os.Stderr, extract.ExecWithLimits(cpu, fsize, nofile, args[1], args[2:]))
	return 1
}

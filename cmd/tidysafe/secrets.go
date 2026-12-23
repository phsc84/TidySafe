package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// defaultPolicy is the installed policy (§6.2).
const defaultPolicy = "/usr/local/etc/tidysafe/policy.yaml"

const secretsUsage = "usage: tidysafe secrets set pc-token NAME | list | remove pc-token NAME [--policy PATH]"

// cmdSecrets implements `tidysafe secrets` (§6.5): the tokens of the paired PCs. It runs as the
// daemon user (sudo -u tidysafe), so the file is owned by tidysafe.
func cmdSecrets(args []string, stdout, stderr io.Writer) int {
	what, name := "", ""
	switch {
	case len(args) > 0 && args[0] == "list":
		what, args = "list", args[1:]
	case len(args) > 2 && (args[0] == "set" || args[0] == "remove") && args[1] == "pc-token":
		what, name, args = args[0], args[2], args[3:]
	}
	fs := flag.NewFlagSet("secrets", flag.ContinueOnError)
	fs.SetOutput(stderr)
	policy := fs.String("policy", defaultPolicy, "policy file")
	if what == "" || fs.Parse(args) != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, secretsUsage)
		return exitUsage
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "tidysafe secrets: %v\n", err)
		return exitError
	}
	loaded, err := config.Load(*policy)
	if err != nil {
		return fail(err)
	}
	path, owner := loaded.Policy.Secrets.File, os.Getuid()

	switch what {
	case "set":
		token, err := secrets.NewPCToken(path, owner, name, clock.System{}.Now(), nil)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stderr, "The token of %s is stored as a hash in %s. The PC app fetches it through the installer; it is not shown again.\n", name, path)
		fmt.Fprintln(stdout, token)
	case "remove":
		if err := secrets.RemovePCToken(path, owner, name); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "%s cannot use TidySafe any more.\n", name)
	case "list":
		f, err := secrets.Load(path, owner)
		if err != nil {
			return fail(err)
		}
		for _, t := range f.PCTokens {
			fmt.Fprintf(stdout, "%s  %s\n", t.Created, t.Name)
		}
	}
	return exitOK
}

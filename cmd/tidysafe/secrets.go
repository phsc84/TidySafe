package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// defaultPolicy is the installed policy (§6.2).
const defaultPolicy = "/usr/local/etc/tidysafe/policy.yaml"

// cmdSecrets implements `tidysafe secrets set ui-password|api-token [--policy PATH]` (§6.5).
// It runs as the daemon user (sudo -u tidysafe), so the file is owned by tidysafe.
func cmdSecrets(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	if len(args) < 2 || args[0] != "set" || (args[1] != "ui-password" && args[1] != "api-token") {
		fmt.Fprintln(stderr, "usage: tidysafe secrets set ui-password|api-token [--policy PATH]")
		return exitUsage
	}
	what := args[1]
	fs := flag.NewFlagSet("secrets set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	policy := fs.String("policy", defaultPolicy, "policy file")
	if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe secrets set ui-password|api-token [--policy PATH]")
		return exitUsage
	}
	loaded, err := config.Load(*policy)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe secrets: %v\n", err)
		return exitError
	}
	path := loaded.Policy.Secrets.File
	owner := os.Getuid()

	switch what {
	case "ui-password":
		fmt.Fprintf(stderr, "UI password: at least %d characters.\n", secrets.MinPasswordChars)
		pw, err := secrets.ReadPassword(stdin, stderr, "New UI password: ")
		if err == nil {
			err = secrets.SetUIPassword(path, owner, pw)
		}
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe secrets: %v\n", err)
			return exitError
		}
		fmt.Fprintf(stdout, "UI password stored in %s (active at the next start or reload).\n", path)
	case "api-token":
		token, err := secrets.NewAPIToken(path, owner, nil)
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe secrets: %v\n", err)
			return exitError
		}
		fmt.Fprintf(stderr, "API token stored as a hash in %s. The PC app (tidysafe-pc.exe setup) fetches it through the installer; it is not shown again.\n", path)
		fmt.Fprintln(stdout, token)
	}
	return exitOK
}

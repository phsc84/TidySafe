//go:build !windows

// Command tidysafe-pc is TidySafe's PC app; it runs on Windows only (D7, D29).
package main

import (
	"fmt"
	"os"
)

var version = "dev"

func main() {
	fmt.Fprintf(os.Stderr, "tidysafe-pc %s runs on Windows only (SPEC D7)\n", version)
	os.Exit(2)
}

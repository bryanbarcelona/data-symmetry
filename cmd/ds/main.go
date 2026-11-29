package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/bryanbarcelona/data-symmetry/internal/build"
	"github.com/bryanbarcelona/data-symmetry/internal/cachewhack"
	"github.com/bryanbarcelona/data-symmetry/internal/cli"
	"github.com/bryanbarcelona/data-symmetry/internal/dupekill"
	"github.com/bryanbarcelona/data-symmetry/internal/junksweep"
	"github.com/bryanbarcelona/data-symmetry/internal/twincheck"
	"github.com/spf13/cobra"
)

func main() {
	root := &cobra.Command{
		Use:   "ds",
		Short: "Data-Symmetry: compare, deduplicate and tidy file trees",
		Long: `Data-Symmetry: compare, deduplicate and tidy file trees.

Conventions shared by every command:
  - The report goes to stdout (or --out). Status, progress and prompts go
    to stderr, and only when it is a terminal; errors always do.
  - --json makes the report one JSON object (compact unless shown on a
    terminal); each command's --help lists its fields.
  - Commands that delete show their plan first and then ask once. --yes
    skips the question, --dry-run never applies, and without a terminal
    and without --yes nothing is applied.
  - Exit status: 0 success, 1 differences (twincheck only), 2 error,
    problems, or failed operations.`,
		Version:       build.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(junksweep.Cmd)
	root.AddCommand(twincheck.Cmd)
	root.AddCommand(dupekill.Cmd)
	root.AddCommand(cachewhack.Cmd)

	err := root.Execute()
	if err == nil {
		return
	}
	var exit *cli.ExitCodeError
	if errors.As(err, &exit) {
		if exit.Err != nil {
			fmt.Fprintln(os.Stderr, "Error:", exit.Err)
		}
		os.Exit(exit.Code)
	}
	fmt.Fprintln(os.Stderr, "Error:", err)
	os.Exit(cli.ExitError)
}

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

Reports go to stdout (or --out); status, progress and prompts go to stderr.
twincheck and dupekill accept --json for machine-readable output.`,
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

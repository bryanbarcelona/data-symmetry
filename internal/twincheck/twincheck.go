// Package twincheck implements `ds twincheck`: a read-only comparison of two
// directory trees that lists the files of each tree with no counterpart in
// the other.
package twincheck

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bryanbarcelona/data-symmetry/internal/build"
	"github.com/bryanbarcelona/data-symmetry/internal/cli"
	"github.com/bryanbarcelona/data-symmetry/internal/engine"
	"github.com/spf13/cobra"
)

type report struct {
	Tool           string           `json:"tool"`
	Command        string           `json:"command"`
	Version        string           `json:"version"`
	A              string           `json:"a"`
	B              string           `json:"b"`
	Match          engine.Strategy  `json:"match"`
	CaseSensitive  bool             `json:"case_sensitive"`
	PartialHash    bool             `json:"partial_hash"`
	FilesA         int              `json:"files_a"`
	FilesB         int              `json:"files_b"`
	SkippedA       int64            `json:"skipped_links_a"`
	SkippedB       int64            `json:"skipped_links_b"`
	OnlyInA        []string         `json:"only_in_a"`
	OnlyInB        []string         `json:"only_in_b"`
	Identical      bool             `json:"identical"`
	Problems       []engine.Problem `json:"problems"`
	ElapsedSeconds float64          `json:"elapsed_seconds"`
}

func resolveMatch(cmd *cobra.Command) (engine.Strategy, error) {
	f := cmd.Flags()
	match, _ := f.GetString("match")
	hash, _ := f.GetBool("hash")
	hashMode, _ := f.GetString("hash-mode")

	legacy := f.Changed("hash") || f.Changed("hash-mode")
	if f.Changed("match") && legacy {
		return "", fmt.Errorf("--match cannot be combined with --hash or --hash-mode")
	}
	switch {
	case f.Changed("hash-mode"):
		legacyModes := map[string]engine.Strategy{"off": engine.Path, "smart": engine.Smart, "strict": engine.Hash}
		s, ok := legacyModes[hashMode]
		if !ok {
			return "", fmt.Errorf("invalid --hash-mode %q (use: off, smart, strict)", hashMode)
		}
		return s, nil
	case hash:
		return engine.Smart, nil
	}
	return engine.ParseStrategy(match)
}

func resolveShow(cmd *cobra.Command) (string, error) {
	f := cmd.Flags()
	show, _ := f.GetString("show")
	if f.Changed("mode") {
		if f.Changed("show") {
			return "", fmt.Errorf("--mode is the old name of --show; use only --show")
		}
		mode, _ := f.GetString("mode")
		legacy := map[string]string{"all": "all", "missing_a": "only-b", "missing_b": "only-a"}
		s, ok := legacy[mode]
		if !ok {
			return "", fmt.Errorf("invalid --mode %q (use: all, missing_a, missing_b)", mode)
		}
		return s, nil
	}
	switch show {
	case "all", "only-a", "only-b":
		return show, nil
	}
	return "", fmt.Errorf("invalid --show %q (use: all, only-a, only-b)", show)
}

func run(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags()
	dirA, _ := f.GetString("a")
	dirB, _ := f.GetString("b")
	outPath, _ := f.GetString("out")
	asJSON, _ := f.GetBool("json")
	caseSensitive, _ := f.GetBool("case-sensitive")
	partial, _ := f.GetBool("partial-hash")
	unsafe, _ := f.GetBool("unsafe")
	threshold, _ := f.GetInt("threshold")
	workers, _ := f.GetInt("workers")

	if dirA == "" || dirB == "" {
		return fmt.Errorf("both -a and -b are required")
	}
	match, err := resolveMatch(cmd)
	if err != nil {
		return err
	}
	show, err := resolveShow(cmd)
	if err != nil {
		return err
	}
	if partial && !match.ReadsContent() {
		return fmt.Errorf("--partial-hash applies only to hash, path+hash and smart matching")
	}
	if unsafe && !partial {
		return fmt.Errorf("--unsafe requires --partial-hash")
	}
	if threshold < 0 || threshold > 64 {
		return fmt.Errorf("--threshold must be between 0 and 64")
	}

	log := os.Stderr
	problems := &engine.Problems{}
	opt := engine.Options{
		Workers:       workers,
		CaseSensitive: caseSensitive,
		Partial:       partial,
		SkipVerify:    unsafe,
		Threshold:     threshold,
		Progress:      cli.ProgressWriter(),
		Log:           log,
		Problems:      problems,
	}

	start := time.Now()
	cli.Printf(log, "Comparing with %s matching (case-sensitive: %v)\n", match, caseSensitive)
	treeA, err := engine.Walk(dirA, opt)
	if err != nil {
		return fmt.Errorf("tree A: %w", err)
	}
	cli.Printf(log, "Found %d files in %s\n", len(treeA.Files), treeA.Root)
	treeB, err := engine.Walk(dirB, opt)
	if err != nil {
		return fmt.Errorf("tree B: %w", err)
	}
	cli.Printf(log, "Found %d files in %s\n", len(treeB.Files), treeB.Root)

	pairs, err := engine.Cross(treeA.Files, treeB.Files, match, opt)
	if err != nil {
		return err
	}

	r := report{
		Tool: "ds", Command: "twincheck", Version: build.Version,
		A: treeA.Root, B: treeB.Root, Match: match,
		CaseSensitive: caseSensitive, PartialHash: partial,
		FilesA: len(treeA.Files), FilesB: len(treeB.Files),
		SkippedA: treeA.Skipped, SkippedB: treeB.Skipped,
		OnlyInA:  unmatchedRel(treeA.Files, pairs),
		OnlyInB:  unmatchedRel(treeB.Files, pairs),
		Problems: problems.List(),
	}
	r.Identical = len(r.OnlyInA) == 0 && len(r.OnlyInB) == 0
	r.ElapsedSeconds = time.Since(start).Seconds()

	w, closeOut, err := cli.Report(outPath)
	if err != nil {
		return err
	}
	if asJSON {
		err = cli.WriteJSON(w, r)
	} else {
		writeText(w, r, show)
	}
	if cerr := closeOut(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}

	if skipped := r.SkippedA + r.SkippedB; skipped > 0 {
		cli.Printf(log, "Skipped %d links, junctions or special files (never followed)\n", skipped)
	}
	cli.Printf(log, "Done in %v (read-only).\n", time.Since(start).Round(time.Millisecond))

	if len(r.Problems) > 0 {
		cli.Printf(log, "warning: %d problems; results may be incomplete\n", len(r.Problems))
		return cli.Exit(cli.ExitError)
	}
	differs := (show != "only-b" && len(r.OnlyInA) > 0) || (show != "only-a" && len(r.OnlyInB) > 0)
	if differs {
		return cli.Exit(cli.ExitDifferences)
	}
	return nil
}

func unmatchedRel(files []*engine.File, pairs map[*engine.File]*engine.File) []string {
	out := []string{}
	for _, f := range files {
		if _, ok := pairs[f]; !ok {
			out = append(out, f.Rel)
		}
	}
	return out // files are sorted by Rel
}

func writeText(w io.Writer, r report, show string) {
	section := func(title string, paths []string) {
		cli.Printf(w, "\n=== %s (%d) ===\n", title, len(paths))
		for _, p := range paths {
			cli.Println(w, p)
		}
	}
	switch show {
	case "only-a":
		section("Only in Tree A", r.OnlyInA)
	case "only-b":
		section("Only in Tree B", r.OnlyInB)
	default:
		if len(r.OnlyInA) > 0 {
			section("Only in Tree A", r.OnlyInA)
		}
		if len(r.OnlyInB) > 0 {
			section("Only in Tree B", r.OnlyInB)
		}
		if r.Identical {
			cli.Println(w, "No differences.")
		}
	}
	if len(r.Problems) > 0 {
		cli.Printf(w, "\n=== Problems (%d): results may be incomplete ===\n", len(r.Problems))
		for _, p := range r.Problems {
			cli.Printf(w, "%s: %s: %s\n", p.Op, p.Path, p.Error)
		}
	}
}

// Cmd is `ds twincheck` (alias `ds compare`).
var Cmd = &cobra.Command{
	Use:     "twincheck",
	Aliases: []string{"compare"},
	Short:   "Compare two directory trees (read-only)",
	Long: `Compare two directory trees and list the files of each tree that have no
counterpart in the other. Never modifies anything.

Match strategies (--match):
  path        same relative path
  path+size   same relative path and size (default)
  name+size   same file name and size, in any folder
  path+hash   same relative path and content
  hash        same content anywhere (catches renames and moves)
  smart       path+size, else same content anywhere
  pixel       same decoded pixels (images only)
  perceptual  visually similar within --threshold (images only)

JSON report (--json): a, b, match, case_sensitive, partial_hash, files_a,
files_b, skipped_links_a, skipped_links_b, only_in_a, only_in_b (paths
relative to their tree), identical, problems[{path, op, error}],
elapsed_seconds. --show affects the text report and the exit status only.

Exit status: 0 trees match, 1 differences found, 2 error or incomplete scan.`,
	Example: `  ds twincheck -a /backup -b /live
  ds twincheck -a /backup -b /live --match smart --json
  ds compare -a /old-phone -b /new-phone --match hash --partial-hash --show only-a`,
	Args: cobra.NoArgs,
	RunE: run,
}

func init() {
	f := Cmd.Flags()
	f.StringP("a", "a", "", "tree A (required)")
	f.StringP("b", "b", "", "tree B (required)")
	f.String("match", string(engine.PathSize), "match strategy (see above)")
	f.BoolP("hash", "H", false, "shorthand for --match smart")
	f.StringP("show", "s", "all", "what to list: all | only-a | only-b")
	f.StringP("out", "o", "", "write the report to this file instead of stdout")
	f.Bool("json", false, "write the report as JSON")
	f.Bool("case-sensitive", false, "compare paths case-sensitively (default: case-insensitive)")
	f.Bool("partial-hash", false, "hash 3x1 MB segments first, verify matches with a full hash (hash, path+hash, smart)")
	f.Bool("unsafe", false, "with --partial-hash: skip the full-hash verification")
	f.Int("threshold", 5, "perceptual: max Hamming distance (0-64); lower is stricter")
	f.Int("workers", engine.DefaultWorkers, "concurrent file readers")

	f.String("hash-mode", "", "")
	_ = f.MarkDeprecated("hash-mode", "use --match (off=path, smart=smart, strict=hash)")
	f.StringP("mode", "m", "", "")
	_ = f.MarkDeprecated("mode", "use --show (missing_a=only-b, missing_b=only-a)")
}

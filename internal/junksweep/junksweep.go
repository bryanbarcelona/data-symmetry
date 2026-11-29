// Package junksweep implements `ds junksweep`: find temporary and junk files
// (Office lock files, *.tmp, *.bak, Thumbs.db, ...) in a tree and delete them.
package junksweep

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bryanbarcelona/data-symmetry/internal/build"
	"github.com/bryanbarcelona/data-symmetry/internal/cli"
	"github.com/bryanbarcelona/data-symmetry/internal/engine"
	"github.com/spf13/cobra"
)

// pattern is one kind of junk file, matched case-insensitively on the name.
type pattern struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"` // prefix | suffix | exact
	Value  string `json:"value"`
	Reason string `json:"reason"`
}

// patterns are anchored (prefix, suffix or whole name), never substrings, so
// that e.g. "layout.tmpl" or "photo.bak.jpg" are not mistaken for junk.
var patterns = []pattern{
	{"office-owner", "prefix", "~$", "Microsoft Office owner/lock file"},
	{"word-temp", "prefix", "~wrl", "Microsoft Word temporary file"},
	{"libreoffice-lock", "prefix", ".~lock.", "LibreOffice lock file"},
	{"tmp", "suffix", ".tmp", "temporary file"},
	{"bak", "suffix", ".bak", "backup copy"},
	{"thumbs-db", "exact", "thumbs.db", "Windows thumbnail cache"},
	{"ds-store", "exact", ".ds_store", "macOS folder metadata"},
}

// match returns the first pattern that name matches, or nil.
func match(name string) *pattern {
	lower := strings.ToLower(name)
	for i := range patterns {
		p := &patterns[i]
		switch p.Kind {
		case "prefix":
			if strings.HasPrefix(lower, p.Value) {
				return p
			}
		case "suffix":
			if strings.HasSuffix(lower, p.Value) && len(lower) > len(p.Value) {
				return p
			}
		case "exact":
			if lower == p.Value {
				return p
			}
		}
	}
	return nil
}

type junkFile struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Pattern string `json:"pattern"`
	file    *engine.File
}

type outcome struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type results struct {
	Deleted []string  `json:"deleted"`
	Skipped []outcome `json:"skipped"`
	Failed  []outcome `json:"failed"`
}

type report struct {
	Tool           string           `json:"tool"`
	Command        string           `json:"command"`
	Version        string           `json:"version"`
	Root           string           `json:"root"`
	Patterns       []pattern        `json:"patterns"`
	FilesScanned   int              `json:"files_scanned"`
	Matches        []junkFile       `json:"matches"`
	MatchBytes     int64            `json:"match_bytes"`
	Applied        bool             `json:"applied"`
	NotAppliedWhy  string           `json:"not_applied_reason,omitempty"`
	Results        *results         `json:"results"`
	Problems       []engine.Problem `json:"problems"`
	ElapsedSeconds float64          `json:"elapsed_seconds"`
}

func run(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags()
	dir, _ := f.GetString("dir")
	outPath, _ := f.GetString("out")
	workers, _ := f.GetInt("workers")
	dryRun, _ := f.GetBool("dry-run")
	yes, _ := f.GetBool("yes")
	asJSON, _ := f.GetBool("json")
	if dir == "" {
		return fmt.Errorf("--dir is required")
	}

	log := os.Stderr
	start := time.Now()
	problems := &engine.Problems{}
	opt := engine.Options{Workers: workers, Progress: cli.ProgressWriter(), Log: log, Problems: problems}

	cli.Printf(log, "Scanning %s for junk files\n", dir)
	tree, err := engine.Walk(dir, opt)
	if err != nil {
		return err
	}
	r := report{
		Tool: "ds", Command: "junksweep", Version: build.Version,
		Root: tree.Root, Patterns: patterns, FilesScanned: len(tree.Files), Matches: []junkFile{},
	}
	for _, file := range tree.Files {
		if p := match(filepath.Base(file.Rel)); p != nil {
			r.Matches = append(r.Matches, junkFile{file.Abs, file.Size, p.Name, file})
			r.MatchBytes += file.Size
		}
	}
	cli.Printf(log, "Found %d junk files (%s) among %d files\n", len(r.Matches), cli.HumanBytes(r.MatchBytes), len(tree.Files))

	w, closeOut, err := cli.Report(outPath)
	if err != nil {
		return err
	}
	defer func() { _ = closeOut() }() // closed explicitly below; this covers early returns

	if !asJSON {
		writePlan(w, r)
	}
	where := ""
	if outPath != "" {
		where = " (listed in " + outPath + ")"
	}
	apply, why := cli.Decide(len(r.Matches), dryRun, yes, fmt.Sprintf("Delete %d junk files%s?", len(r.Matches), where))
	r.NotAppliedWhy = why
	if apply {
		r.Applied = true
		r.Results = deleteAll(r.Matches)
		cli.Printf(log, "Deleted %d, skipped %d, failed %d\n", len(r.Results.Deleted), len(r.Results.Skipped), len(r.Results.Failed))
		if !asJSON {
			writeResults(w, r.Results)
		}
	} else if !asJSON && why != "" {
		cli.Printf(w, "\nNot applied: %s\n", why)
	}

	r.Problems = problems.List()
	r.ElapsedSeconds = time.Since(start).Seconds()
	if asJSON {
		err = cli.WriteJSON(w, r)
	} else {
		writeProblems(w, r.Problems)
	}
	if cerr := closeOut(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	cli.Printf(log, "Done in %v.\n", time.Since(start).Round(time.Millisecond))
	if len(r.Problems) > 0 || (r.Results != nil && len(r.Results.Failed) > 0) {
		return cli.Exit(cli.ExitError)
	}
	return nil
}

// deleteAll removes each file after re-checking that it is unchanged since
// the scan; a file that is being written to is skipped, not deleted.
func deleteAll(files []junkFile) *results {
	res := &results{Deleted: []string{}, Skipped: []outcome{}, Failed: []outcome{}}
	for _, j := range files {
		if reason := changed(j.file); reason != "" {
			res.Skipped = append(res.Skipped, outcome{j.Path, reason})
			continue
		}
		if err := os.Remove(j.Path); err != nil {
			res.Failed = append(res.Failed, outcome{j.Path, err.Error()})
			continue
		}
		res.Deleted = append(res.Deleted, j.Path)
	}
	return res
}

func changed(f *engine.File) string {
	info, err := os.Lstat(f.Abs)
	switch {
	case err != nil:
		return "no longer readable: " + err.Error()
	case !info.Mode().IsRegular():
		return "no longer a regular file"
	case info.Size() != f.Size || !info.ModTime().Equal(f.ModTime):
		return "changed since scan"
	}
	return ""
}

func writePlan(w io.Writer, r report) {
	if len(r.Matches) == 0 {
		cli.Println(w, "No junk files found.")
		return
	}
	for _, m := range r.Matches {
		cli.Println(w, m.Path)
	}
	cli.Printf(w, "\nPlan: delete %d junk files (%s).\n", len(r.Matches), cli.HumanBytes(r.MatchBytes))
}

func writeResults(w io.Writer, res *results) {
	cli.Printf(w, "\n=== Results ===\nDeleted %d files\n", len(res.Deleted))
	for _, s := range res.Skipped {
		cli.Printf(w, "Skipped %s: %s\n", s.Path, s.Reason)
	}
	for _, f := range res.Failed {
		cli.Printf(w, "Failed %s: %s\n", f.Path, f.Reason)
	}
}

func writeProblems(w io.Writer, problems []engine.Problem) {
	if len(problems) == 0 {
		return
	}
	cli.Printf(w, "\n=== Problems (%d) ===\n", len(problems))
	for _, p := range problems {
		cli.Printf(w, "%s: %s: %s\n", p.Op, p.Path, p.Error)
	}
}

// Cmd is `ds junksweep`.
var Cmd = &cobra.Command{
	Use:   "junksweep",
	Short: "Find and delete temporary and junk files in a tree",
	Long: `Find temporary and junk files under --dir and delete them.

A file is junk when its name (case-insensitive) matches one of:
  ~$*          Microsoft Office owner/lock file  (office-owner)
  ~wrl*        Microsoft Word temporary file     (word-temp)
  .~lock.*     LibreOffice lock file             (libreoffice-lock)
  *.tmp        temporary file                    (tmp)
  *.bak        backup copy                       (bak)
  Thumbs.db    Windows thumbnail cache           (thumbs-db)
  .DS_Store    macOS folder metadata             (ds-store)
Patterns are anchored, so "layout.tmpl" or "photo.bak.jpg" never match.
Links, junctions and special files are never followed or deleted.

Safety: the list is always shown first. Nothing is deleted without a "y" at
the prompt or --yes; without a terminal and without --yes it is a dry run.
Each file is re-checked right before deletion and skipped if it changed
since the scan (e.g. an open document's lock file being rewritten).

JSON report (--json): root, patterns, files_scanned, matches[{path, size,
pattern}], match_bytes, applied, not_applied_reason, results{deleted,
skipped[{path, reason}], failed[{path, reason}]}, problems[{path, op,
error}], elapsed_seconds. results is null unless applied.

Exit status: 0 success, 2 error, problems, or failed deletions.`,
	Example: `  ds junksweep -d ~/Documents --dry-run
  ds junksweep -d D:\Projects --json --yes`,
	Args: cobra.NoArgs,
	RunE: run,
}

func init() {
	f := Cmd.Flags()
	f.StringP("dir", "d", "", "directory to scan (required)")
	f.Bool("dry-run", false, "only list the junk files")
	f.BoolP("yes", "y", false, "delete without prompting (for scripts and agents)")
	f.Bool("json", false, "write the report as JSON")
	f.StringP("out", "o", "", "write the report to this file instead of stdout")
	f.IntP("workers", "w", engine.DefaultWorkers, "concurrent directory readers")
}

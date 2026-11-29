// Package cachewhack implements `ds cachewhack`: find cache folders in fixed,
// per-OS system and user locations and delete (or empty) them.
package cachewhack

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bryanbarcelona/data-symmetry/internal/build"
	"github.com/bryanbarcelona/data-symmetry/internal/cli"
	"github.com/bryanbarcelona/data-symmetry/internal/engine"
	"github.com/spf13/cobra"
)

type scanRoot struct {
	Path     string `json:"path"`
	MaxDepth int    `json:"max_depth"` // 0 = unlimited, 1 = direct children only
}

// systemScanRoots are the places searched for cache folders on this OS.
// Nothing outside them is ever touched.
func systemScanRoots() []scanRoot {
	local, roaming := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")
	home, _ := os.UserHomeDir()
	join := func(base string, elem ...string) string {
		if base == "" {
			return "" // unset variable: skip the root, never fall back to a relative path
		}
		return filepath.Join(append([]string{base}, elem...)...)
	}
	var roots []scanRoot
	switch runtime.GOOS {
	case "windows":
		roots = []scanRoot{
			{local, 1}, // Tempzxpsign* lives here
			{join(os.Getenv("WINDIR"), "Temp"), 0},
			{join(local, "pip", "Cache"), 0},
			{join(local, "npm-cache"), 0},
			{join(local, "JetBrains"), 0},
			{join(local, "Microsoft", "Teams", "Cache"), 0},
			{join(local, "Google", "Chrome", "User Data"), 0},
			{join(local, "Microsoft", "Edge", "User Data"), 0},
			{join(roaming, "Code", "Cache"), 0},
			{join(roaming, "Adobe"), 0},
		}
	case "darwin":
		roots = []scanRoot{
			{"/Library/Caches/Adobe", 0},
			{join(home, "Library", "Caches"), 0},
		}
	case "linux":
		roots = []scanRoot{
			{"/tmp", 0},
			{"/var/tmp", 0},
			{join(home, ".cache"), 0},
		}
	}
	out := roots[:0]
	for _, r := range roots {
		if r.Path != "" {
			out = append(out, r)
		}
	}
	return out
}

// cachePatterns are matched (case-insensitively, as globs) against folder names.
var cachePatterns = []string{
	"cache", "*cache*", "glcache", "inetcache", "webcache",
	"cacheddata", "npm-cache", "pip",
	"consentoptions", "webkit", "code cache", "gpucache",
	"bluestacks", "pypa", "squirreltemp", "go", "go-build", "vcpkg",
	// Adobe / Photoshop temp folders
	"tempzxpsign*", "photoshop temp*", "adobetemp*", "bridgecache*",
}

// neverWhack are folder names that look like caches but hold installers or
// state that is expensive or unsafe to lose.
var neverWhack = []string{"package cache", "slstore"}

func matchCacheFolder(name string) bool {
	name = strings.ToLower(name)
	for _, n := range neverWhack {
		if name == n {
			return false
		}
	}
	for _, p := range cachePatterns {
		if matched, _ := filepath.Match(p, name); matched {
			return true
		}
	}
	return false
}

func depth(root, path string) int {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return 0
	}
	return len(strings.Split(rel, string(os.PathSeparator)))
}

// findWhackable returns the matching cache folders under roots. Matches are
// not descended into, links and junctions are never followed, and roots that
// cannot be read at all (often: needs admin) are returned separately.
func findWhackable(roots []scanRoot, problems *engine.Problems) (targets, unreadable []string) {
	for _, sr := range roots {
		info, err := os.Lstat(sr.Path)
		if err != nil || !info.IsDir() {
			continue // absent on this machine, or not a real directory
		}
		if matchCacheFolder(filepath.Base(sr.Path)) {
			targets = append(targets, sr.Path)
			continue
		}
		_ = filepath.WalkDir(sr.Path, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if path == sr.Path {
					unreadable = append(unreadable, path)
				} else {
					problems.Add(path, "read dir", err)
				}
				return nil
			}
			if !d.IsDir() {
				return nil
			}
			if sr.MaxDepth > 0 && depth(sr.Path, path) > sr.MaxDepth {
				return filepath.SkipDir
			}
			if path != sr.Path && matchCacheFolder(d.Name()) {
				targets = append(targets, path)
				return filepath.SkipDir
			}
			return nil
		})
	}
	return dedupe(targets), unreadable
}

// dedupe drops repeated targets and targets inside another target. Scan roots
// overlap (e.g. %LOCALAPPDATA% and %LOCALAPPDATA%\npm-cache), and a folder
// listed twice would be counted twice in the total.
func dedupe(paths []string) []string {
	sorted := slices.Clone(paths)
	slices.Sort(sorted)
	out := sorted[:0]
	for _, p := range sorted {
		if n := len(out); n > 0 {
			prev := out[n-1]
			if p == prev || strings.HasPrefix(p, prev+string(os.PathSeparator)) {
				continue
			}
		}
		out = append(out, p)
	}
	return out
}

// dirSize sums the regular files under path; unreadable parts are reported
// as an error but the partial total is still returned.
func dirSize(path string) (int64, error) {
	var size int64
	var firstErr error
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return nil
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size, firstErr
}

func emptyDir(path string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	var errs []string
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(path, e.Name())); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d entries not removed: %s", len(errs), errs[0])
	}
	return nil
}

type target struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	SizeError string `json:"size_error,omitempty"`
}

type outcome struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type results struct {
	Processed []string  `json:"processed"`
	Skipped   []outcome `json:"skipped"`
	Failed    []outcome `json:"failed"`
}

type report struct {
	Tool            string           `json:"tool"`
	Command         string           `json:"command"`
	Version         string           `json:"version"`
	OS              string           `json:"os"`
	Action          string           `json:"action"` // delete | empty
	ScanRoots       []scanRoot       `json:"scan_roots"`
	UnreadableRoots []string         `json:"unreadable_roots"`
	Targets         []target         `json:"targets"`
	TotalBytes      int64            `json:"total_bytes"`
	Applied         bool             `json:"applied"`
	NotAppliedWhy   string           `json:"not_applied_reason,omitempty"`
	Results         *results         `json:"results"`
	Problems        []engine.Problem `json:"problems"`
	ElapsedSeconds  float64          `json:"elapsed_seconds"`
}

func run(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags()
	empty, _ := f.GetBool("empty")
	dryRun, _ := f.GetBool("dry-run")
	yes, _ := f.GetBool("yes")
	asJSON, _ := f.GetBool("json")
	outPath, _ := f.GetString("out")

	log := os.Stderr
	start := time.Now()
	problems := &engine.Problems{}
	r := report{
		Tool: "ds", Command: "cachewhack", Version: build.Version, OS: runtime.GOOS,
		Action: "delete", ScanRoots: systemScanRoots(), UnreadableRoots: []string{}, Targets: []target{},
	}
	if empty {
		r.Action = "empty"
	}

	cli.Printf(log, "Searching %d locations for cache folders\n", len(r.ScanRoots))
	paths, unreadable := findWhackable(r.ScanRoots, problems)
	if unreadable != nil {
		r.UnreadableRoots = unreadable
	}
	for _, p := range paths {
		t := target{Path: p}
		size, err := dirSize(p)
		t.Size = size
		if err != nil {
			t.SizeError = err.Error()
		}
		r.Targets = append(r.Targets, t)
		r.TotalBytes += size
	}
	cli.Printf(log, "Found %d cache folders (%s)\n", len(r.Targets), cli.HumanBytes(r.TotalBytes))

	w, closeOut, err := cli.Report(outPath)
	if err != nil {
		return err
	}
	defer func() { _ = closeOut() }() // closed explicitly below; this covers early returns

	if !asJSON {
		writePlan(w, r)
	}
	verb := "Delete"
	if empty {
		verb = "Empty"
	}
	apply, why := cli.Decide(len(r.Targets), dryRun, yes,
		fmt.Sprintf("%s %d cache folders (%s)? This is irreversible.", verb, len(r.Targets), cli.HumanBytes(r.TotalBytes)))
	r.NotAppliedWhy = why
	if apply {
		r.Applied = true
		r.Results = whack(r.Targets, empty)
		cli.Printf(log, "Processed %d, skipped %d, failed %d\n", len(r.Results.Processed), len(r.Results.Skipped), len(r.Results.Failed))
		if !asJSON {
			writeResults(w, r.Results, verb)
		}
	} else if !asJSON && why != "" {
		cli.Printf(w, "\nNot applied: %s\n", why)
	}

	r.Problems = problems.List()
	r.ElapsedSeconds = time.Since(start).Seconds()
	if asJSON {
		err = cli.WriteJSON(w, r)
	} else if len(r.Problems) > 0 {
		cli.Printf(w, "\n=== Problems (%d) ===\n", len(r.Problems))
		for _, p := range r.Problems {
			cli.Printf(w, "%s: %s: %s\n", p.Op, p.Path, p.Error)
		}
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

// whack deletes or empties each target, re-checking first that it is still a
// real directory (not replaced by a link or junction since the scan).
func whack(targets []target, empty bool) *results {
	type result struct {
		skip, fail string
	}
	out := make([]result, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			info, err := os.Lstat(t.Path)
			if err != nil {
				out[i].skip = "no longer present: " + err.Error()
				return
			}
			if !info.IsDir() {
				out[i].skip = "no longer a real directory"
				return
			}
			if empty {
				err = emptyDir(t.Path)
			} else {
				err = os.RemoveAll(t.Path)
			}
			if err != nil {
				out[i].fail = err.Error() // often: files in use by a running program
			}
		}()
	}
	wg.Wait()

	res := &results{Processed: []string{}, Skipped: []outcome{}, Failed: []outcome{}}
	for i, o := range out {
		switch {
		case o.skip != "":
			res.Skipped = append(res.Skipped, outcome{targets[i].Path, o.skip})
		case o.fail != "":
			res.Failed = append(res.Failed, outcome{targets[i].Path, o.fail})
		default:
			res.Processed = append(res.Processed, targets[i].Path)
		}
	}
	return res
}

func writePlan(w io.Writer, r report) {
	for _, u := range r.UnreadableRoots {
		cli.Printf(w, "Not searched (no access): %s\n", u)
	}
	if len(r.Targets) == 0 {
		cli.Println(w, "No cache folders found.")
		return
	}
	for _, t := range r.Targets {
		note := ""
		if t.SizeError != "" {
			note = ", partly unreadable"
		}
		cli.Printf(w, "%s (%s%s)\n", t.Path, cli.HumanBytes(t.Size), note)
	}
	cli.Printf(w, "\nPlan: %s %d cache folders, about %s.\n", r.Action, len(r.Targets), cli.HumanBytes(r.TotalBytes))
}

func writeResults(w io.Writer, res *results, verb string) {
	past := map[string]string{"Delete": "Deleted", "Empty": "Emptied"}[verb]
	cli.Printf(w, "\n=== Results ===\n%s %d folders\n", past, len(res.Processed))
	for _, s := range res.Skipped {
		cli.Printf(w, "Skipped %s: %s\n", s.Path, s.Reason)
	}
	for _, f := range res.Failed {
		cli.Printf(w, "Failed %s: %s\n", f.Path, f.Reason)
	}
}

// Cmd is `ds cachewhack`.
var Cmd = &cobra.Command{
	Use:   "cachewhack",
	Short: "Find and delete application cache folders",
	Long: `Find cache folders of browsers, editors and package managers in fixed
system and user locations, and delete or (--empty) empty them. Nothing
outside these locations is touched, and nothing is searched that you name.

Searched locations:
  Windows  %LOCALAPPDATA% (direct children only), %WINDIR%\Temp,
           %LOCALAPPDATA%\{pip\Cache, npm-cache, JetBrains,
           Microsoft\Teams\Cache, Google\Chrome\User Data,
           Microsoft\Edge\User Data}, %APPDATA%\{Code\Cache, Adobe}
  macOS    /Library/Caches/Adobe, ~/Library/Caches
  Linux    /tmp, /var/tmp, ~/.cache
A folder is a cache when its name matches (case-insensitively) one of:
  cache, *cache*, glcache, inetcache, webcache, cacheddata, npm-cache, pip,
  consentoptions, webkit, code cache, gpucache, bluestacks, pypa,
  squirreltemp, go, go-build, vcpkg, tempzxpsign*, photoshop temp*,
  adobetemp*, bridgecache*
except "Package Cache" and "SLStore". A location whose own name matches
(e.g. ~/.cache) is whacked as a whole. Matches are not searched further, and
links and junctions are never followed.

Safety: the list is always shown first. Nothing is changed without a "y" at
the prompt or --yes; without a terminal and without --yes it is a dry run.
Close browsers and editors first: their caches in use fail to delete and
are reported.

JSON report (--json): os, action (delete | empty), scan_roots[{path,
max_depth}], unreadable_roots, targets[{path, size, size_error}],
total_bytes, applied, not_applied_reason, results{processed, skipped[{path,
reason}], failed[{path, reason}]}, problems[{path, op, error}],
elapsed_seconds. results is null unless applied.

Exit status: 0 success, 2 error, problems, or failed deletions.`,
	Example: `  ds cachewhack --dry-run
  ds cachewhack --empty
  ds cachewhack --json --yes`,
	Args: cobra.NoArgs,
	RunE: run,
}

func init() {
	f := Cmd.Flags()
	f.BoolP("empty", "e", false, "empty the cache folders instead of deleting them")
	f.Bool("dry-run", false, "only list the cache folders")
	f.BoolP("yes", "y", false, "apply without prompting (for scripts and agents)")
	f.Bool("json", false, "write the report as JSON")
	f.StringP("out", "o", "", "write the report to this file instead of stdout")

	f.BoolP("force", "f", false, "")
	_ = f.MarkDeprecated("force", "the plan is now always followed by a prompt; use --yes to skip it")
}

// Package dupekill implements `ds dupekill`: remove (or move away) files in
// cleanup trees that duplicate a file in a reference tree, or duplicates
// within a single tree.
package dupekill

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bryanbarcelona/data-symmetry/internal/build"
	"github.com/bryanbarcelona/data-symmetry/internal/cli"
	"github.com/bryanbarcelona/data-symmetry/internal/engine"
	"github.com/spf13/cobra"
)

type groupJSON struct {
	Reference  string   `json:"reference"`
	Size       int64    `json:"size"`
	Duplicates []string `json:"duplicates"`
}

type outcome struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type results struct {
	Processed   []string  `json:"processed"`
	Skipped     []outcome `json:"skipped"`
	Failed      []outcome `json:"failed"`
	RemovedDirs []string  `json:"removed_dirs"`
}

type report struct {
	Tool           string           `json:"tool"`
	Command        string           `json:"command"`
	Version        string           `json:"version"`
	Reference      *string          `json:"reference"` // null for single-tree dedupe
	Cleanup        []string         `json:"cleanup"`
	Match          engine.Strategy  `json:"match"`
	CaseSensitive  bool             `json:"case_sensitive"`
	PartialHash    bool             `json:"partial_hash"`
	Action         string           `json:"action"` // delete | move
	MoveTo         *string          `json:"move_to"`
	FilesScanned   int              `json:"files_scanned"`
	Groups         []groupJSON      `json:"groups"`
	DuplicateFiles int              `json:"duplicate_files"`
	DuplicateBytes int64            `json:"duplicate_bytes"`
	Applied        bool             `json:"applied"`
	NotAppliedWhy  string           `json:"not_applied_reason,omitempty"`
	Results        *results         `json:"results"`
	Problems       []engine.Problem `json:"problems"`
	ElapsedSeconds float64          `json:"elapsed_seconds"`
}

type options struct {
	reference     string
	cleanup       []string
	match         engine.Strategy
	moveTo        string
	keepEmptyDirs bool
	dryRun        bool
	yes           bool
	asJSON        bool
	outPath       string
	engine        engine.Options
}

func parseFlags(cmd *cobra.Command) (*options, error) {
	f := cmd.Flags()
	o := &options{}
	o.reference, _ = f.GetString("reference")
	o.cleanup, _ = f.GetStringSlice("cleanup")
	o.moveTo, _ = f.GetString("move-to")
	o.keepEmptyDirs, _ = f.GetBool("keep-empty-dirs")
	o.dryRun, _ = f.GetBool("dry-run")
	o.yes, _ = f.GetBool("yes")
	o.asJSON, _ = f.GetBool("json")
	o.outPath, _ = f.GetString("out")

	matchName, _ := f.GetString("match")
	if f.Changed("mode") {
		if f.Changed("match") {
			return nil, fmt.Errorf("--mode is the old name of --match; use only --match")
		}
		matchName, _ = f.GetString("mode")
	}
	match, err := engine.ParseStrategy(matchName)
	if err != nil {
		return nil, err
	}
	o.match = match

	caseSensitive, _ := f.GetBool("case-sensitive")
	if f.Changed("ignore-case") {
		if f.Changed("case-sensitive") {
			return nil, fmt.Errorf("--ignore-case is the old inverse of --case-sensitive; use only --case-sensitive")
		}
		ignoreCase, _ := f.GetBool("ignore-case")
		caseSensitive = !ignoreCase
	}
	partial, _ := f.GetBool("partial-hash")
	unsafe, _ := f.GetBool("unsafe")
	threshold, _ := f.GetInt("threshold")
	workers, _ := f.GetInt("workers")

	switch {
	case len(o.cleanup) == 0:
		return nil, fmt.Errorf("--cleanup is required (alone for single-tree dedupe, or with --reference)")
	case o.reference == "" && len(o.cleanup) > 1:
		return nil, fmt.Errorf("single-tree dedupe takes exactly one --cleanup directory")
	case o.dryRun && o.yes:
		return nil, fmt.Errorf("--dry-run and --yes are mutually exclusive")
	case match == engine.Smart:
		return nil, fmt.Errorf("smart matching is for twincheck; for dupekill use hash (or path+hash)")
	case partial && !match.ReadsContent():
		return nil, fmt.Errorf("--partial-hash applies only to hash and path+hash matching")
	case unsafe && !partial:
		return nil, fmt.Errorf("--unsafe requires --partial-hash")
	case threshold < 0 || threshold > 64:
		return nil, fmt.Errorf("--threshold must be between 0 and 64")
	}

	o.engine = engine.Options{
		Workers:       workers,
		CaseSensitive: caseSensitive,
		Partial:       partial,
		SkipVerify:    unsafe,
		Threshold:     threshold,
		Progress:      cli.ProgressWriter(),
		Log:           os.Stderr,
		Problems:      &engine.Problems{},
	}
	return o, nil
}

// canonical resolves a path to an absolute, symlink-free form for overlap
// checks. For a path that does not exist yet (a fresh --move-to), its
// deepest existing ancestor is resolved and the rest re-appended, so aliases
// such as macOS /var -> /private/var or Windows 8.3 short names still compare
// equal to the resolved scan roots.
func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	var rest []string
	for dir := abs; ; {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				real = filepath.Join(real, rest[i])
			}
			return real, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs, nil // nothing resolvable, not even the volume root
		}
		rest = append(rest, filepath.Base(dir))
		dir = parent
	}
}

// within reports whether child is parent or lies inside it.
func within(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkRoots refuses layouts where a file could be matched against itself
// or where moved duplicates would land inside a scanned tree.
func checkRoots(o *options) error {
	var roots []string
	if o.reference != "" {
		roots = append(roots, o.reference)
	}
	roots = append(roots, o.cleanup...)
	canon := make([]string, len(roots))
	for i, r := range roots {
		c, err := canonical(r)
		if err != nil {
			return err
		}
		canon[i] = c
	}
	for i := range canon {
		for j := i + 1; j < len(canon); j++ {
			if within(canon[i], canon[j]) || within(canon[j], canon[i]) {
				return fmt.Errorf("%s and %s overlap; reference and cleanup trees must be separate", roots[i], roots[j])
			}
		}
	}
	if o.moveTo != "" {
		dest, err := canonical(o.moveTo)
		if err != nil {
			return err
		}
		for i, c := range canon {
			if within(dest, c) {
				return fmt.Errorf("--move-to %s lies inside scanned tree %s; choose a folder outside it", o.moveTo, roots[i])
			}
		}
	}
	return nil
}

func run(cmd *cobra.Command, _ []string) error {
	o, err := parseFlags(cmd)
	if err != nil {
		return err
	}
	if err := checkRoots(o); err != nil {
		return err
	}
	log := os.Stderr
	start := time.Now()

	if o.match == engine.Path {
		cli.Println(log, "WARNING: 'path' matching treats files with the same relative path as duplicates")
		cli.Println(log, "         without comparing their content. Use it only for identical structures.")
	}
	cli.Printf(log, "Finding duplicates with %s matching (case-sensitive: %v)\n", o.match, o.engine.CaseSensitive)

	r := report{
		Tool: "ds", Command: "dupekill", Version: build.Version,
		Match: o.match, CaseSensitive: o.engine.CaseSensitive, PartialHash: o.engine.Partial,
		Action: "delete", Groups: []groupJSON{},
	}
	if o.moveTo != "" {
		r.Action = "move"
		dest, err := filepath.Abs(o.moveTo)
		if err != nil {
			return err
		}
		r.MoveTo = &dest
	}

	var groups []engine.Group
	var cleanupTrees []*engine.Tree
	if o.reference == "" {
		tree, err := engine.Walk(o.cleanup[0], o.engine)
		if err != nil {
			return err
		}
		cli.Printf(log, "Found %d files in %s\n", len(tree.Files), tree.Root)
		cleanupTrees = []*engine.Tree{tree}
		r.FilesScanned = len(tree.Files)
		if groups, err = engine.Internal(tree.Files, o.match, o.engine); err != nil {
			return err
		}
	} else {
		refTree, err := engine.Walk(o.reference, o.engine)
		if err != nil {
			return fmt.Errorf("reference: %w", err)
		}
		cli.Printf(log, "Found %d files in reference %s\n", len(refTree.Files), refTree.Root)
		r.Reference = &refTree.Root
		r.FilesScanned = len(refTree.Files)
		var cleanupFiles []*engine.File
		for _, c := range o.cleanup {
			tree, err := engine.Walk(c, o.engine)
			if err != nil {
				return fmt.Errorf("cleanup: %w", err)
			}
			cli.Printf(log, "Found %d files in cleanup %s\n", len(tree.Files), tree.Root)
			cleanupTrees = append(cleanupTrees, tree)
			cleanupFiles = append(cleanupFiles, tree.Files...)
			r.FilesScanned += len(tree.Files)
		}
		pairs, err := engine.Cross(refTree.Files, cleanupFiles, o.match, o.engine)
		if err != nil {
			return err
		}
		groups = engine.CrossGroups(cleanupFiles, pairs)
	}
	for _, t := range cleanupTrees {
		r.Cleanup = append(r.Cleanup, t.Root)
	}

	for _, g := range groups {
		gj := groupJSON{Reference: g.Reference.Abs, Size: g.Reference.Size, Duplicates: []string{}}
		for _, d := range g.Duplicates {
			gj.Duplicates = append(gj.Duplicates, d.Abs)
			r.DuplicateFiles++
			r.DuplicateBytes += d.Size
		}
		r.Groups = append(r.Groups, gj)
	}
	cli.Printf(log, "Found %d duplicate files (%s) in %d groups\n", r.DuplicateFiles, humanBytes(r.DuplicateBytes), len(groups))

	w, closeOut, err := cli.Report(o.outPath)
	if err != nil {
		return err
	}
	defer func() { _ = closeOut() }() // closed explicitly below; this covers early returns

	if !o.asJSON {
		writePlan(w, r)
	}

	apply, why := decide(o, r.DuplicateFiles)
	r.NotAppliedWhy = why
	if apply {
		res := applyGroups(groups, cleanupTrees, o, log)
		r.Applied = true
		r.Results = res
		if !o.asJSON {
			writeResults(w, res, r.Action)
		}
	} else if !o.asJSON && why != "" {
		cli.Printf(w, "\nNot applied: %s\n", why)
	}

	r.Problems = o.engine.Problems.List()
	r.ElapsedSeconds = time.Since(start).Seconds()
	if o.asJSON {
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

// decide returns whether to apply the plan, and if not, why.
func decide(o *options, n int) (bool, string) {
	verb := "Delete"
	if o.moveTo != "" {
		verb = "Move"
	}
	where := ""
	if o.outPath != "" {
		where = " (listed in " + o.outPath + ")"
	}
	return cli.Decide(n, o.dryRun, o.yes, fmt.Sprintf("%s %d duplicate files%s?", verb, n, where))
}

func applyGroups(groups []engine.Group, trees []*engine.Tree, o *options, log io.Writer) *results {
	res := &results{Processed: []string{}, Skipped: []outcome{}, Failed: []outcome{}, RemovedDirs: []string{}}
	labels := rootLabels(trees)
	touched := make(map[string]string) // parent dir -> its cleanup root

	for _, g := range groups {
		for _, d := range g.Duplicates {
			if reason := unsafeToRemove(g.Reference, d); reason != "" {
				res.Skipped = append(res.Skipped, outcome{d.Abs, reason})
				continue
			}
			var err error
			if o.moveTo != "" {
				dest := filepath.Join(o.moveTo, labels[d.Root], d.Rel)
				err = moveFile(d.Abs, dest)
			} else {
				err = os.Remove(d.Abs)
			}
			if err != nil {
				res.Failed = append(res.Failed, outcome{d.Abs, err.Error()})
				continue
			}
			res.Processed = append(res.Processed, d.Abs)
			touched[filepath.Dir(d.Abs)] = d.Root
		}
	}
	if !o.keepEmptyDirs {
		res.RemovedDirs = removeEmptiedDirs(touched)
	}
	cli.Printf(log, "Processed %d, skipped %d, failed %d; removed %d emptied directories\n",
		len(res.Processed), len(res.Skipped), len(res.Failed), len(res.RemovedDirs))
	return res
}

// unsafeToRemove re-checks a duplicate immediately before acting on it and
// returns a reason to leave it alone, or "" if removal is safe.
func unsafeToRemove(ref, dup *engine.File) string {
	refInfo, err := os.Stat(ref.Abs)
	if err != nil {
		return "reference no longer readable: " + err.Error()
	}
	if refInfo.Size() != ref.Size {
		return "reference changed since scan"
	}
	dupInfo, err := os.Stat(dup.Abs)
	if err != nil {
		return "no longer readable: " + err.Error()
	}
	if dupInfo.Size() != dup.Size || !dupInfo.ModTime().Equal(dup.ModTime) {
		return "changed since scan"
	}
	if os.SameFile(refInfo, dupInfo) {
		return "same file as reference (hard link or overlapping path)"
	}
	return ""
}

// rootLabels names each cleanup root's subfolder under --move-to, so moved
// files keep their relative paths and roots with equal names stay apart.
func rootLabels(trees []*engine.Tree) map[string]string {
	labels := make(map[string]string, len(trees))
	used := make(map[string]int)
	for _, t := range trees {
		base := filepath.Base(t.Root)
		base = strings.Trim(strings.TrimSuffix(base, ":"), `\/`)
		if base == "" || base == "." {
			base = strings.TrimSuffix(filepath.VolumeName(t.Root), ":")
		}
		if base == "" {
			base = "root"
		}
		used[base]++
		if used[base] > 1 {
			base = fmt.Sprintf("%s-%d", base, used[base])
		}
		labels[t.Root] = base
	}
	return labels
}

// moveFile moves src to dest without ever overwriting dest. When a rename is
// impossible (e.g. across volumes) it copies, verifies the copy's content,
// and only then removes the source.
func moveFile(src, dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("destination exists: %s", dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dest); err == nil {
		return nil
	}
	if err := copyFile(src, dest); err != nil {
		return err
	}
	srcSum, err := engine.HashFull(src)
	if err != nil {
		_ = os.Remove(dest) // keep the source; the copy is unverified
		return err
	}
	destSum, err := engine.HashFull(dest)
	if err != nil || destSum != srcSum {
		_ = os.Remove(dest) // keep the source; the copy is bad
		if err == nil {
			err = fmt.Errorf("copy verification failed for %s", dest)
		}
		return err
	}
	return os.Remove(src)
}

func copyFile(src, dest string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = out.Close()
			_ = os.Remove(dest) // never leave a partial copy behind
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dest, info.ModTime(), info.ModTime())
}

// removeEmptiedDirs removes directories this run emptied, walking up from
// each touched directory towards (never including) its cleanup root. It never
// touches directories that were already empty elsewhere in the tree.
func removeEmptiedDirs(touched map[string]string) []string {
	dirs := make([]string, 0, len(touched))
	for d := range touched {
		dirs = append(dirs, d)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	removed := []string{}
	for _, d := range dirs {
		root := touched[d]
		for d != root && within(d, root) {
			if err := os.Remove(d); err != nil { // fails unless empty
				break
			}
			removed = append(removed, d)
			d = filepath.Dir(d)
		}
	}
	sort.Strings(removed)
	return removed
}

func writePlan(w io.Writer, r report) {
	verb := "Delete"
	if r.Action == "move" {
		verb = "Move"
	}
	for i, g := range r.Groups {
		cli.Printf(w, "\nGroup %d:\n  Keep: %s\n", i+1, g.Reference)
		for _, d := range g.Duplicates {
			cli.Printf(w, "  %s: %s\n", verb, d)
		}
	}
	if len(r.Groups) == 0 {
		cli.Println(w, "No duplicates found.")
		return
	}
	cli.Printf(w, "\nPlan: %s %d duplicate files (%s) across %d groups.\n",
		strings.ToLower(verb), r.DuplicateFiles, humanBytes(r.DuplicateBytes), len(r.Groups))
}

func writeResults(w io.Writer, res *results, action string) {
	cli.Printf(w, "\n=== Results ===\n%sd %d files\n", capitalize(action), len(res.Processed))
	for _, s := range res.Skipped {
		cli.Printf(w, "Skipped %s: %s\n", s.Path, s.Reason)
	}
	for _, f := range res.Failed {
		cli.Printf(w, "Failed %s: %s\n", f.Path, f.Reason)
	}
	for _, d := range res.RemovedDirs {
		cli.Printf(w, "Removed empty directory %s\n", d)
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var humanBytes = cli.HumanBytes

// Cmd is `ds dupekill` (alias `ds dedupe`).
var Cmd = &cobra.Command{
	Use:     "dupekill",
	Aliases: []string{"dedupe"},
	Short:   "Delete or move duplicate files",
	Long: `Find duplicates and delete them or move them away.

With --reference, files in the --cleanup trees that duplicate a file in the
reference tree are removed; the reference tree is never modified. With
--cleanup alone, duplicates within that one tree are removed, keeping the
alphabetically first path of each group.

Match strategies (--match): what makes two files duplicates
  path        same relative path (no content check; identical layouts only)
  path+size   same relative path and size
  name+size   same file name and size, in any folder
  path+hash   same relative path and content
  hash        same content anywhere (default)
  pixel       same decoded pixels (images only; ignores metadata/encoding)
  perceptual  visually similar within --threshold (images only)

Safety: the plan is always shown first. Nothing is changed without a "y" at
the prompt or --yes; without a terminal and without --yes it is a dry run.
Overlapping trees are refused, and every file is re-checked (still present,
unchanged since the scan, not the reference itself) right before removal.
--move-to keeps relative paths and never overwrites; across volumes it
copies, verifies the copy's hash, then removes the original. Afterwards only
directories that this run emptied are removed (--keep-empty-dirs to keep).

JSON report (--json): reference (null for single-tree), cleanup, match,
case_sensitive, partial_hash, action (delete | move), move_to,
files_scanned, groups[{reference, size, duplicates}], duplicate_files,
duplicate_bytes, applied, not_applied_reason, results{processed,
skipped[{path, reason}], failed[{path, reason}], removed_dirs},
problems[{path, op, error}], elapsed_seconds. results is null unless
applied. Paths are absolute.

Exit status: 0 success, 2 error, problems, or failed operations.`,
	Example: `  ds dupekill --reference /master --cleanup /incoming --dry-run
  ds dupekill --reference /master --cleanup /incoming --json --yes
  ds dedupe --cleanup /photos --match pixel --move-to /trash/dupes`,
	Args: cobra.NoArgs,
	RunE: run,
}

func init() {
	f := Cmd.Flags()
	f.String("reference", "", "reference tree: files to keep, never modified")
	f.StringSlice("cleanup", nil, "tree to remove duplicates from (repeatable); alone for single-tree dedupe")
	f.String("match", string(engine.Hash), "match strategy (see above)")
	f.String("move-to", "", "move duplicates into this folder instead of deleting them")
	f.Bool("keep-empty-dirs", false, "keep directories emptied by this run")
	f.Bool("dry-run", false, "only report the plan")
	f.BoolP("yes", "y", false, "apply without prompting (for scripts and agents)")
	f.Bool("json", false, "write the report as JSON")
	f.StringP("out", "o", "", "write the report to this file instead of stdout")
	f.Bool("case-sensitive", false, "compare paths and names case-sensitively (default: case-insensitive)")
	f.Bool("partial-hash", false, "hash 3x1 MB segments first, verify matches with a full hash (hash, path+hash)")
	f.Bool("unsafe", false, "with --partial-hash: skip the full-hash verification")
	f.Int("threshold", 5, "perceptual: max Hamming distance (0-64); lower is stricter")
	f.Int("workers", engine.DefaultWorkers, "concurrent file readers")

	f.String("mode", "", "")
	_ = f.MarkDeprecated("mode", "use --match")
	f.Bool("ignore-case", true, "")
	_ = f.MarkDeprecated("ignore-case", "use --case-sensitive")
}

// Package cli holds conventions shared by the ds commands: exit codes,
// output routing and terminal detection.
//
// Output contract (relied on by scripts and agents):
//   - The report (text or --json) goes to stdout, or to --out.
//   - Status lines, progress bars and prompts go to stderr, and only when it
//     is a terminal; errors and deprecation notices always do.
//   - JSON is compact unless written to a terminal; empty optional fields
//     are omitted.
package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

// Exit codes, in the style of diff(1).
const (
	ExitOK          = 0 // success; for twincheck: the trees match
	ExitDifferences = 1 // twincheck only: the trees differ
	ExitError       = 2 // bad usage, fatal error, or completed with problems
)

// ExitCodeError carries a process exit code out of a command.
type ExitCodeError struct {
	Code int
	Err  error // nil when the report already said everything
}

func (e *ExitCodeError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit status %d", e.Code)
	}
	return e.Err.Error()
}

func (e *ExitCodeError) Unwrap() error { return e.Err }

// Exit returns an error that makes ds exit with code without printing more.
func Exit(code int) error {
	if code == ExitOK {
		return nil
	}
	return &ExitCodeError{Code: code}
}

// IsTerminal reports whether f is an interactive terminal.
func IsTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// ProgressWriter returns stderr when it is a terminal, else nil (no bars).
func ProgressWriter() io.Writer {
	if IsTerminal(os.Stderr) {
		return os.Stderr
	}
	return nil
}

// Report opens the report destination: the --out file if given, else stdout.
// The returned close function must be called when done.
func Report(outPath string) (io.Writer, func() error, error) {
	if outPath == "" {
		return os.Stdout, func() error { return nil }, nil
	}
	f, err := os.Create(outPath)
	if err != nil {
		return nil, nil, err
	}
	return f, f.Close, nil
}

// Status returns where status lines go: stderr when it is a terminal, else
// nowhere. Scripts and agents get only the report, deprecation notices and
// errors; status lines would only repeat what the report says.
func Status() io.Writer {
	if IsTerminal(os.Stderr) {
		return os.Stderr
	}
	return io.Discard
}

// Seconds rounds a duration to milliseconds, for reports.
func Seconds(d time.Duration) float64 { return d.Round(time.Millisecond).Seconds() }

// WriteJSON writes v as JSON followed by a newline: indented for a person at
// a terminal, compact (fewer bytes and tokens) for files, pipes and agents.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	if f, ok := w.(*os.File); ok && IsTerminal(f) {
		enc.SetIndent("", "  ")
	}
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// Decide returns whether to apply a destructive plan of n items, and if not,
// why. A dry run never applies; --yes applies without asking; otherwise the
// question is asked on stderr, and without a terminal to ask on nothing is
// applied.
func Decide(n int, dryRun, yes bool, question string) (bool, string) {
	switch {
	case n == 0:
		return false, ""
	case dryRun:
		return false, "dry run (--dry-run)"
	case yes:
		return true, ""
	case !IsTerminal(os.Stdin):
		return false, "stdin is not a terminal; re-run with --yes to apply"
	}
	Printf(os.Stderr, "\n%s [y/N]: ", question)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	if answer == "y" || answer == "yes" {
		return true, ""
	}
	return false, "declined at prompt"
}

// HumanBytes formats a byte count with binary units (KiB, MiB, ...).
func HumanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Println writes a line, ignoring errors (report/log writers are best-effort
// once opened; a failing stdout is reported by the final close).
func Println(w io.Writer, a ...any) { _, _ = fmt.Fprintln(w, a...) }

// Printf writes formatted text, ignoring errors like Println.
func Printf(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

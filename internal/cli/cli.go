// Package cli holds conventions shared by the ds commands: exit codes,
// output routing and terminal detection.
//
// Output contract (relied on by scripts and agents):
//   - The report (text or --json) goes to stdout, or to --out.
//   - Status lines, progress bars, warnings and prompts go to stderr.
//   - Progress bars only appear when stderr is a terminal.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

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

// WriteJSON writes v as indented JSON followed by a newline.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// Println writes a line, ignoring errors (report/log writers are best-effort
// once opened; a failing stdout is reported by the final close).
func Println(w io.Writer, a ...any) { _, _ = fmt.Fprintln(w, a...) }

// Printf writes formatted text, ignoring errors like Println.
func Printf(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

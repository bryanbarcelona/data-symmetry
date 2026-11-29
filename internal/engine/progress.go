package engine

import (
	"fmt"
	"io"

	"github.com/schollz/progressbar/v3"
)

// progress wraps a progress bar that may be disabled (nil writer).
type progress struct{ bar *progressbar.ProgressBar }

var barTheme = progressbar.Theme{
	Saucer:        "█",
	SaucerHead:    "█",
	SaucerPadding: "░",
	BarStart:      "|",
	BarEnd:        "|",
}

// newProgress returns a bar of total steps, or a spinner when total < 0.
func newProgress(w io.Writer, total int64, desc string) progress {
	if w == nil {
		return progress{}
	}
	opts := []progressbar.Option{
		progressbar.OptionSetDescription(desc),
		progressbar.OptionSetWriter(w),
		progressbar.OptionShowCount(),
		progressbar.OptionSetTheme(barTheme),
		progressbar.OptionOnCompletion(func() { fmt.Fprintln(w) }),
	}
	if total < 0 {
		opts = append(opts, progressbar.OptionSpinnerType(14))
	}
	return progress{bar: progressbar.NewOptions64(total, opts...)}
}

func (p progress) add(n int) {
	if p.bar != nil {
		_ = p.bar.Add(n) // a failed redraw is cosmetic
	}
}

func (p progress) done() {
	if p.bar != nil {
		_ = p.bar.Finish() // a failed redraw is cosmetic
	}
}

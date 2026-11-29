// Package engine is the shared core of twincheck and dupekill: one tree
// walker, one set of hashers and one matcher. The two commands differ only in
// what they do with a match: twincheck reports files without a counterpart,
// dupekill acts on files with one.
package engine

import (
	"io"
	"runtime"
	"sort"
	"sync"
	"time"
)

// File is one regular file found under a scanned root. Hashes are computed
// lazily and cached on the struct, so a file is never read twice for the same
// kind of hash within one run.
type File struct {
	Root    string // absolute root the file was found under
	Rel     string // path relative to Root, with OS separators
	Abs     string // absolute path
	Size    int64
	ModTime time.Time

	full, partial    [32]byte
	hasFull          bool
	hasPartial       bool
	contentFailed    bool
	probed, isImage  bool
	width, height    int
	pixel            [32]byte
	hasPixel         bool
	pixelFailed      bool
	perceptual       uint64
	hasPerceptual    bool
	perceptualFailed bool
}

// Problem is a non-fatal failure: an unreadable directory, a file that could
// not be hashed or decoded. Problems are always reported, never dropped,
// because a silently skipped subtree makes a comparison look cleaner than it is.
type Problem struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Error string `json:"error"`
}

// Problems collects Problem values from concurrent workers.
type Problems struct {
	mu   sync.Mutex
	list []Problem
}

// Add records a problem; a nil receiver discards it.
func (p *Problems) Add(path, op string, err error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.list = append(p.list, Problem{Path: path, Op: op, Error: err.Error()})
	p.mu.Unlock()
}

// List returns the recorded problems sorted by path, never nil.
func (p *Problems) List() []Problem {
	if p == nil {
		return []Problem{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := append([]Problem{}, p.list...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Op < out[j].Op
	})
	return out
}

// Options configure a walk or a match.
type Options struct {
	Workers       int       // concurrent readers; <=0 means DefaultWorkers
	CaseSensitive bool      // compare relative paths and names case-sensitively
	Partial       bool      // content hashing reads 3x1 MB segments first
	SkipVerify    bool      // with Partial: trust partial-hash matches (no full-hash verify)
	Threshold     int       // perceptual: max Hamming distance (0-64)
	Progress      io.Writer // progress bars; nil disables them
	Log           io.Writer // status lines; nil discards them
	Problems      *Problems // nil discards problems
}

// DefaultWorkers is the default number of concurrent file readers.
const DefaultWorkers = 32

func (o Options) workers() int {
	if o.Workers > 0 {
		return o.Workers
	}
	return DefaultWorkers
}

// imageWorkers bounds image decoding by CPU count: decoding is CPU-bound and
// each worker can hold a full decoded frame (hundreds of MB for large photos).
func (o Options) imageWorkers() int {
	return min(o.workers(), runtime.NumCPU())
}

func (o Options) log() io.Writer {
	if o.Log == nil {
		return io.Discard
	}
	return o.Log
}

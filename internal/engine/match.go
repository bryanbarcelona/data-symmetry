package engine

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Strategy decides when two files count as the same file.
type Strategy string

const (
	Path       Strategy = "path"       // same relative path
	PathSize   Strategy = "path+size"  // same relative path and size
	NameSize   Strategy = "name+size"  // same file name and size, any folder
	PathHash   Strategy = "path+hash"  // same relative path and content
	Hash       Strategy = "hash"       // same content, anywhere
	Smart      Strategy = "smart"      // path+size, else same content anywhere (cross-tree only)
	Pixel      Strategy = "pixel"      // same decoded pixels (images only)
	Perceptual Strategy = "perceptual" // visually similar within Threshold (images only)
)

// Strategies lists every strategy in help order.
var Strategies = []Strategy{Path, PathSize, NameSize, PathHash, Hash, Smart, Pixel, Perceptual}

var strategyAliases = map[string]Strategy{
	"filename+size":   NameSize,
	"pixel-hash":      Pixel,
	"perceptual-hash": Perceptual,
}

// ParseStrategy accepts a strategy name or one of its earlier spellings.
func ParseStrategy(s string) (Strategy, error) {
	if a, ok := strategyAliases[s]; ok {
		return a, nil
	}
	for _, st := range Strategies {
		if string(st) == s {
			return st, nil
		}
	}
	names := make([]string, len(Strategies))
	for i, st := range Strategies {
		names[i] = string(st)
	}
	return "", fmt.Errorf("unknown match strategy %q (use: %s)", s, strings.Join(names, ", "))
}

// ReadsContent reports whether the strategy hashes file bytes, which is
// where --partial-hash applies.
func (s Strategy) ReadsContent() bool { return s == Hash || s == PathHash || s == Smart }

// Group is one kept file and the files that duplicate it.
type Group struct {
	Reference  *File
	Duplicates []*File
}

// keyFn returns a file's match key, or ok=false if the file has none
// (for example a hash that could not be computed). Keyless files never match.
type keyFn func(*File) (string, bool)

func (o Options) fold(s string) string {
	if o.CaseSensitive {
		return s
	}
	return strings.ToLower(s)
}

func sizeStr(f *File) string { return strconv.FormatInt(f.Size, 10) }

func (o Options) pathKey(f *File) (string, bool) { return o.fold(f.Rel), true }

func (o Options) pathSizeKey(f *File) (string, bool) {
	return o.fold(f.Rel) + "\x00" + sizeStr(f), true
}

func (o Options) nameSizeKey(f *File) (string, bool) {
	return o.fold(filepath.Base(f.Rel)) + "\x00" + sizeStr(f), true
}

func noPrefix(*File) string { return "" }

// --- cross-tree -----------------------------------------------------------

// Cross pairs the files of two trees. For every file of a or b that has a
// counterpart in the other tree, the returned map holds that counterpart
// (the alphabetically first one when there are several).
func Cross(a, b []*File, s Strategy, opt Options) (map[*File]*File, error) {
	m := make(map[*File]*File)
	switch s {
	case Path:
		exactPair(a, b, opt.pathKey, m)
	case PathSize:
		exactPair(a, b, opt.pathSizeKey, m)
	case NameSize:
		exactPair(a, b, opt.nameSizeKey, m)
	case Hash:
		contentPair(a, b, noPrefix, opt, m)
	case PathHash:
		contentPair(a, b, func(f *File) string { return opt.fold(f.Rel) }, opt, m)
	case Smart:
		exactPair(a, b, opt.pathSizeKey, m)
		leftA, leftB := unmatched(a, m), unmatched(b, m)
		fmt.Fprintf(opt.log(), "Path+size matched all but %d/%d and %d/%d files; checking those by content\n",
			len(leftA), len(a), len(leftB), len(b))
		contentPair(leftA, b, noPrefix, opt, m)
		contentPair(leftB, a, noPrefix, opt, m)
	case Pixel:
		probeImages(join(a, b), opt)
		dims := func(f *File) (string, bool) {
			return fmt.Sprintf("%dx%d", f.width, f.height), f.isImage
		}
		ca, cb := refine(a, b, dims)
		fmt.Fprintf(opt.log(), "Dimension pre-filter: decoding %d/%d and %d/%d files\n", len(ca), len(a), len(cb), len(b))
		ensurePixel(join(ca, cb), opt)
		exactPair(ca, cb, pixelKey, m)
	case Perceptual:
		probeImages(join(a, b), opt)
		ia, ib := images(a), images(b)
		fmt.Fprintf(opt.log(), "%d/%d and %d/%d files are images\n", len(ia), len(a), len(ib), len(b))
		ensurePerceptual(join(ia, ib), opt)
		nearestPair(ia, ib, opt, m)
		nearestPair(ib, ia, opt, m)
	default:
		return nil, fmt.Errorf("unsupported strategy %q", s)
	}
	return m, nil
}

// CrossGroups turns a Cross result into duplicate groups: each file of
// cleanup with a counterpart in the reference tree, grouped by counterpart.
func CrossGroups(cleanup []*File, m map[*File]*File) []Group {
	byRef := make(map[*File]*Group)
	for _, f := range cleanup {
		ref, ok := m[f]
		if !ok {
			continue
		}
		g, ok := byRef[ref]
		if !ok {
			g = &Group{Reference: ref}
			byRef[ref] = g
		}
		g.Duplicates = append(g.Duplicates, f)
	}
	groups := make([]Group, 0, len(byRef))
	for _, g := range byRef {
		groups = append(groups, *g)
	}
	sortGroups(groups)
	return groups
}

// contentPair matches by prefix plus content through a cascade of
// increasingly expensive keys: size, then (optionally) partial hash, then
// full hash. Each stage only reads files that still have a candidate partner.
func contentPair(x, y []*File, prefix func(*File) string, opt Options, m map[*File]*File) {
	cx, cy := refine(x, y, sizeKeyWith(prefix))
	fmt.Fprintf(opt.log(), "Size pre-filter: hashing %d/%d and %d/%d files\n", len(cx), len(x), len(cy), len(y))
	final := fullKeyWith(prefix)
	if opt.Partial {
		ensurePartial(join(cx, cy), opt)
		pk := partialKeyWith(prefix)
		cx, cy = refine(cx, cy, pk)
		if opt.SkipVerify {
			final = pk
		} else {
			fmt.Fprintf(opt.log(), "Verifying %d partial-hash candidates with a full hash\n", len(cx)+len(cy))
			ensureFull(join(cx, cy), opt)
		}
	} else {
		ensureFull(join(cx, cy), opt)
	}
	exactPair(cx, cy, final, m)
}

// exactPair records, for each file of x and y, the alphabetically first
// file on the other side with the same key. Existing entries are kept.
func exactPair(x, y []*File, key keyFn, m map[*File]*File) {
	ix, iy := firstByKey(x, key), firstByKey(y, key)
	link := func(files []*File, other map[string]*File) {
		for _, f := range files {
			if _, done := m[f]; done {
				continue
			}
			if k, ok := key(f); ok {
				if c, ok := other[k]; ok {
					m[f] = c
				}
			}
		}
	}
	link(x, iy)
	link(y, ix)
}

func firstByKey(files []*File, key keyFn) map[string]*File {
	idx := make(map[string]*File, len(files))
	for _, f := range files {
		k, ok := key(f)
		if !ok {
			continue
		}
		if cur, seen := idx[k]; !seen || f.Abs < cur.Abs {
			idx[k] = f
		}
	}
	return idx
}

// refine keeps the files of x whose key occurs in y, and vice versa.
func refine(x, y []*File, key keyFn) (rx, ry []*File) {
	keys := func(files []*File) map[string]struct{} {
		s := make(map[string]struct{}, len(files))
		for _, f := range files {
			if k, ok := key(f); ok {
				s[k] = struct{}{}
			}
		}
		return s
	}
	kx, ky := keys(x), keys(y)
	keep := func(files []*File, other map[string]struct{}) []*File {
		var out []*File
		for _, f := range files {
			if k, ok := key(f); ok {
				if _, hit := other[k]; hit {
					out = append(out, f)
				}
			}
		}
		return out
	}
	return keep(x, ky), keep(y, kx)
}

// nearestPair links each file of x to its perceptually nearest file of y
// within opt.Threshold. Brute force: perceptual hashes cannot be indexed by
// exact key, and the comparison is a single popcount.
func nearestPair(x, y []*File, opt Options, m map[*File]*File) {
	var mu sync.Mutex
	parallel(x, opt.imageWorkers(), opt, "Matching images", func(f *File) {
		if !f.hasPerceptual {
			return
		}
		var best *File
		bestDist := 0
		for _, c := range y {
			if !c.hasPerceptual {
				continue
			}
			d := hamming(f.perceptual, c.perceptual)
			if best == nil || d < bestDist || (d == bestDist && c.Abs < best.Abs) {
				best, bestDist = c, d
			}
		}
		if best != nil && bestDist <= opt.Threshold {
			mu.Lock()
			if _, done := m[f]; !done {
				m[f] = best
			}
			mu.Unlock()
		}
	})
}

// --- single tree ----------------------------------------------------------

// Internal finds duplicates within one tree. In each group the
// alphabetically first absolute path is the Reference (kept).
func Internal(files []*File, s Strategy, opt Options) ([]Group, error) {
	switch s {
	case Path:
		return groupBy(files, opt.pathKey), nil
	case PathSize:
		return groupBy(files, opt.pathSizeKey), nil
	case NameSize:
		return groupBy(files, opt.nameSizeKey), nil
	case Hash:
		return contentGroups(files, noPrefix, opt), nil
	case PathHash:
		return contentGroups(files, func(f *File) string { return opt.fold(f.Rel) }, opt), nil
	case Pixel:
		probeImages(files, opt)
		c := refineSelf(files, func(f *File) (string, bool) {
			return fmt.Sprintf("%dx%d", f.width, f.height), f.isImage
		})
		fmt.Fprintf(opt.log(), "Dimension pre-filter: decoding %d/%d files\n", len(c), len(files))
		ensurePixel(c, opt)
		return groupBy(c, pixelKey), nil
	case Perceptual:
		probeImages(files, opt)
		imgs := images(files)
		fmt.Fprintf(opt.log(), "%d/%d files are images\n", len(imgs), len(files))
		ensurePerceptual(imgs, opt)
		return cluster(imgs, opt.Threshold), nil
	case Smart:
		return nil, fmt.Errorf("smart matching compares two trees; it does not apply within one tree")
	default:
		return nil, fmt.Errorf("unsupported strategy %q", s)
	}
}

func contentGroups(files []*File, prefix func(*File) string, opt Options) []Group {
	c := refineSelf(files, sizeKeyWith(prefix))
	fmt.Fprintf(opt.log(), "Size pre-filter: hashing %d/%d files\n", len(c), len(files))
	final := fullKeyWith(prefix)
	if opt.Partial {
		ensurePartial(c, opt)
		pk := partialKeyWith(prefix)
		c = refineSelf(c, pk)
		if opt.SkipVerify {
			final = pk
		} else {
			fmt.Fprintf(opt.log(), "Verifying %d partial-hash candidates with a full hash\n", len(c))
			ensureFull(c, opt)
		}
	} else {
		ensureFull(c, opt)
	}
	return groupBy(c, final)
}

// refineSelf keeps files whose key occurs at least twice.
func refineSelf(files []*File, key keyFn) []*File {
	count := make(map[string]int, len(files))
	for _, f := range files {
		if k, ok := key(f); ok {
			count[k]++
		}
	}
	var out []*File
	for _, f := range files {
		if k, ok := key(f); ok && count[k] >= 2 {
			out = append(out, f)
		}
	}
	return out
}

func groupBy(files []*File, key keyFn) []Group {
	buckets := make(map[string][]*File)
	for _, f := range files {
		if k, ok := key(f); ok {
			buckets[k] = append(buckets[k], f)
		}
	}
	var groups []Group
	for _, b := range buckets {
		if len(b) < 2 {
			continue
		}
		sort.Slice(b, func(i, j int) bool { return b[i].Abs < b[j].Abs })
		groups = append(groups, Group{Reference: b[0], Duplicates: b[1:]})
	}
	sortGroups(groups)
	return groups
}

// cluster greedily groups images by distance to each cluster's first
// (alphabetical) member.
func cluster(imgs []*File, threshold int) []Group {
	sorted := make([]*File, 0, len(imgs))
	for _, f := range imgs {
		if f.hasPerceptual {
			sorted = append(sorted, f)
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Abs < sorted[j].Abs })
	var clusters []*Group
	for _, f := range sorted {
		placed := false
		for _, g := range clusters {
			if hamming(f.perceptual, g.Reference.perceptual) <= threshold {
				g.Duplicates = append(g.Duplicates, f)
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, &Group{Reference: f})
		}
	}
	var groups []Group
	for _, g := range clusters {
		if len(g.Duplicates) > 0 {
			groups = append(groups, *g)
		}
	}
	sortGroups(groups)
	return groups
}

// --- helpers --------------------------------------------------------------

func sizeKeyWith(prefix func(*File) string) keyFn {
	return func(f *File) (string, bool) { return prefix(f) + "\x00" + sizeStr(f), true }
}

func fullKeyWith(prefix func(*File) string) keyFn {
	return func(f *File) (string, bool) {
		if !f.hasFull {
			return "", false
		}
		return prefix(f) + "\x00" + sizeStr(f) + "\x00" + string(f.full[:]), true
	}
}

// partialKeyWith keys on the partial hash, or on the full hash for files
// small enough to have been hashed in full. The tag keeps the two apart.
func partialKeyWith(prefix func(*File) string) keyFn {
	return func(f *File) (string, bool) {
		base := prefix(f) + "\x00" + sizeStr(f) + "\x00"
		switch {
		case f.hasPartial:
			return base + "p" + string(f.partial[:]), true
		case f.hasFull:
			return base + "f" + string(f.full[:]), true
		}
		return "", false
	}
}

func pixelKey(f *File) (string, bool) { return string(f.pixel[:]), f.hasPixel }

func images(files []*File) []*File {
	var out []*File
	for _, f := range files {
		if f.isImage {
			out = append(out, f)
		}
	}
	return out
}

func unmatched(files []*File, m map[*File]*File) []*File {
	var out []*File
	for _, f := range files {
		if _, ok := m[f]; !ok {
			out = append(out, f)
		}
	}
	return out
}

func join(x, y []*File) []*File {
	out := make([]*File, 0, len(x)+len(y))
	return append(append(out, x...), y...)
}

func sortGroups(groups []Group) {
	for _, g := range groups {
		sort.Slice(g.Duplicates, func(i, j int) bool { return g.Duplicates[i].Abs < g.Duplicates[j].Abs })
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Reference.Abs < groups[j].Reference.Abs })
}

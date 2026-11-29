package engine

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func walk(t *testing.T, root string, opt Options) []*File {
	t.Helper()
	tree, err := Walk(root, opt)
	if err != nil {
		t.Fatal(err)
	}
	return tree.Files
}

func unmatchedRels(files []*File, m map[*File]*File) []string {
	var out []string
	for _, f := range files {
		if _, ok := m[f]; !ok {
			out = append(out, filepath.ToSlash(f.Rel))
		}
	}
	sort.Strings(out)
	return out
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func cross(t *testing.T, a, b string, s Strategy, opt Options) ([]*File, []*File, map[*File]*File) {
	t.Helper()
	fa, fb := walk(t, a, opt), walk(t, b, opt)
	m, err := Cross(fa, fb, s, opt)
	if err != nil {
		t.Fatal(err)
	}
	return fa, fb, m
}

func TestWalkRejectsMissingOrFileRoot(t *testing.T) {
	dir := t.TempDir()
	if _, err := Walk(filepath.Join(dir, "nope"), Options{}); err == nil {
		t.Fatal("missing root: want error")
	}
	write(t, filepath.Join(dir, "f"), []byte("x"))
	if _, err := Walk(filepath.Join(dir, "f"), Options{}); err == nil {
		t.Fatal("file root: want error")
	}
}

func TestWalkListsNestedFilesSorted(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "b", "c", "deep.txt"), []byte("1"))
	write(t, filepath.Join(dir, "a.txt"), []byte("22"))
	files := walk(t, dir, Options{Workers: 1})
	var rels []string
	for _, f := range files {
		rels = append(rels, filepath.ToSlash(f.Rel))
		if f.Abs != filepath.Join(dir, f.Rel) {
			t.Fatalf("abs %s does not join root and rel", f.Abs)
		}
	}
	equal(t, rels, []string{"a.txt", "b/c/deep.txt"})
}

func TestPathSizeFlagsChangedFilesOnBothSides(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write(t, filepath.Join(a, "same.txt"), []byte("abc"))
	write(t, filepath.Join(b, "same.txt"), []byte("abc"))
	write(t, filepath.Join(a, "grew.txt"), []byte("abc"))
	write(t, filepath.Join(b, "grew.txt"), []byte("abcdef"))
	fa, fb, m := cross(t, a, b, PathSize, Options{})
	equal(t, unmatchedRels(fa, m), []string{"grew.txt"})
	equal(t, unmatchedRels(fb, m), []string{"grew.txt"})

	fa, fb, m = cross(t, a, b, Path, Options{})
	equal(t, unmatchedRels(fa, m), nil)
	equal(t, unmatchedRels(fb, m), nil)
}

func TestCaseFolding(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write(t, filepath.Join(a, "DCIM", "IMG_1.JPG"), []byte("x"))
	write(t, filepath.Join(b, "dcim", "img_1.jpg"), []byte("x"))
	fa, fb, m := cross(t, a, b, Path, Options{})
	equal(t, unmatchedRels(fa, m), nil)
	equal(t, unmatchedRels(fb, m), nil)
	if fa[0].Rel != filepath.Join("DCIM", "IMG_1.JPG") {
		t.Fatalf("original case must be kept for reporting and opening, got %s", fa[0].Rel)
	}
	fa, _, m = cross(t, a, b, Path, Options{CaseSensitive: true})
	equal(t, unmatchedRels(fa, m), []string{"DCIM/IMG_1.JPG"})
}

func TestCaseInsensitiveContentMatchOpensRealPaths(t *testing.T) {
	// Regression: the old twincheck lowercased paths before opening them,
	// which fails on case-sensitive filesystems.
	a, b := t.TempDir(), t.TempDir()
	write(t, filepath.Join(a, "Photos", "One.JPG"), []byte("content-1"))
	write(t, filepath.Join(b, "Moved", "Renamed.JPG"), []byte("content-1"))
	problems := &Problems{}
	fa, fb, m := cross(t, a, b, Smart, Options{Problems: problems})
	if p := problems.List(); len(p) != 0 {
		t.Fatalf("unexpected problems: %v", p)
	}
	equal(t, unmatchedRels(fa, m), nil)
	equal(t, unmatchedRels(fb, m), nil)
}

func TestSmartAndHash(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write(t, filepath.Join(a, "kept.txt"), []byte("kept"))
	write(t, filepath.Join(b, "kept.txt"), []byte("kept"))
	write(t, filepath.Join(a, "old-name.txt"), []byte("renamed"))
	write(t, filepath.Join(b, "sub", "new-name.txt"), []byte("renamed"))
	write(t, filepath.Join(a, "lost.txt"), []byte("lost"))
	write(t, filepath.Join(b, "extra.txt"), []byte("extra!"))
	for _, s := range []Strategy{Smart, Hash} {
		fa, fb, m := cross(t, a, b, s, Options{})
		equal(t, unmatchedRels(fa, m), []string{"lost.txt"})
		equal(t, unmatchedRels(fb, m), []string{"extra.txt"})
	}
	fa, fb, m := cross(t, a, b, PathHash, Options{})
	equal(t, unmatchedRels(fa, m), []string{"lost.txt", "old-name.txt"})
	equal(t, unmatchedRels(fb, m), []string{"extra.txt", "sub/new-name.txt"})
}

// bigPair returns two 4 MB buffers identical in the three sampled 1 MB
// segments but different in between.
func bigPair() ([]byte, []byte) {
	x := bytes.Repeat([]byte{7}, 4<<20)
	y := bytes.Clone(x)
	y[(1<<20)+10] = 9 // between header and centre segment
	return x, y
}

func TestPartialHashIsVerified(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	x, y := bigPair()
	write(t, filepath.Join(a, "big.bin"), x)
	write(t, filepath.Join(b, "big.bin"), y)

	fa, _, m := cross(t, a, b, Hash, Options{Partial: true})
	equal(t, unmatchedRels(fa, m), []string{"big.bin"})

	// Documented trade-off of --unsafe: segment-only matches are trusted.
	fa, _, m = cross(t, a, b, Hash, Options{Partial: true, SkipVerify: true})
	equal(t, unmatchedRels(fa, m), nil)
}

func TestInternalHashKeepsAlphabeticallyFirst(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "b.txt"), []byte("dup"))
	write(t, filepath.Join(dir, "a.txt"), []byte("dup"))
	write(t, filepath.Join(dir, "c", "c.txt"), []byte("dup"))
	write(t, filepath.Join(dir, "unique.txt"), []byte("one"))
	write(t, filepath.Join(dir, "samesize.txt"), []byte("ddd"))
	groups, err := Internal(walk(t, dir, Options{}), Hash, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Duplicates) != 2 {
		t.Fatalf("want one group of 3, got %+v", groups)
	}
	if filepath.Base(groups[0].Reference.Abs) != "a.txt" {
		t.Fatalf("reference should be a.txt, got %s", groups[0].Reference.Abs)
	}
}

func TestInternalPartialVerifySplitsGroups(t *testing.T) {
	dir := t.TempDir()
	x, y := bigPair()
	write(t, filepath.Join(dir, "x1.bin"), x)
	write(t, filepath.Join(dir, "x2.bin"), x)
	write(t, filepath.Join(dir, "y1.bin"), y)
	groups, err := Internal(walk(t, dir, Options{}), Hash, Options{Partial: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || len(groups[0].Duplicates) != 1 ||
		filepath.Base(groups[0].Duplicates[0].Abs) != "x2.bin" {
		t.Fatalf("want only x1/x2 grouped, got %+v", groups)
	}
}

func TestInternalRejectsSmart(t *testing.T) {
	if _, err := Internal(nil, Smart, Options{}); err == nil {
		t.Fatal("want error")
	}
}

func TestCrossGroupsUseFirstReference(t *testing.T) {
	ref, clean := t.TempDir(), t.TempDir()
	write(t, filepath.Join(ref, "z.txt"), []byte("same"))
	write(t, filepath.Join(ref, "a.txt"), []byte("same"))
	write(t, filepath.Join(clean, "1.txt"), []byte("same"))
	write(t, filepath.Join(clean, "2.txt"), []byte("same"))
	write(t, filepath.Join(clean, "3.txt"), []byte("diff"))
	fr, fc, m := cross(t, ref, clean, Hash, Options{})
	_ = fr
	groups := CrossGroups(fc, m)
	if len(groups) != 1 || filepath.Base(groups[0].Reference.Abs) != "a.txt" || len(groups[0].Duplicates) != 2 {
		t.Fatalf("unexpected groups %+v", groups)
	}
}

func gradient(w, h int, invert bool) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8(x * 255 / w)
			if invert {
				v = 255 - v
			}
			img.Set(x, y, color.NRGBA{v, uint8(y * 255 / h), 128, 255})
		}
	}
	return img
}

func writePNG(t *testing.T, path string, img image.Image, level png.CompressionLevel) {
	t.Helper()
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: level}).Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	write(t, path, buf.Bytes())
}

func TestPixelMatchesReencodedImages(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	img := gradient(64, 48, false)
	writePNG(t, filepath.Join(a, "pic.png"), img, png.NoCompression)
	writePNG(t, filepath.Join(b, "copy.png"), img, png.BestCompression)
	writePNG(t, filepath.Join(b, "other.png"), gradient(64, 48, true), png.DefaultCompression)
	write(t, filepath.Join(b, "notes.txt"), []byte("not an image"))
	fa, fb, m := cross(t, a, b, Pixel, Options{})
	equal(t, unmatchedRels(fa, m), nil)
	equal(t, unmatchedRels(fb, m), []string{"notes.txt", "other.png"})
}

func TestPerceptualMatchesResizedImages(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writePNG(t, filepath.Join(a, "pic.png"), gradient(256, 192, false), png.DefaultCompression)
	writePNG(t, filepath.Join(b, "small.png"), gradient(64, 48, false), png.DefaultCompression)
	writePNG(t, filepath.Join(b, "other.png"), gradient(64, 48, true), png.DefaultCompression)
	fa, fb, m := cross(t, a, b, Perceptual, Options{Threshold: 5})
	equal(t, unmatchedRels(fa, m), nil)
	equal(t, unmatchedRels(fb, m), []string{"other.png"})
}

func TestParseStrategyAliases(t *testing.T) {
	for in, want := range map[string]Strategy{
		"hash": Hash, "filename+size": NameSize, "pixel-hash": Pixel, "perceptual-hash": Perceptual,
	} {
		got, err := ParseStrategy(in)
		if err != nil || got != want {
			t.Fatalf("%s: got %s, %v", in, got, err)
		}
	}
	if _, err := ParseStrategy("nope"); err == nil {
		t.Fatal("want error")
	}
}

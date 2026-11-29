package dupekill

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bryanbarcelona/data-symmetry/internal/engine"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestCheckRootsRefusesOverlap(t *testing.T) {
	dir := t.TempDir()
	ref := filepath.Join(dir, "ref")
	inside := filepath.Join(ref, "sub")
	other := filepath.Join(dir, "other")
	for _, p := range []string{inside, other} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		o    options
		ok   bool
	}{
		{"separate", options{reference: ref, cleanup: []string{other}}, true},
		{"same", options{reference: ref, cleanup: []string{ref}}, false},
		{"cleanup inside reference", options{reference: ref, cleanup: []string{inside}}, false},
		{"reference inside cleanup", options{reference: inside, cleanup: []string{ref}}, false},
		{"cleanups overlap", options{reference: other, cleanup: []string{ref, inside}}, false},
		{"move-to inside reference", options{reference: other, cleanup: []string{inside}, moveTo: filepath.Join(other, "dupes")}, false},
		{"move-to inside cleanup", options{cleanup: []string{other}, moveTo: filepath.Join(other, "dupes")}, false},
		{"move-to outside", options{cleanup: []string{other}, moveTo: filepath.Join(dir, "dupes")}, true},
		{"sibling with shared prefix", options{reference: ref, cleanup: []string{ref + "2"}}, true},
	}
	for _, c := range cases {
		err := checkRoots(&c.o)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestCanonicalResolvesMissingPathThroughExistingAncestor(t *testing.T) {
	dir := t.TempDir() // aliased on macOS (/var) and Windows runners (8.3 names)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := canonical(filepath.Join(dir, "missing", "deeper"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(real, "missing", "deeper"); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestUnsafeToRemove(t *testing.T) {
	dir := t.TempDir()
	ref := filepath.Join(dir, "ref.txt")
	dup := filepath.Join(dir, "dup.txt")
	write(t, ref, "same")
	write(t, dup, "same")
	scan := func(p string) *engine.File {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return &engine.File{Abs: p, Size: info.Size(), ModTime: info.ModTime()}
	}
	r, d := scan(ref), scan(dup)
	if reason := unsafeToRemove(r, d); reason != "" {
		t.Fatalf("expected safe, got %q", reason)
	}
	if reason := unsafeToRemove(r, r); reason == "" {
		t.Fatal("a file must never be removed as a duplicate of itself")
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(dup, later, later); err != nil {
		t.Fatal(err)
	}
	if reason := unsafeToRemove(r, d); reason == "" {
		t.Fatal("a file changed since the scan must be skipped")
	}
	if err := os.Remove(ref); err != nil {
		t.Fatal(err)
	}
	if reason := unsafeToRemove(r, scan(dup)); reason == "" {
		t.Fatal("must not remove a duplicate whose reference is gone")
	}
}

func TestMoveFileNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dest := filepath.Join(dir, "out", "nested", "src.txt")
	write(t, src, "payload")
	if err := moveFile(src, dest); err != nil {
		t.Fatal(err)
	}
	if exists(src) || !exists(dest) {
		t.Fatal("file was not moved")
	}
	write(t, src, "second")
	if err := moveFile(src, dest); err == nil {
		t.Fatal("moving onto an existing file must fail")
	}
	got, _ := os.ReadFile(dest)
	if string(got) != "payload" || !exists(src) {
		t.Fatal("existing destination or source was changed")
	}
}

func TestCopyFileVerifiesAndRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a")
	dest := filepath.Join(dir, "b")
	write(t, src, "data")
	write(t, dest, "keep")
	if err := copyFile(src, dest); err == nil {
		t.Fatal("copy onto an existing file must fail")
	}
	if got, _ := os.ReadFile(dest); string(got) != "keep" {
		t.Fatal("existing file was modified")
	}
}

func TestRemoveEmptiedDirsOnlyRemovesWhatThisRunEmptied(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b", "c")
	keep := filepath.Join(root, "a", "keep.txt")
	preEmpty := filepath.Join(root, "was-empty")
	write(t, filepath.Join(deep, "x"), "x")
	write(t, keep, "k")
	if err := os.MkdirAll(preEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(deep, "x")); err != nil {
		t.Fatal(err)
	}
	removed := removeEmptiedDirs(map[string]string{deep: root})
	if len(removed) != 2 || exists(deep) || exists(filepath.Join(root, "a", "b")) {
		t.Fatalf("expected c and b removed, got %v", removed)
	}
	if !exists(keep) || !exists(preEmpty) || !exists(root) {
		t.Fatal("removed something it should not have")
	}

	// The root itself is never removed, even when emptied.
	solo := t.TempDir()
	removeEmptiedDirs(map[string]string{solo: solo})
	if !exists(solo) {
		t.Fatal("root was removed")
	}
}

func TestRootLabels(t *testing.T) {
	a := &engine.Tree{Root: filepath.Join("x", "photos")}
	b := &engine.Tree{Root: filepath.Join("y", "photos")}
	labels := rootLabels([]*engine.Tree{a, b})
	if labels[a.Root] != "photos" || labels[b.Root] != "photos-2" {
		t.Fatalf("got %v", labels)
	}
}

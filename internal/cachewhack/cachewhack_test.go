package cachewhack

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bryanbarcelona/data-symmetry/internal/engine"
)

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMatchCacheFolder(t *testing.T) {
	for _, name := range []string{"Cache", "GPUCache", "Code Cache", "npm-cache", "go-build", "TempZxpSign123"} {
		if !matchCacheFolder(name) {
			t.Errorf("%s should match", name)
		}
	}
	for _, name := range []string{"Package Cache", "SLStore", "Documents", "Profiles"} {
		if matchCacheFolder(name) {
			t.Errorf("%s must not match", name)
		}
	}
}

func TestFindWhackable(t *testing.T) {
	dir := t.TempDir()
	shallow := filepath.Join(dir, "local")
	deep := filepath.Join(dir, "chrome")
	whole := filepath.Join(dir, "cache")
	mkdirs(t,
		filepath.Join(shallow, "GPUCache", "inner-cache"), // match; not descended
		filepath.Join(shallow, "app", "Cache"),            // too deep for max depth 1
		filepath.Join(shallow, "Package Cache"),           // never whacked
		filepath.Join(deep, "Default", "Code Cache"),
		filepath.Join(whole, "anything"),
	)
	roots := []scanRoot{
		{shallow, 1},
		{deep, 0},
		{whole, 0},
		{filepath.Join(dir, "absent"), 0},
	}
	got, unreadable := findWhackable(roots, &engine.Problems{})
	want := []string{ // sorted
		whole,
		filepath.Join(deep, "Default", "Code Cache"),
		filepath.Join(shallow, "GPUCache"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if len(unreadable) != 0 {
		t.Fatalf("unexpected unreadable roots %v", unreadable)
	}
}

func TestFindWhackableOverlappingRootsListOnce(t *testing.T) {
	dir := t.TempDir()
	npm := filepath.Join(dir, "npm-cache")
	mkdirs(t, filepath.Join(npm, "_cacache"))
	got, _ := findWhackable([]scanRoot{{dir, 1}, {npm, 0}}, &engine.Problems{})
	if !slices.Equal(got, []string{npm}) {
		t.Fatalf("got %v", got)
	}
}

func TestWhackEmptyKeepsFolderAndSkipsNonDirs(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "Cache")
	mkdirs(t, filepath.Join(keep, "sub"))
	if err := os.WriteFile(filepath.Join(keep, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "notadir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := whack([]target{{Path: keep}, {Path: file}}, true)
	if len(res.Processed) != 1 || len(res.Skipped) != 1 || len(res.Failed) != 0 {
		t.Fatalf("got %+v", res)
	}
	entries, err := os.ReadDir(keep)
	if err != nil || len(entries) != 0 {
		t.Fatalf("folder not emptied or removed: %v %v", entries, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("a non-directory target was removed")
	}
}

package junksweep

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bryanbarcelona/data-symmetry/internal/engine"
)

func TestMatchIsAnchored(t *testing.T) {
	junk := map[string]string{
		"~$report.docx":     "office-owner",
		"~WRL0004.tmp":      "word-temp",
		".~lock.sheet.ods#": "libreoffice-lock",
		"download.tmp":      "tmp",
		"SETUP.TMP":         "tmp",
		"config.bak":        "bak",
		"Thumbs.db":         "thumbs-db",
		"thumbs.DB":         "thumbs-db",
		".DS_Store":         "ds-store",
	}
	for name, want := range junk {
		p := match(name)
		if p == nil || p.Name != want {
			t.Errorf("%s: got %v, want %s", name, p, want)
		}
	}
	for _, name := range []string{
		"layout.tmpl", "photo.bak.jpg", "notes~$.txt", "my.tmp.go",
		"Thumbs.db.old", "x.DS_Store", ".tmp", ".bak", "report.docx",
	} {
		if p := match(name); p != nil {
			t.Errorf("%s must not match, got %s", name, p.Name)
		}
	}
}

func TestDeleteAllSkipsChangedFiles(t *testing.T) {
	dir := t.TempDir()
	stable := filepath.Join(dir, "a.tmp")
	busy := filepath.Join(dir, "b.tmp")
	for _, p := range []string{stable, busy} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := engine.Walk(dir, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var files []junkFile
	for _, f := range tree.Files {
		files = append(files, junkFile{Path: f.Abs, Size: f.Size, file: f})
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(busy, later, later); err != nil {
		t.Fatal(err)
	}
	res := deleteAll(files)
	if len(res.Deleted) != 1 || len(res.Skipped) != 1 {
		t.Fatalf("got %+v", res)
	}
	if _, err := os.Stat(busy); err != nil {
		t.Fatal("a file changed since the scan was deleted")
	}
	if _, err := os.Stat(stable); err == nil {
		t.Fatal("unchanged junk file was not deleted")
	}
}

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
)

// Never followed or opened: following links risks loops and double counting,
// and opening a named pipe or device can block forever.
const skipMask = os.ModeSymlink | os.ModeNamedPipe | os.ModeSocket | os.ModeDevice | os.ModeCharDevice

// Tree is the result of walking one root.
type Tree struct {
	Root    string  // absolute root
	Files   []*File // sorted by Rel
	Skipped int64   // links, junctions and special files left alone
}

// Walk lists every regular file under root. Directories are read concurrently,
// but at most Options.Workers at a time, so huge trees do not exhaust file
// handles or thrash a spinning disk. Unreadable entries become Problems.
func Walk(root string, opt Options) (*Tree, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", abs)
	}

	var (
		mu      sync.Mutex
		files   []*File
		wg      sync.WaitGroup
		skipped atomic.Int64
		sem     = make(chan struct{}, opt.workers())
		bar     = newProgress(opt.Progress, -1, "Scanning "+abs)
	)

	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		defer wg.Done()
		sem <- struct{}{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			opt.Problems.Add(dir, "read-dir", err)
		}
		var local []*File
		for _, e := range entries {
			name := e.Name()
			full := filepath.Join(dir, name)
			relPath := name
			if rel != "" {
				relPath = filepath.Join(rel, name)
			}
			t := e.Type()
			switch {
			case t&skipMask != 0:
				skipped.Add(1)
			case e.IsDir():
				wg.Add(1)
				go walk(full, relPath)
			default:
				fi, err := e.Info()
				if err != nil {
					opt.Problems.Add(full, "stat", err)
					continue
				}
				if t&os.ModeIrregular != 0 {
					// Windows reports junctions and cloud placeholders (e.g.
					// OneDrive) as irregular. Keep files, never descend links.
					target, err := os.Stat(full)
					if err != nil {
						opt.Problems.Add(full, "stat", err)
						continue
					}
					if target.IsDir() {
						skipped.Add(1)
						continue
					}
					fi = target
				}
				local = append(local, &File{
					Root:    abs,
					Rel:     relPath,
					Abs:     full,
					Size:    fi.Size(),
					ModTime: fi.ModTime(),
				})
			}
		}
		<-sem
		mu.Lock()
		files = append(files, local...)
		mu.Unlock()
		bar.add(len(local))
	}

	wg.Add(1)
	walk(abs, "")
	wg.Wait()
	bar.done()

	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })
	return &Tree{Root: abs, Files: files, Skipped: skipped.Load()}, nil
}

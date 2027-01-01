package folders

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

// Walk lists path and the folders below it, as ReadDir does. It calls visit for
// each one, also from several goroutines at the same time, and continues only
// in the folders that visit returns, except those in skip. It is much faster than calling ReadDir on
// each folder, because only path itself can be a link or inside an ignored
// area. Folders that are only in the cloud are not listed.
func (r *Reader) Walk(ctx context.Context, path string, visit func(path string, entries []fs.DirEntry, err error) []fs.DirEntry, skip ...string) error {
	if _, err := r.check(path); err != nil {
		return err
	}
	skipped := map[string]bool{}
	for _, s := range skip {
		skipped[key(s)] = true
	}
	slots := make(chan struct{}, workers-1)
	var wg sync.WaitGroup
	var walk func(string)
	walk = func(path string) {
		if ctx.Err() != nil || skipped[strings.ToLower(path)] {
			return
		}
		entries, err := r.readDir(path)
		for _, entry := range visit(path, entries, err) {
			if info, err := entry.Info(); !entry.IsDir() || err != nil || attributes(info)&windows.FILE_ATTRIBUTE_RECALL_ON_OPEN != 0 {
				continue
			}
			child := filepath.Join(path, entry.Name())
			select {
			case slots <- struct{}{}:
				wg.Go(func() {
					defer func() { <-slots }()
					walk(child)
				})
			default: // Everyone is busy.
				walk(child)
			}
		}
	}
	walk(longPath(path))
	wg.Wait()
	return ctx.Err()
}

// Package repositories finds the git repositories in Windows folders and turns
// them into items.
package repositories

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/gitstate"
	"pc-cleaner/internal/inventory"
)

// inspectors is how many repositories are inspected at the same time. Most of
// the time goes into starting git.
const inspectors = 8

// NoGit is the warning of Analyze when git is missing. Then every repository it
// finds is blocked.
const NoGit = "Git non è installato su Windows: lo stato dei repository non si può verificare."

// Roots returns the folders to search: the user folder, and the D drive if
// there is one.
func Roots() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	roots := []string{home}
	if _, err := os.Stat(`D:\`); err == nil {
		roots = append(roots, `D:\`)
	}
	return roots, nil
}

// Analyze returns an item for each repository in roots, sorted by path, and the
// warnings for the person. It does not enter the folders in skip: they are the
// known caches, whose repositories are part of the cache. Submodules are part
// of their repository. It returns an error only if ctx is cancelled.
func Analyze(ctx context.Context, reader *folders.Reader, roots, skip []string) ([]inventory.Item, []string, error) {
	git, err := gitstate.Local()
	var inspect func(context.Context, string) (gitstate.State, error)
	var warnings []string
	if err == nil {
		inspect = git.Inspect
	} else {
		warnings = append(warnings, NoGit)
		inspect = func(ctx context.Context, _ string) (gitstate.State, error) {
			return gitstate.State{BlockReasons: []string{"Stato non verificabile: git non è installato"}}, ctx.Err()
		}
	}
	items, found, err := analyze(ctx, reader, inspect, roots, skip)
	return items, append(warnings, found...), err
}

func analyze(ctx context.Context, reader *folders.Reader, inspect func(context.Context, string) (gitstate.State, error), roots, skip []string) ([]inventory.Item, []string, error) {
	var s search
	for _, root := range roots {
		err := reader.Walk(ctx, root, s.visit, skip...)
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if err != nil {
			s.unreadable(root, err)
		}
	}
	slices.Sort(s.found)
	slices.Sort(s.warnings)

	states := make([]gitstate.State, len(s.found))
	ready := make([]chan struct{}, len(s.found))
	for n := range ready {
		ready[n] = make(chan struct{})
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	defer wg.Wait()
	for range inspectors {
		wg.Go(func() {
			for n := next.Add(1) - 1; n < int64(len(s.found)); n = next.Add(1) - 1 {
				states[n], _ = inspect(ctx, s.found[n]) // It fails only if ctx is cancelled.
				close(ready[n])
			}
		})
	}

	submodules := map[string]bool{}
	var items []inventory.Item
	for n, dir := range s.found {
		<-ready[n]
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		// The paths are sorted, so a repository comes before its submodules.
		if submodules[key(dir)] {
			continue
		}
		for _, sub := range states[n].Submodules {
			submodules[key(filepath.Join(dir, sub))] = true
		}
		// One at a time: Measure already reads in parallel, and the calls to
		// OnProgress must not overlap.
		measured, err := reader.Measure(ctx, dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Deleted during the scan.
		}
		if err != nil {
			if ctx.Err() == nil {
				s.warnings = append(s.warnings, fmt.Sprintf("Repository non misurato: %s: %v", dir, err))
			}
			continue
		}
		item := states[n].Item()
		item.Path = dir
		item.Size = measured.Size
		item.ModifiedAt = measured.ModifiedAt
		item.ReadState = measured.ReadState
		item.SharedSize = measured.SharedSize
		for _, name := range states[n].Ignored {
			// What cannot be measured, such as a link, still belongs in the list.
			file, _ := reader.Measure(ctx, filepath.Join(dir, name))
			item.IgnoredFiles = append(item.IgnoredFiles, inventory.IgnoredFile{Path: name, Size: file.Size})
		}
		items = append(items, item)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return items, s.warnings, nil
}

type search struct {
	mu       sync.Mutex // Protects what follows.
	found    []string
	warnings []string
}

// visit looks for a repository in path and returns the folders where to
// continue, also inside a repository.
func (s *search) visit(path string, entries []fs.DirEntry, err error) []fs.DirEntry {
	if err != nil {
		s.unreadable(path, err)
	}
	isGit := func(e fs.DirEntry) bool { return strings.EqualFold(e.Name(), ".git") }
	isRepository := slices.ContainsFunc(entries, isGit)
	bare := !isRepository && isBare(entries)
	if isRepository || bare {
		s.mu.Lock()
		s.found = append(s.found, path)
		s.mu.Unlock()
	}
	if bare {
		return nil
	}
	return slices.DeleteFunc(entries, isGit)
}

func (s *search) unreadable(path string, err error) {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, folders.ErrIgnored) || errors.Is(err, folders.ErrLink) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warnings = append(s.warnings, "Cartella non leggibile, i repository al suo interno non sono stati cercati: "+path)
}

func isBare(entries []fs.DirEntry) bool {
	var head, objects, refs bool
	for _, entry := range entries {
		switch entry.Name() {
		case "HEAD":
			head = !entry.IsDir()
		case "objects":
			objects = entry.IsDir()
		case "refs":
			refs = entry.IsDir()
		}
	}
	return head && objects && refs
}

// key makes two spellings of the same path equal.
func key(path string) string { return strings.ToLower(filepath.Clean(path)) }

// Package scanner runs all the analyses and puts their items together.
package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/links"
	"pc-cleaner/internal/repositories"
	"pc-cleaner/internal/userdata"
	"pc-cleaner/internal/wsl"
)

// Progress is what the interface shows during a scan.
type Progress struct {
	Step    int    `json:"step"` // Finished steps.
	Steps   int    `json:"steps"`
	Message string `json:"message"`
}

// Scanner holds the analyses, so that tests can replace them.
type Scanner struct {
	NewReader    func() (*folders.Reader, error)
	Caches       func(*folders.Reader) ([]string, error)
	Repositories func(ctx context.Context, reader *folders.Reader, caches []string) ([]inventory.Item, []string, error)
	UserData     func(ctx context.Context, reader *folders.Reader, repositories []string) ([]inventory.Item, []string, error)
	WSL          func(context.Context, *folders.Reader) ([]inventory.Item, []inventory.VirtualDisk, []inventory.Link, []string, error)
}

// New returns the Scanner for this PC.
func New() Scanner {
	return Scanner{
		NewReader: folders.NewReader,
		Caches:    userdata.Caches,
		Repositories: func(ctx context.Context, reader *folders.Reader, caches []string) ([]inventory.Item, []string, error) {
			roots, err := repositories.Roots()
			if err != nil {
				return nil, nil, err
			}
			return repositories.Analyze(ctx, reader, roots, caches)
		},
		UserData: userdata.Analyze,
		WSL:      wsl.Analyze,
	}
}

// Run makes a complete scan. An analysis that fails becomes a warning and does
// not stop the others. It returns an error if ctx is cancelled, or if the
// ignored areas are not known: then nothing can be read safely.
func (s Scanner) Run(ctx context.Context, report func(Progress)) (inventory.Scan, error) {
	reader, err := s.NewReader()
	if err != nil {
		return inventory.Scan{}, err
	}
	scan := inventory.Scan{Format: inventory.CurrentFormat, Date: time.Now()}
	step := steps(reader, report)
	failed := func(area string, err error) {
		if err != nil {
			scan.Warnings = append(scan.Warnings, fmt.Sprintf("%s: analisi non riuscita. %v", area, err))
		}
	}

	step(0, "Repository git")
	caches, err := s.Caches(reader)
	failed("Cache note", err)
	repos, warnings, reposErr := s.Repositories(ctx, reader, caches)
	failed("Repository git", reposErr)
	scan.Warnings = append(scan.Warnings, warnings...)
	var paths []string
	for _, repo := range repos {
		paths = append(paths, repo.Path)
	}
	if ctx.Err() != nil {
		return inventory.Scan{}, ctx.Err()
	}

	step(1, "Cache, agenti AI e Python")
	items, warnings, err := s.UserData(ctx, reader, paths)
	failed("Cache, agenti AI e Python", err)
	scan.Warnings = append(scan.Warnings, warnings...)
	if ctx.Err() != nil {
		return inventory.Scan{}, ctx.Err()
	}
	if reposErr != nil {
		for i := range items {
			if items[i].IsSelectable() && !items[i].KnownCache {
				items[i].BlockReasons = []string{"Non si può controllare se contiene un repository non pulito"}
			}
		}
	}

	step(2, "WSL")
	inWSL, disks, symlinks, warnings, err := s.WSL(ctx, reader)
	failed("WSL", err)
	scan.Warnings = append(scan.Warnings, warnings...)
	scan.VirtualDisks = disks

	scan.Items, warnings = combine(ctx, reader, slices.Concat(items, repos, inWSL))
	scan.Warnings = append(scan.Warnings, warnings...)
	if ctx.Err() != nil {
		return inventory.Scan{}, ctx.Err()
	}
	onWindows, unreadable := reader.Links()
	if unreadable > 0 {
		scan.Warnings = append(scan.Warnings, fmt.Sprintf("Collegamenti di cui non si può leggere la destinazione: %d. Potrebbero portare dentro una proposta.", unreadable))
	}
	scan.Links = links.Block(scan.Items, slices.Concat(onWindows, symlinks))
	return scan, nil
}

// steps returns the function that starts a step. During a step the number of
// files read shows that the scan is alive.
func steps(reader *folders.Reader, report func(Progress)) func(step int, name string) {
	var current Progress
	var files int
	var last time.Time
	reader.OnProgress = func(p folders.Progress) {
		files += p.Files
		// More often than this nobody can read, and the interface slows down.
		if time.Since(last) >= 200*time.Millisecond {
			last = time.Now()
			report(Progress{current.Step, current.Steps, fmt.Sprintf("%s: %d file letti", current.Message, files)})
		}
	}
	return func(step int, name string) {
		current, files = Progress{step, 3, name}, 0
		report(Progress{step, 3, name + "…"})
	}
}

// combine makes sure that no folder is counted twice and that a proposal never
// hides a repository that is not clean.
func combine(ctx context.Context, reader *folders.Reader, all []inventory.Item) ([]inventory.Item, []string) {
	// The same folder can come from two analyses: the repositories are last.
	var items []inventory.Item
	for _, item := range all {
		n := slices.IndexFunc(items, func(other inventory.Item) bool { return samePlace(item, other) })
		switch {
		case n < 0:
			items = append(items, item)
		case items[n].Purpose == "":
			items[n] = item
		case items[n].IsProposal() && !items[n].KnownCache:
			// The catalog knows better what the folder is for.
			items[n].BlockReasons = append(items[n].BlockReasons, item.BlockReasons...)
			items[n].IgnoredFiles = item.IgnoredFiles
		}
	}

	// The repositories inside a known cache are part of it.
	items = slices.DeleteFunc(items, func(item inventory.Item) bool {
		return item.Area == inventory.AreaRepositories && slices.ContainsFunc(items, func(outer inventory.Item) bool {
			return outer.KnownCache && contains(outer, item)
		})
	})

	var warnings []string
	for i := range items {
		item := &items[i]
		var inner []string
		for _, other := range items {
			if !contains(*item, other) {
				continue
			}
			inner = append(inner, other.Path)
			if other.IsBlocked() && item.IsSelectable() && !item.KnownCache {
				item.BlockReasons = []string{"Contiene un repository non pulito"}
			}
		}
		// The other analyses already leave out the items inside theirs.
		if len(inner) == 0 || item.Area != inventory.AreaRepositories || item.Distribution != "" {
			continue
		}
		m, err := reader.Measure(ctx, item.Path, inner...)
		if errors.Is(err, fs.ErrNotExist) {
			continue // Deleted during the scan: what was measured is still the best answer.
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Una parte del peso di %s può essere contata due volte: %v", item.Path, err))
			continue
		}
		item.Size, item.ModifiedAt, item.ReadState, item.SharedSize = m.Size, m.ModifiedAt, m.ReadState, m.SharedSize
	}
	return items, warnings
}

func samePlace(a, b inventory.Item) bool {
	return a.Distribution == b.Distribution && place(a) == place(b)
}

// contains reports whether inner is a folder below outer.
func contains(outer, inner inventory.Item) bool {
	separator := `\`
	if outer.Distribution != "" {
		separator = "/"
	}
	return outer.Distribution == inner.Distribution && !samePlace(outer, inner) &&
		strings.HasPrefix(place(inner), strings.TrimSuffix(place(outer), separator)+separator)
}

// place makes two spellings of the same Windows path equal.
func place(item inventory.Item) string {
	if item.Distribution != "" {
		return item.Path
	}
	return strings.ToLower(filepath.Clean(item.Path))
}

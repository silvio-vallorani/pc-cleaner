package plan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/links"
	"pc-cleaner/internal/repositories"
	"pc-cleaner/internal/userdata"
)

// shownContents is how many files and folders of an item the person sees.
const shownContents = 10

// Windows is the System of this PC outside WSL. Create it with NewWindows.
type Windows struct {
	Engine
	// Replaced in tests.
	CatalogItem func(*folders.Reader, string) (inventory.Item, bool, error)
	Caches      func(*folders.Reader) ([]string, error)
	Disks       func(*folders.Reader) ([]string, error)
	Sensitive   func(string) (bool, error)
}

// NewWindows returns the System that acts with engine.
func NewWindows(engine Engine) Windows {
	return Windows{engine, userdata.CatalogItem, userdata.Caches, userdata.Disks, guard.InSensitiveArea}
}

// Recheck implements System.
func (w Windows) Recheck(ctx context.Context, item inventory.Item, skip []string) (Checked, error) {
	realPath, err := guard.RealPath(item.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Checked{}, errors.New("non esiste più")
	}
	if err != nil {
		return Checked{}, err
	}
	if !strings.EqualFold(realPath, filepath.Clean(item.Path)) {
		return Checked{}, errors.New("è un collegamento, o si raggiunge tramite un collegamento")
	}
	if info, err := os.Lstat(realPath); err != nil {
		return Checked{}, err
	} else if !info.IsDir() {
		return Checked{}, errors.New("non è una cartella")
	}
	if err := guard.CheckAction("", item.Path); err != nil {
		return Checked{}, err
	}
	// A new one each time: what it meets is all about this item.
	reader, err := folders.NewReader()
	if err != nil {
		return Checked{}, err
	}
	var checked Checked
	if checked.Sensitive, err = w.Sensitive(item.Path); err != nil {
		return Checked{}, err
	}

	// The rule of the catalog, or the state of the repository.
	isRepository := item.Area == inventory.AreaRepositories
	var fresh inventory.Item
	if !isRepository {
		var known bool
		if fresh, known, err = w.CatalogItem(reader, item.Path); err != nil {
			return Checked{}, err
		} else if !known {
			return Checked{}, errors.New("non è più una cartella nota")
		}
	}
	if !fresh.KnownCache {
		repository, err := w.repositories(ctx, reader, item)
		if err != nil {
			return Checked{}, err
		}
		if isRepository {
			if repository == nil {
				return Checked{}, errors.New("non è più un repository git")
			}
			fresh = *repository
		}
	}
	fresh.Path = item.Path

	disks, err := w.Disks(reader)
	if err != nil {
		return Checked{}, fmt.Errorf("i dischi virtuali di WSL non sono noti: %w", err)
	}
	for _, disk := range disks {
		at := inventory.Item{Path: disk}
		if strings.EqualFold(filepath.Clean(disk), filepath.Clean(item.Path)) || links.Contains(at, item) {
			return Checked{}, errors.New("contiene un disco virtuale di WSL o di Docker")
		}
		if links.Contains(item, at) {
			checked.Skip = append(checked.Skip, disk)
		}
	}

	m, contents, err := measure(ctx, reader, item.Path, append(slices.Clone(skip), checked.Skip...))
	if err != nil {
		return Checked{}, err
	}
	fresh.Size, fresh.ModifiedAt, fresh.ReadState, fresh.SharedSize = m.Size, m.ModifiedAt, m.ReadState, m.SharedSize
	checked.Item = fresh
	if len(contents) > shownContents {
		checked.Warnings = append(checked.Warnings, fmt.Sprintf("Contiene altri file o cartelle più piccoli: %d.", len(contents)-shownContents))
		contents = contents[:shownContents]
	}
	checked.Contents = contents
	if m.ReadState != inventory.ReadComplete {
		checked.Warnings = append(checked.Warnings, "Una parte non si può leggere, e il suo peso non è contato.")
	}
	// The reader has now been in every folder of the item.
	for _, path := range reader.LeftOut() {
		if links.Contains(item, inventory.Item{Path: path}) {
			checked.Skip = append(checked.Skip, path)
		}
	}
	return checked, nil
}

// repositories inspects the repositories inside an item. It fails if one is not
// clean or cannot be verified, and returns the one that is the item itself, if any.
func (w Windows) repositories(ctx context.Context, reader *folders.Reader, item inventory.Item) (*inventory.Item, error) {
	caches, err := w.Caches(reader)
	if err != nil {
		return nil, err
	}
	found, warnings, err := repositories.Analyze(ctx, reader, []string{item.Path}, caches)
	if err != nil {
		return nil, err
	}
	var own *inventory.Item
	for _, repository := range found {
		reasons := strings.Join(repository.BlockReasons, "; ")
		if strings.EqualFold(filepath.Clean(repository.Path), filepath.Clean(item.Path)) {
			own = &repository
			if repository.IsBlocked() {
				return nil, fmt.Errorf("è bloccata: %s", reasons)
			}
		} else if repository.IsBlocked() {
			return nil, fmt.Errorf("contiene un repository non pulito: %s (%s)", repository.Path, reasons)
		}
	}
	for _, warning := range warnings {
		if warning != repositories.NoGit { // Something was not looked at.
			return nil, errors.New(warning)
		}
	}
	return own, nil
}

// measure measures a folder and what it directly contains, biggest first.
func measure(ctx context.Context, reader *folders.Reader, root string, skip []string) (folders.Measurement, []inventory.Content, error) {
	// Each folder is reported on its own: its space goes to the one directly
	// below root that contains it.
	sizes := map[string]int64{}
	reader.OnProgress = func(p folders.Progress) {
		if relative, err := filepath.Rel(root, p.Path); err == nil && relative != "." {
			name, _, _ := strings.Cut(relative, `\`)
			sizes[strings.ToLower(name)] += p.Size
		}
	}
	m, err := reader.Measure(ctx, root, skip...)
	reader.OnProgress = nil
	if err != nil {
		return m, nil, err
	}
	entries, err := reader.ReadDir(root)
	if err != nil && m.ReadState == inventory.ReadComplete {
		return m, nil, err
	}
	var contents []inventory.Content
	for _, entry := range entries {
		content := inventory.Content{Path: filepath.Join(root, entry.Name())}
		if slices.ContainsFunc(skip, func(s string) bool { return strings.EqualFold(filepath.Clean(s), content.Path) }) {
			continue
		}
		if entry.IsDir() {
			content.Size = sizes[strings.ToLower(entry.Name())]
		} else if info, err := entry.Info(); err == nil {
			content.Size = info.Size()
		}
		contents = append(contents, content)
	}
	slices.SortFunc(contents, func(a, b inventory.Content) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Path, b.Path))
	})
	return m, contents, nil
}

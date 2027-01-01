// Package userdata analyses AppData, the data of AI agents and the Python
// installations.
package userdata

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/inventory"
)

// unknownOver is the size over which an unrecognized folder is shown.
const unknownOver = 1 << 30

// containers are the folders in AppData that hold the folders of many programs.
// Each of their subfolders is looked at on its own. The purpose is the one of
// the subfolders, empty if unknown.
var containers = map[string]string{
	"local":             "",
	"roaming":           "",
	"locallow":          "",
	"local/Microsoft":   "",
	"roaming/Microsoft": "",
	"local/Google":      "",
	"local/Packages":    "Dati di un'app di Microsoft Store",
	"local/Programs":    "Programma installato solo per questo utente",
}

// pythonPaths are the places where Python is installed without always being
// registered in Windows.
var pythonPaths = []string{
	"local/Programs/Python/*",
	"local/Python/*",
	"roaming/uv/python/*",
	"~/.pyenv/pyenv-win/versions/*",
	"~/miniconda3",
	"~/anaconda3",
	"~/miniforge3",
}

// diskPaths hold virtual disks of WSL and Docker. The analysis of WSL shows them.
var diskPaths = []string{
	"local/Docker/wsl",
	"local/wsl",
	"local/Temp/*/swap.vhdx",
}

type analysis struct {
	reader   *folders.Reader
	roots    map[string]string // From the first part of a catalog path to a folder.
	entries  []catalog.Entry
	software catalog.Software
	pythons  []python // Registered installations.
	disks    []string // Folders of the registered WSL distributions.
	// Repositories are items of another analysis.
	repositories []string
	unknownOver  int64

	warnings []string
}

// Analyze returns the items, and warnings about what could not be read. The
// repositories already found are left out of the folders that contain them. It
// returns an error only if nothing can be analysed or ctx is cancelled.
func Analyze(ctx context.Context, reader *folders.Reader, repositories []string) ([]inventory.Item, []string, error) {
	roots, err := userFolders()
	if err != nil {
		return nil, nil, err
	}
	a := analysis{reader: reader, roots: roots, entries: catalog.Entries(), repositories: repositories, unknownOver: unknownOver}

	if a.software, err = installedSoftware(reader, a.roots); err != nil {
		a.warn("Non è stato possibile controllare tutti i programmi installati, quindi nessun residuo è proposto", err)
	}
	if a.pythons, err = registeredPythons(); err != nil {
		a.warn("Alcune installazioni Python potrebbero mancare", err)
	}
	if a.disks, err = distributionFolders(); err != nil {
		a.warn("I dischi virtuali di WSL potrebbero essere contati due volte", err)
	}
	items, err := a.run(ctx)
	return items, a.warnings, err
}

// Caches returns the folders of the known caches.
func Caches(reader *folders.Reader) ([]string, error) {
	roots, err := userFolders()
	if err != nil {
		return nil, err
	}
	a := analysis{reader: reader, roots: roots}
	var found []string
	for _, entry := range catalog.Entries() {
		if entry.Kind == catalog.Cache {
			for _, pattern := range entry.Paths {
				found = append(found, a.expand(pattern)...)
			}
		}
	}
	return found, nil
}

// CatalogItem returns the item that the catalog gives to a folder now, without
// its measures. It returns false if the catalog does not know the folder.
func CatalogItem(reader *folders.Reader, path string) (inventory.Item, bool, error) {
	roots, err := userFolders()
	if err != nil {
		return inventory.Item{}, false, err
	}
	a := analysis{reader: reader, roots: roots, entries: catalog.Entries()}
	return a.catalogItem(path, func() (catalog.Software, error) { return installedSoftware(reader, roots) })
}

func (a *analysis) catalogItem(path string, software func() (catalog.Software, error)) (inventory.Item, bool, error) {
	for _, entry := range a.entries {
		for _, pattern := range entry.Paths {
			for _, found := range a.expand(pattern) {
				if key(found) != key(path) {
					continue
				}
				var installed catalog.Software
				if entry.Kind == catalog.Data {
					var err error
					if installed, err = software(); err != nil {
						return inventory.Item{}, false, fmt.Errorf("non si può controllare se il programma è installato: %w", err)
					}
				}
				item := entry.Item(installed)
				item.Path = path
				return item, true, nil
			}
		}
	}
	return inventory.Item{}, false, nil
}

// Disks returns the folders and the files with the virtual disks of WSL and
// Docker. No action may touch them.
func Disks(reader *folders.Reader) ([]string, error) {
	roots, err := userFolders()
	if err != nil {
		return nil, err
	}
	disks, err := distributionFolders()
	if err != nil {
		return nil, err
	}
	a := analysis{reader: reader, roots: roots}
	for _, pattern := range diskPaths {
		disks = append(disks, a.expand(pattern)...)
	}
	return disks, nil
}

// userFolders returns the folder for each first part of a catalog path.
func userFolders() (map[string]string, error) {
	roots := map[string]string{}
	for root, id := range map[string]*windows.KNOWNFOLDERID{
		"~":        windows.FOLDERID_Profile,
		"local":    windows.FOLDERID_LocalAppData,
		"roaming":  windows.FOLDERID_RoamingAppData,
		"locallow": windows.FOLDERID_LocalAppDataLow,
	} {
		folder, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			return nil, fmt.Errorf("cartella dell'utente non trovata: %w", err)
		}
		roots[root] = folder
	}
	return roots, nil
}

func (a *analysis) warn(text string, err error) {
	a.warnings = append(a.warnings, fmt.Sprintf("%s: %v", text, err))
}

// candidate is a folder to measure.
type candidate struct {
	item inventory.Item
	// onlyBig leaves the item out when it is not over the limit.
	onlyBig bool
}

func (a *analysis) run(ctx context.Context) ([]inventory.Item, error) {
	var found []candidate
	known := map[string]bool{} // Keys: see key.
	add := func(path string, c candidate) {
		if !known[key(path)] {
			known[key(path)] = true
			c.item.Path = path
			found = append(found, c)
		}
	}

	// The disks come first: no item can be one of them or stay inside one.
	disks := a.disks
	for _, pattern := range diskPaths {
		disks = append(disks, a.expand(pattern)...)
	}
	for _, disk := range disks {
		known[key(disk)] = true
	}
	for _, entry := range a.entries {
		for _, pattern := range entry.Paths {
			for _, path := range a.expand(pattern) {
				add(path, candidate{item: entry.Item(a.software)})
			}
		}
	}
	pythons := a.pythons
	for _, pattern := range pythonPaths {
		for _, path := range a.expand(pattern) {
			pythons = append(pythons, python{path: path})
		}
	}
	for _, p := range pythons {
		path := p.path
		if _, err := os.Stat(filepath.Join(path, "python.exe")); err == nil {
			add(path, candidate{item: inventory.Item{Area: inventory.AreaPython, Purpose: "Installazione di Python", ProgramName: a.pythonProgram(p)}})
		}
	}
	for container := range containers {
		known[key(a.path(container))] = true
	}
	for container, purpose := range containers {
		for _, path := range a.expand(container + "/*") {
			if info, err := os.Lstat(path); err == nil && info.IsDir() {
				add(path, candidate{inventory.Item{Area: inventory.AreaAppData, Purpose: purpose}, true})
			}
		}
	}

	var items []inventory.Item
	for _, c := range found {
		if inside(c.item.Path, disks) {
			continue
		}
		// Every other known path inside this one is counted on its own.
		skip := make([]string, 0, len(known))
		for other := range known {
			if inside(other, []string{c.item.Path}) && other != key(c.item.Path) {
				skip = append(skip, other)
			}
		}
		for _, repository := range a.repositories {
			if inside(repository, []string{c.item.Path}) && key(repository) != key(c.item.Path) {
				skip = append(skip, repository)
			}
		}
		m, err := a.reader.Measure(ctx, c.item.Path, skip...)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, folders.ErrIgnored), errors.Is(err, folders.ErrLink):
			continue
		case err != nil:
			a.warn("Cartella non letta", err)
			continue
		case m.ReadState == inventory.ReadComplete && m.ModifiedAt.IsZero():
			continue // No files.
		case c.onlyBig && m.Size <= a.unknownOver && m.ReadState != inventory.ReadUnreadable:
			continue
		}
		c.item.Size, c.item.ModifiedAt, c.item.ReadState, c.item.SharedSize = m.Size, m.ModifiedAt, m.ReadState, m.SharedSize
		items = append(items, c.item)
	}
	return items, ctx.Err()
}

// pythonProgram returns the name of an installation in the "App installate"
// page, empty if it is not there.
func (a *analysis) pythonProgram(p python) string {
	// uv and pyenv remove their own. A registered one can have the same name as
	// another installation that is in the page.
	if inside(p.path, []string{a.path("roaming/uv"), a.path("~/.pyenv")}) {
		return ""
	}
	for _, program := range a.software.Listed {
		if program.Folder != "" && key(program.Folder) == key(p.path) {
			return program.Name
		}
	}
	for _, program := range a.software.Listed {
		if p.name != "" && program.Name == p.name {
			return program.Name
		}
	}
	return ""
}

// path turns a catalog path without patterns into a Windows path.
func (a *analysis) path(catalogPath string) string {
	root, rest, _ := strings.Cut(catalogPath, "/")
	return filepath.Join(a.roots[root], filepath.FromSlash(rest))
}

// expand returns the existing paths that match a catalog path.
func (a *analysis) expand(pattern string) []string {
	root, rest, _ := strings.Cut(pattern, "/")
	paths := []string{a.roots[root]}
	for part := range strings.SplitSeq(rest, "/") {
		var next []string
		for _, parent := range paths {
			if !strings.Contains(part, "*") {
				next = append(next, filepath.Join(parent, part))
				continue
			}
			entries, err := a.reader.ReadDir(parent)
			if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, folders.ErrIgnored) && !errors.Is(err, folders.ErrLink) {
				a.warn("Cartella non letta del tutto", err)
			}
			for _, entry := range entries {
				if ok, _ := path.Match(strings.ToLower(part), strings.ToLower(entry.Name())); ok {
					next = append(next, filepath.Join(parent, entry.Name()))
				}
			}
		}
		paths = next
	}
	existing := paths[:0]
	for _, p := range paths {
		// Not being allowed to look is not the same as not existing.
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			existing = append(existing, p)
		}
	}
	return existing
}

func key(path string) string { return strings.ToLower(filepath.Clean(path)) }

// inside reports whether path is one of the folders or is inside one of them.
func inside(path string, folders []string) bool {
	for _, folder := range folders {
		if k := key(folder); key(path) == k || strings.HasPrefix(key(path), k+`\`) {
			return true
		}
	}
	return false
}

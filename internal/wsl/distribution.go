// Package wsl analyses the WSL distributions from the inside, without writing,
// installing anything or using sudo.
package wsl

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/gitstate"
	"pc-cleaner/internal/inventory"
)

const (
	// unknownOver is the size over which an unrecognized folder is shown.
	unknownOver = 1 << 30
	// splitTimes and splitLevels: an unknown folder this many times over the
	// limit says too little, so its big subfolders are shown on their own, down
	// to this level inside the home.
	splitTimes, splitLevels = 10, 3
	// inspectors is how many repositories are inspected at the same time.
	inspectors = 8
)

// mainFolders are the folders in the root of a distribution, by purpose.
var mainFolders = map[string]string{
	"bin":        "Programmi di base della distribuzione",
	"boot":       "File di avvio della distribuzione",
	"etc":        "Configurazione della distribuzione",
	"lib":        "Librerie di base della distribuzione",
	"lib64":      "Librerie di base della distribuzione",
	"lost+found": "File recuperati dopo un errore del disco",
	"nix":        "Programmi installati con Nix",
	"opt":        "Programmi aggiunti alla distribuzione",
	"root":       "Cartella home dell'amministratore",
	"sbin":       "Programmi di base della distribuzione",
	"snap":       "Programmi installati con Snap",
	"srv":        "Dati dei servizi della distribuzione",
	"tmp":        "File temporanei dei programmi",
	"usr":        "Programmi e librerie della distribuzione",
	"var":        "Dati dei servizi, registri e pacchetti scaricati dalla distribuzione",
}

// containers are the folders in the home that hold those of many programs.
var containers = []string{"", ".cache", ".config", ".local/share"}

// pythonPaths are the places in the home where Python is installed.
var pythonPaths = []string{"~/.local/share/uv/python/*", "~/.pyenv/versions/*", "~/miniconda3", "~/anaconda3", "~/miniforge3"}

// distribution is a distribution to analyse.
type distribution struct {
	name string
	// command prepares a program of the distribution with its arguments,
	// without a shell.
	command func(ctx context.Context, args ...string) *exec.Cmd
	root    string // "/", except in tests.
	report  func(path string, files int, size int64)
	// timeout is how long the distribution can stay silent.
	timeout     time.Duration
	unknownOver int64
}

// analyze returns the items, the links and the warnings. It returns an error only if ctx is
// cancelled: a distribution that cannot be read is a warning.
func (d distribution) analyze(ctx context.Context) ([]inventory.Item, []inventory.Link, []string, error) {
	tree, err := d.readTree(ctx)
	if ctx.Err() != nil {
		return nil, nil, nil, ctx.Err()
	}
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("La distribuzione WSL %s non è stata analizzata: %v", d.name, err)}, nil
	}
	items, warnings := d.items(ctx, tree)
	for n := range tree.symlinks {
		tree.symlinks[n].Distribution = d.name
	}
	return items, tree.symlinks, warnings, ctx.Err()
}

var errTimeout = errors.New("non risponde entro il tempo limite")

// output runs a program that answers quickly.
func (d distribution) output(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	cmd := d.command(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", errTimeout
	}
	return string(out), explain(err, stderr.Bytes())
}

// explain adds what the program wrote to an error.
func explain(err error, stderr []byte) error {
	if text, _, _ := strings.Cut(strings.TrimSpace(decode(stderr)), "\n"); err != nil && text != "" {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(text))
	}
	return err
}

func (d distribution) readTree(parent context.Context) (*tree, error) {
	// This also starts the distribution, if it is off.
	home, err := d.output(parent, "printenv", "HOME")
	if err != nil {
		return nil, err
	}
	mounts, err := d.output(parent, "cat", "/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	t := newTree(d.root, path.Clean(strings.TrimSuffix(home, "\n")), parseMounts(mounts))
	return t, d.fill(parent, t)
}

// fill reads the folders of an empty tree.
func (d distribution) fill(parent context.Context, t *tree) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	silence := time.AfterFunc(d.timeout, cancel)
	defer silence.Stop()
	cmd := d.command(ctx, findArgs(t.root)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	err = t.read(out, func(path string, files int, size int64) {
		silence.Reset(d.timeout)
		if d.report != nil {
			d.report(path, files, size)
		}
	})
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	// find ends with 1 when a file disappears while it reads.
	if exit, ok := waitErr.(*exec.ExitError); ok && exit.ExitCode() == 1 {
		waitErr = nil
	}
	if !silence.Stop() {
		return errTimeout
	}
	if err := cmp.Or(err, waitErr); err != nil {
		return explain(err, stderr.Bytes())
	}
	return nil
}

// candidate is a folder that can become an item.
type candidate struct {
	item    inventory.Item
	dir     *dir
	onlyBig bool // Leave it in the folder that contains it when it is not over the limit.
	ignored []string
}

func (d distribution) items(ctx context.Context, t *tree) ([]inventory.Item, []string) {
	var warnings []string
	var found []*candidate
	known := map[*dir]bool{}
	add := func(dir *dir, c candidate) {
		if dir != nil && !dir.mount && !known[dir] {
			known[dir] = true
			c.dir = dir
			found = append(found, &c)
		}
	}

	software, missing := t.installed()
	if missing != "" {
		warnings = append(warnings, fmt.Sprintf("Nella distribuzione WSL %s non si può controllare tutto ciò che è installato, quindi nessun residuo è proposto. Non letto: %s", d.name, missing))
	}
	caches := map[*dir]bool{}
	for _, entry := range catalog.Entries() {
		for _, pattern := range entry.Paths {
			for _, dir := range t.expand(pattern) {
				add(dir, candidate{item: entry.Item(software)})
				if entry.Kind == catalog.Cache {
					caches[dir] = true
				}
			}
		}
	}

	home := t.dirs[t.home]
	if home == nil || home.mount {
		warnings = append(warnings, fmt.Sprintf("Nella distribuzione WSL %s la home è su un altro file system e non è stata analizzata.", d.name))
	} else {
		repos, more := d.repositories(ctx, t, repositories(home, caches))
		warnings = append(warnings, more...)
		for _, repo := range repos {
			// The catalog knows better what the folder is for, but a folder that
			// is a proposal is blocked like any other repository.
			if n := slices.IndexFunc(found, func(c *candidate) bool { return c.dir == repo.dir }); n >= 0 {
				if found[n].item.IsProposal() {
					found[n].item.BlockReasons = repo.item.BlockReasons
					found[n].ignored = repo.ignored
				}
				continue
			}
			add(repo.dir, repo)
		}
		for _, pattern := range pythonPaths {
			for _, dir := range t.expand(pattern) {
				add(dir, candidate{item: inventory.Item{Purpose: "Installazione di Python"}})
			}
		}
		add(home, candidate{item: inventory.Item{Purpose: "Cartella home dell'utente, senza ciò che è elencato a parte"}})
		for _, container := range containers {
			if dir := t.dirs[path.Join(t.home, container)]; dir != nil {
				for _, child := range dir.children {
					if !slices.Contains(containers, strings.TrimPrefix(child.path, home.path+"/")) {
						d.addUnknown(t, child, splitLevels, add)
					}
				}
			}
		}
	}
	if homes := t.dirs[path.Join(t.root, "home")]; homes != nil {
		for _, child := range homes.children {
			add(child, candidate{item: inventory.Item{Purpose: "Cartella home di un altro utente"}})
		}
	}
	for _, child := range t.dirs[t.root].children {
		purpose := mainFolders[path.Base(child.path)]
		if child.path != path.Join(t.root, "home") {
			add(child, candidate{item: inventory.Item{Purpose: purpose}, onlyBig: purpose == ""})
		}
	}

	// The deepest come first: each item leaves out those inside it, so nothing
	// is counted twice.
	slices.SortFunc(found, func(a, b *candidate) int {
		return cmp.Or(strings.Count(b.dir.path, "/")-strings.Count(a.dir.path, "/"), strings.Compare(a.dir.path, b.dir.path))
	})
	shown := map[*dir]bool{}
	counted := map[uint64]bool{} // A file with names in more items counts only in the first.
	var items []inventory.Item
	for _, c := range found {
		m, added := t.measure(c.dir, shown, counted)
		if m.state == inventory.ReadComplete && m.modified.IsZero() || // No files.
			c.onlyBig && m.size <= d.unknownOver && m.state != inventory.ReadUnreadable {
			continue
		}
		item := c.item
		item.Distribution, item.Path = d.name, c.dir.path
		if item.Area != inventory.AreaRepositories {
			item.Area = inventory.AreaWSL
		}
		item.Size, item.ModifiedAt, item.ReadState, item.SharedSize = m.size, m.modified, m.state, m.shared
		for _, name := range c.ignored {
			item.IgnoredFiles = append(item.IgnoredFiles, inventory.IgnoredFile{Path: name, Size: t.sizeOf(path.Join(c.dir.path, name), shown, counted)})
		}
		shown[c.dir] = true
		for _, inode := range added {
			counted[inode] = true
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b inventory.Item) int { return strings.Compare(a.Path, b.Path) })
	return items, warnings
}

// addUnknown adds a folder that no catalog knows, and its subfolders if it is
// very big.
func (d distribution) addUnknown(t *tree, dir *dir, levels int, add func(*dir, candidate)) {
	add(dir, candidate{onlyBig: true})
	if levels == 1 {
		return
	}
	if m, _ := t.measure(dir, nil, nil); m.size <= splitTimes*d.unknownOver {
		return
	}
	for _, child := range dir.children {
		d.addUnknown(t, child, levels-1, add)
	}
}

// expand returns the existing folders that match a catalog path in the home.
func (t *tree) expand(pattern string) []*dir {
	root, rest, _ := strings.Cut(pattern, "/")
	home := t.dirs[t.home]
	if root != "~" || home == nil {
		return nil
	}
	found := []*dir{home}
	for part := range strings.SplitSeq(rest, "/") {
		var next []*dir
		for _, parent := range found {
			for _, child := range parent.children {
				if ok, _ := path.Match(part, path.Base(child.path)); ok {
					next = append(next, child)
				}
			}
		}
		found = next
	}
	return found
}

// sizeOf measures a file or a folder in the home.
func (t *tree) sizeOf(name string, skip map[*dir]bool, counted map[uint64]bool) int64 {
	if dir := t.dirs[name]; dir != nil {
		m, _ := t.measure(dir, skip, counted)
		return m.size
	}
	if parent := t.dirs[path.Dir(name)]; parent != nil {
		return parent.files[path.Base(name)]
	}
	return 0
}

// repositories inspects the repositories, leaving out the submodules.
func (d distribution) repositories(ctx context.Context, t *tree, dirs []*dir) ([]candidate, []string) {
	if len(dirs) == 0 {
		return nil, nil
	}
	states := make([]gitstate.State, len(dirs))
	var warnings []string
	if _, err := d.output(ctx, "git", "--version"); err != nil {
		warnings = append(warnings, fmt.Sprintf("Nella distribuzione WSL %s git non è installato o non risponde: lo stato dei repository non si può verificare.", d.name))
		for n := range states {
			states[n].BlockReasons = []string{"Stato non verificabile: git non è installato nella distribuzione"}
		}
	} else {
		git := gitstate.Inspector{
			Command: func(ctx context.Context, args ...string) *exec.Cmd {
				return d.command(ctx, slices.Concat([]string{"env"}, gitstate.Env, []string{"git"}, args)...)
			},
			ReadDir: t.ReadDir,
		}
		slots := make(chan struct{}, inspectors)
		var wg sync.WaitGroup
		for n, dir := range dirs {
			wg.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				ctx, cancel := context.WithTimeout(ctx, d.timeout)
				defer cancel()
				state, err := git.Inspect(ctx, dir.path)
				if err != nil {
					state.BlockReasons = []string{"Stato non verificabile: git " + errTimeout.Error()}
				}
				states[n] = state
			})
		}
		wg.Wait()
	}

	submodules := map[string]bool{}
	for n, dir := range dirs {
		for _, sub := range states[n].Submodules {
			submodules[path.Join(dir.path, sub)] = true
		}
	}
	var found []candidate
	for n, dir := range dirs {
		if !submodules[dir.path] {
			found = append(found, candidate{item: states[n].Item(), dir: dir, ignored: states[n].Ignored})
		}
	}
	return found, warnings
}

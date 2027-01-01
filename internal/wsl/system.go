package wsl

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/cleaner"
	"pc-cleaner/internal/deleter"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/plan"
)

const (
	actionTimeout  = time.Hour // For a folder with millions of files.
	commandTimeout = 10 * time.Minute
	locateTimeout  = time.Minute
	// softwareValid is how long the list of the installed programs stays good:
	// making it means reading the whole distribution.
	// shortcut: a program installed in this minute is not seen, read only the
	// folders of programs if it ever matters.
	softwareValid = time.Minute
	shownContents = 10
)

// Systems gives the plan.System of each distribution. Create it with NewSystems.
type Systems struct {
	newDistribution func(name string) distribution

	mu       sync.Mutex // Protects what follows, and is held during the reading.
	software map[string]installed
}

type installed struct {
	catalog.Software
	at time.Time
}

// system acts inside one distribution as its default user.
type system struct {
	distribution
	all *Systems
}

var _ plan.System = system{}

// System returns the one of a distribution. It does not start it.
func (s *Systems) System(name string) (plan.System, error) {
	if name == "" || ofDocker(name) {
		return nil, errors.New("questa distribuzione WSL non si tocca")
	}
	return system{s.newDistribution(name), s}, nil
}

// installed returns the programs of a distribution.
func (s *Systems) installed(ctx context.Context, d distribution) (catalog.Software, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.software[d.name]; ok && time.Since(last.at) < softwareValid {
		return last.Software, nil
	}
	at := time.Now()
	t, err := d.readTree(ctx)
	if err != nil {
		return catalog.Software{}, err
	}
	software, missing := t.installed()
	if missing != "" {
		return software, fmt.Errorf("non si può controllare se il programma è installato. Non letto: %s", missing)
	}
	if s.software == nil {
		s.software = map[string]installed{}
	}
	s.software[d.name] = installed{software, at}
	return software, nil
}

// target is a folder on which the tool may act.
type target struct {
	path, home string
	mounts     map[string]bool
}

// target refuses everything that is not a folder inside the home: every
// Proposta is there. It checks the real path, now.
func (s system) target(ctx context.Context, folder string) (target, error) {
	// The first command also starts the distribution, if it is off.
	home, err := s.output(ctx, "printenv", "HOME")
	if err != nil {
		return target{}, fmt.Errorf("la distribuzione WSL %s non risponde: %w", s.name, err)
	}
	mountinfo, err := s.output(ctx, "cat", "/proc/self/mountinfo")
	if err != nil {
		return target{}, err
	}
	t := target{folder, path.Clean(strings.TrimSuffix(home, "\n")), parseMounts(mountinfo)}
	if !path.IsAbs(folder) || path.Clean(folder) != folder {
		return target{}, fmt.Errorf("il percorso non è valido: %q", folder)
	}
	if t.home == "/" || folder == t.home || !within(folder, t.home) {
		return target{}, errors.New("non è dentro la cartella home")
	}
	if slices.Contains([]string{".cache", ".config", ".local", ".local/share"}, strings.TrimPrefix(folder, t.home+"/")) {
		return target{}, errors.New("contiene i dati di molti programmi")
	}
	realPath, err := s.realPath(ctx, folder)
	if err != nil {
		return target{}, err
	}
	if realPath != folder {
		return target{}, errors.New("è un collegamento, o si raggiunge tramite un collegamento")
	}
	for mount := range t.mounts {
		// Above all a Windows drive, where other rules are valid.
		if within(mount, s.root) && within(folder, mount) {
			return target{}, errors.New("è su un altro file system")
		}
	}
	return t, guard.CheckAction(s.name, folder)
}

var errGone = errors.New("non esiste più")

func (s system) realPath(ctx context.Context, name string) (string, error) {
	out, err := s.output(ctx, "readlink", "--canonicalize-existing", "--no-newline", "--", name)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && out == "" {
		return "", errGone
	}
	return out, err
}

// read reads the content of a target. It tries again once if the answer of the
// distribution is not complete: reading changes nothing.
func (s system) read(ctx context.Context, t target) (*tree, *dir, error) {
	content, root, err := s.readOnce(ctx, t)
	if errors.Is(err, errInterrupted) && ctx.Err() == nil {
		return s.readOnce(ctx, t)
	}
	return content, root, err
}

func (s system) readOnce(ctx context.Context, t target) (*tree, *dir, error) {
	content := newTree(t.path, t.home, t.mounts)
	content.whole = false
	content.outside = func(name string) ([]fs.DirEntry, error) { return s.list(ctx, name) }
	if err := s.fill(ctx, content); err != nil {
		return nil, nil, err
	}
	return content, content.dirs[t.path], nil
}

// list lists one folder. Git needs it for a worktree, whose repository is elsewhere.
func (s system) list(ctx context.Context, name string) ([]fs.DirEntry, error) {
	if _, err := s.realPath(ctx, name); errors.Is(err, errGone) {
		return nil, fs.ErrNotExist
	} else if err != nil {
		return nil, err
	}
	out, err := s.output(ctx, "find", name+"/", "-mindepth", "1", "-maxdepth", "1", "-printf", `%y%P\0`)
	if err != nil {
		return nil, err
	}
	var entries []fs.DirEntry
	for record := range strings.SplitSeq(out, "\x00") {
		if record != "" {
			entries = append(entries, entry{record[1:], record[0] == 'd'})
		}
	}
	return entries, nil
}

// Recheck implements plan.System.
func (s system) Recheck(ctx context.Context, item inventory.Item, skip []string) (plan.Checked, error) {
	t, err := s.target(ctx, item.Path)
	if err != nil {
		return plan.Checked{}, err
	}
	content, root, err := s.read(ctx, t)
	if err != nil {
		return plan.Checked{}, err
	}
	if root == nil {
		return plan.Checked{}, errors.New("non è una cartella")
	}

	var fresh inventory.Item
	isRepository := item.Area == inventory.AreaRepositories
	if !isRepository {
		entry, known := catalogEntry(t.home, item.Path)
		if !known {
			return plan.Checked{}, errors.New("non è più una cartella nota")
		}
		var software catalog.Software
		if entry.Kind == catalog.Data {
			if software, err = s.all.installed(ctx, s.distribution); err != nil {
				return plan.Checked{}, err
			}
		}
		fresh = entry.Item(software)
		fresh.Area = inventory.AreaWSL
	}
	if !fresh.KnownCache {
		own, err := s.cleanRepositories(ctx, content, root)
		if err != nil {
			return plan.Checked{}, err
		}
		if isRepository {
			if own == nil {
				return plan.Checked{}, errors.New("non è più un repository git")
			}
			fresh = *own
		}
	}
	if ctx.Err() != nil {
		return plan.Checked{}, ctx.Err()
	}
	fresh.Distribution, fresh.Path = s.name, item.Path

	skipped := map[*dir]bool{}
	for _, name := range skip {
		if d := content.dirs[name]; d != nil {
			skipped[d] = true
		}
	}
	m, _ := content.measure(root, skipped, nil)
	fresh.Size, fresh.ModifiedAt, fresh.ReadState, fresh.SharedSize = m.size, m.modified, m.state, m.shared
	checked := plan.Checked{Item: fresh, Skip: mountsInside(t)}

	for _, child := range root.children {
		if !skipped[child] && !child.mount {
			size, _ := content.measure(child, skipped, nil)
			checked.Contents = append(checked.Contents, inventory.Content{Path: child.path, Size: size.size})
		}
	}
	for name, size := range root.files {
		checked.Contents = append(checked.Contents, inventory.Content{Path: path.Join(item.Path, name), Size: size})
	}
	slices.SortFunc(checked.Contents, func(a, b inventory.Content) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Path, b.Path))
	})
	if more := len(checked.Contents) - shownContents; more > 0 {
		checked.Contents = checked.Contents[:shownContents]
		checked.Warnings = append(checked.Warnings, fmt.Sprintf("Contiene altri file o cartelle più piccoli: %d.", more))
	}
	if m.state != inventory.ReadComplete {
		checked.Warnings = append(checked.Warnings, "Una parte non si può leggere, e il suo peso non è contato.")
	}
	return checked, nil
}

// mountsInside returns the folders where another file system starts: nothing
// there belongs to the item.
func mountsInside(t target) []string {
	var found []string
	for mount := range t.mounts {
		if within(mount, t.path) {
			found = append(found, mount)
		}
	}
	slices.Sort(found)
	return found
}

// catalogEntry returns the entry of the catalog for a folder in the home.
func catalogEntry(home, folder string) (catalog.Entry, bool) {
	name, inHome := strings.CutPrefix(folder, home+"/")
	for _, entry := range catalog.Entries() {
		for _, pattern := range entry.Paths {
			if rest, ok := strings.CutPrefix(pattern, "~/"); ok && inHome {
				if match, _ := path.Match(rest, name); match {
					return entry, true
				}
			}
		}
	}
	return catalog.Entry{}, false
}

// cleanRepositories inspects the repositories in root, except those in a known
// cache. It fails if one is not clean, and returns the one in root itself, if any.
func (s system) cleanRepositories(ctx context.Context, t *tree, root *dir) (*inventory.Item, error) {
	caches := map[*dir]bool{}
	for name, d := range t.dirs {
		if entry, known := catalogEntry(t.home, name); known && entry.Kind == catalog.Cache {
			caches[d] = true
		}
	}
	found, _ := s.repositories(ctx, t, repositories(root, caches))
	var own *inventory.Item
	for _, repository := range found {
		reasons := strings.Join(repository.item.BlockReasons, "; ")
		switch {
		case repository.dir == root && repository.item.IsBlocked():
			return nil, fmt.Errorf("è bloccata: %s", reasons)
		case repository.item.IsBlocked():
			return nil, fmt.Errorf("contiene un repository non pulito: %s (%s)", repository.dir.path, reasons)
		case repository.dir == root:
			own = &repository.item
		}
	}
	return own, nil
}

// inUse returns the paths in a folder that a process uses, as far as the user can
// see without sudo.
func (s system) inUse(ctx context.Context, folder string) ([]string, error) {
	// find fails on the processes of others and on those that end meanwhile.
	links, err := s.output(ctx, "find", "/proc", "-mindepth", "2", "-maxdepth", "3",
		"(", "-path", "/proc/[0-9]*/cwd", "-o", "-path", "/proc/[0-9]*/root", "-o", "-path", "/proc/[0-9]*/exe", "-o", "-path", "/proc/[0-9]*/fd/*", ")",
		"-printf", `%l\0`)
	if links == "" {
		return nil, fmt.Errorf("non si può controllare se è in uso: %w", cmp.Or(err, errors.New("nessuna risposta")))
	}
	// The programs and the libraries in memory.
	maps, err := s.output(ctx, "find", "/proc", "-mindepth", "2", "-maxdepth", "2", "-path", "/proc/[0-9]*/maps", "-exec", "cat", "{}", "+")
	if maps == "" {
		return nil, fmt.Errorf("non si può controllare se è in uso: %w", cmp.Or(err, errors.New("nessuna risposta")))
	}
	names := strings.Split(links, "\x00")
	for line := range strings.Lines(maps) {
		if n := strings.IndexByte(line, '/'); n >= 0 {
			names = append(names, strings.ReplaceAll(strings.TrimSuffix(line[n:], "\n"), `\012`, "\n"))
		}
	}
	var found []string
	for _, name := range names {
		if within(name, folder) && !strings.HasSuffix(name, " (deleted)") {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

func (s system) deleter() deleter.WSL {
	return deleter.WSL{Distribution: s.name, Run: func(ctx context.Context, args ...string) (string, error) {
		// Stopping halfway would leave more to explain: the cancellation comes
		// before the next item.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), actionTimeout)
		defer cancel()
		cmd := s.command(ctx, append([]string{"env", "LC_ALL=C"}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		if ctx.Err() != nil {
			return "", errTimeout
		}
		return decode(stderr.Bytes()), explain(err, stderr.Bytes())
	}}
}

func notDone(err error) inventory.Outcome {
	return inventory.Outcome{State: inventory.OutcomeNotDone, Reason: "Non è stato toccato nulla: " + err.Error()}
}

// usage tells what a folder holds.
type usage struct {
	size    int64 // The space that deleting it would free.
	entries int   // Everything inside, because an empty file has no size.
}

// occupied measures a folder, zero if it is gone. It does it also when the
// action was cancelled.
func (s system) occupied(ctx context.Context, t target) (usage, error) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.realPath(ctx, t.path); errors.Is(err, errGone) {
		return usage{}, nil
	}
	content, root, err := s.read(ctx, t)
	if err != nil {
		return usage{}, err
	}
	if root == nil {
		return usage{}, errors.New("non è una cartella")
	}
	m, _ := content.measure(root, nil, nil)
	found := usage{m.exclusive, len(content.dirs)}
	for _, d := range content.dirs {
		found.entries += len(d.files)
	}
	return found, nil
}

// Empty implements plan.Engine.
func (s system) Empty(ctx context.Context, folder string, skip []string) inventory.Outcome {
	t, err := s.target(ctx, folder)
	if err != nil {
		return notDone(err)
	}
	return s.empty(ctx, t, skip)
}

func (s system) empty(ctx context.Context, t target, skip []string) inventory.Outcome {
	busy, err := s.inUse(ctx, t.path)
	if err != nil {
		return notDone(err)
	}
	busy = slices.DeleteFunc(busy, func(name string) bool { return name == t.path })
	before, err := s.occupied(ctx, t)
	if err != nil {
		return notDone(err)
	}
	if ctx.Err() != nil {
		return notDone(errors.New("annullata"))
	}
	failed, err := s.deleter().Empty(ctx, t.path, append(slices.Clone(skip), mountsInside(t)...), busy)
	var reasons []string
	if len(busy) > 0 {
		reasons = append(reasons, fmt.Sprintf("In uso, non tolti: %d.", len(busy)))
	}
	if err != nil {
		reasons = append(reasons, err.Error()+".")
	}
	return s.outcome(ctx, t, before, append(reasons, notRemoved(failed)...))
}

func notRemoved(failed []string) []string {
	if len(failed) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("Non eliminabili: %d. Il primo è %s.", len(failed), failed[0])}
}

// outcome measures what was freed. Without reasons the work is complete. With
// them, it says that nothing was done only if it is sure that nothing changed.
func (s system) outcome(ctx context.Context, t target, before usage, reasons []string) inventory.Outcome {
	outcome := inventory.Outcome{State: inventory.OutcomeDone}
	after, err := s.occupied(ctx, t)
	if err != nil {
		reasons = append(reasons, fmt.Sprintf("Lo spazio liberato non è noto: %v.", err))
	} else {
		outcome.Freed = max(0, before.size-after.size)
	}
	if len(reasons) > 0 {
		outcome.State, outcome.Reason = inventory.OutcomePartial, strings.Join(reasons, " ")
		if err == nil && after == before {
			outcome.State = inventory.OutcomeNotDone
		}
	}
	return outcome
}

// Delete implements plan.Engine.
func (s system) Delete(ctx context.Context, folder string, skip []string) inventory.Outcome {
	t, err := s.target(ctx, folder)
	if err != nil {
		return notDone(err)
	}
	if skip = append(slices.Clone(skip), mountsInside(t)...); len(skip) > 0 {
		return notDone(fmt.Errorf("contiene qualcosa che non va toccato: %s", skip[0]))
	}
	before, err := s.occupied(ctx, t)
	if err != nil {
		return notDone(err)
	}
	// Here a folder in use can be renamed, so this is the only protection.
	busy, err := s.inUse(ctx, t.path)
	if err != nil {
		return notDone(err)
	}
	if len(busy) > 0 {
		return notDone(fmt.Errorf("un programma la sta usando: %s", busy[0]))
	}
	if ctx.Err() != nil {
		return notDone(errors.New("annullata"))
	}
	moved, failed, err := s.deleter().Delete(ctx, t.path)
	if moved == "" {
		// The answer can be lost after the work is done.
		if _, gone := s.realPath(context.WithoutCancel(ctx), t.path); errors.Is(gone, errGone) {
			return inventory.Outcome{State: inventory.OutcomePartial,
				Reason: fmt.Sprintf("Eliminazione interrotta: ciò che resta è in %s, in una cartella che inizia con %s. %v.", path.Dir(t.path), deleter.TempPrefix, err)}
		}
		return notDone(cmp.Or(err, errors.New("la cartella non si può rinominare")))
	}
	if err == nil && len(failed) == 0 {
		return inventory.Outcome{State: inventory.OutcomeDone, Freed: before.size}
	}
	reasons := []string{fmt.Sprintf("Eliminazione interrotta: ciò che resta è in %s.", moved)}
	if err != nil {
		reasons = append(reasons, err.Error()+".")
	}
	t.path = moved
	return s.outcome(ctx, t, before, append(reasons, notRemoved(failed)...))
}

// Command implements plan.Engine.
func (s system) Command(ctx context.Context, item inventory.Item) string {
	home, err := s.output(ctx, "printenv", "HOME")
	if err != nil {
		return ""
	}
	if program, _ := s.official(ctx, path.Clean(strings.TrimSuffix(home, "\n")), item); program == "" {
		return ""
	}
	return item.CleanupCommand
}

// Clean implements plan.Engine. As on Windows, it runs the official command only
// if the program confirms that it acts on this folder, and never with something
// to leave untouched.
func (s system) Clean(ctx context.Context, item inventory.Item, skip []string) inventory.Outcome {
	if item.Action() != inventory.ActionClean || item.Distribution != s.name {
		return notDone(errors.New("non è una cache che si può pulire"))
	}
	t, err := s.target(ctx, item.Path)
	if err != nil {
		return notDone(err)
	}
	if len(skip) > 0 || len(mountsInside(t)) > 0 {
		return s.empty(ctx, t, skip)
	}
	program, cleanup := s.official(ctx, t.home, item)
	if ctx.Err() != nil {
		return notDone(errors.New("annullata"))
	}
	if program == "" {
		return s.empty(ctx, t, nil)
	}
	before, err := s.occupied(ctx, t)
	if err != nil {
		return notDone(err)
	}
	var reasons []string
	_, commandErr := s.run(context.WithoutCancel(ctx), commandTimeout, t.home, program, cleanup.Args)
	if commandErr != nil {
		reasons = append(reasons, fmt.Sprintf("Il comando %q non è riuscito: %v.", item.CleanupCommand, commandErr))
	}
	return s.outcome(ctx, t, before, reasons)
}

// programDirs are the folders with the programs of the caches. Those of Windows,
// which WSL adds to PATH, are not here: they would act on Windows.
func (s system) programDirs(home string) []string {
	var dirs []string
	for _, dir := range []string{"usr/local/go/bin", "usr/local/bin", "usr/bin", "bin", "snap/bin"} {
		dirs = append(dirs, path.Join(s.root, dir))
	}
	for _, dir := range []string{".local/bin", ".bun/bin", ".cargo/bin", "go/bin", ".local/share/pnpm", ".dotnet"} {
		dirs = append(dirs, path.Join(home, dir))
	}
	return dirs
}

// official returns the program of the official command, empty if the tool must
// empty the folder by itself.
func (s system) official(ctx context.Context, home string, item inventory.Item) (string, catalog.Cleanup) {
	cleanup, ok := catalog.CleanupOf(item)
	if !ok {
		return "", cleanup
	}
	// find complains about the folders that are missing.
	out, _ := s.output(ctx, append(append([]string{"find"}, s.programDirs(home)...), "-maxdepth", "1", "-name", cleanup.Program, "-xtype", "f", "-executable", "-print0")...)
	program, _, _ := strings.Cut(out, "\x00")
	if program == "" {
		return "", cleanup
	}
	realPath, err := s.realPath(ctx, program)
	if err != nil || s.inRepository(ctx, realPath) {
		return "", cleanup
	}
	out, err = s.run(ctx, locateTimeout, home, program, cleanup.Locate)
	if err != nil {
		return "", cleanup
	}
	lines := strings.Split(strings.TrimSpace(out), "\n") // A notice can come before the answer.
	_, folder, found := strings.Cut(lines[len(lines)-1], cleanup.Label)
	if folder = strings.TrimSpace(folder); !found || !path.IsAbs(folder) {
		return "", cleanup
	}
	if acts, err := s.realPath(ctx, path.Join(folder, cleanup.Inside)); err != nil || acts != item.Path {
		return "", cleanup
	}
	return program, cleanup
}

// inRepository reports whether a file is inside a git repository. In doubt it is.
func (s system) inRepository(ctx context.Context, name string) bool {
	args := []string{"find"}
	for dir := path.Dir(name); dir != "/"; dir = path.Dir(dir) {
		args = append(args, dir+"/.git")
	}
	// Normally none of them exists, and find only complains.
	out, err := s.output(ctx, append(args, "-maxdepth", "0", "-print")...)
	return out != "" || errors.Is(err, errTimeout)
}

// run runs a program of a cache without input, and returns what it writes. The
// time limit is inside the distribution, so that it also stops what the program
// started.
func (s system) run(ctx context.Context, limit time.Duration, home, program string, args []string) (string, error) {
	d := s.distribution
	d.timeout = limit + time.Minute
	command := []string{"timeout", "--kill-after=5", fmt.Sprintf("%d", int(limit.Seconds())),
		"env", "--chdir=/tmp", "PATH=" + strings.Join(append(s.programDirs(home), "/usr/bin", "/bin"), ":")}
	command = append(append(command, cleaner.Environment...), program)
	out, err := d.output(ctx, append(command, args...)...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 124 || exit.ExitCode() == 137) {
		return "", errors.New("non è terminato entro il tempo limite")
	}
	return out, err
}

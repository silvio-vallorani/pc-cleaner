// Package deleter empties and deletes the folders chosen by the person. Only
// this package and storage may delete files: storage/only_deleter_test.go
// checks it.
//
// It does not decide what may be deleted: the plan does. It makes sure that
// nothing outside the folder changes. Every file is opened by name from the open
// folder that contains it, never by a path and never through a link, so nobody
// can lead it elsewhere by replacing a folder during the work.
package deleter

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/datadir"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
)

// TempPrefix starts the name that a folder gets, next to where it was, before it
// is deleted. A folder with this name is what an interrupted deletion left.
const TempPrefix = "pc-cleaner-delete-"

// Engine empties and deletes folders. Create it with New.
type Engine struct {
	// Real paths. No action on them or on a folder that contains them. The
	// content of the untouchable ones is refused too.
	untouchable, roots []string
}

// New returns the Engine for this PC. It fails if a folder to protect cannot be
// determined: acting without knowing it would not be safe.
func New() (*Engine, error) {
	untouchable, err := folders.IgnoredAreas()
	if err != nil {
		return nil, err
	}
	data, err := datadir.Path()
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Profile, windows.FOLDERID_LocalAppData, windows.FOLDERID_RoamingAppData, windows.FOLDERID_LocalAppDataLow,
	} {
		folder, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			return nil, fmt.Errorf("cartella dell'utente non trovata: %w", err)
		}
		roots = append(roots, folder)
	}
	return newEngine(append(untouchable, data), roots)
}

func newEngine(untouchable, roots []string) (*Engine, error) {
	var e Engine
	for _, list := range []struct {
		from []string
		to   *[]string
	}{{untouchable, &e.untouchable}, {roots, &e.roots}} {
		for _, path := range list.from {
			real, err := guard.RealPath(path)
			if errors.Is(err, fs.ErrNotExist) {
				real, err = filepath.Clean(path), nil
			}
			if err != nil {
				return nil, fmt.Errorf("cartella da proteggere non verificabile: %w", err)
			}
			*list.to = append(*list.to, real)
		}
	}
	return &e, nil
}

// Check returns why the engine would refuse to act on a folder, or nil.
func (e *Engine) Check(path string) error {
	target, _, err := e.open(path, 0)
	if err != nil {
		return err
	}
	target.close()
	return nil
}

// Empty removes the content of a folder and keeps the folder. It leaves files in
// use, and the paths in skip with the folders that contain them. When ctx is
// cancelled it stops before the next file. The caller completes the Outcome with
// item and action.
func (e *Engine) Empty(ctx context.Context, path string, skip []string) inventory.Outcome {
	target, real, err := e.open(path, 0)
	if err != nil {
		return refused(err)
	}
	defer target.close()
	w := work{ctx: ctx, emptying: true}
	if w.skip, err = skipKeys(real, skip); err != nil {
		return refused(err)
	}
	w.content(target, real)

	outcome := inventory.Outcome{State: inventory.OutcomeDone, Freed: w.freed, Reason: w.reason()}
	if outcome.Reason != "" {
		outcome.State = inventory.OutcomePartial
		if w.removed == 0 {
			outcome.State = inventory.OutcomeNotDone
		}
	}
	return outcome
}

// Delete deletes a folder. If something inside is in use, or cannot be deleted,
// it changes nothing. It refuses a folder that contains a path in skip. Once the
// deletion has started ctx no longer stops it.
func (e *Engine) Delete(ctx context.Context, path string, skip []string) inventory.Outcome {
	target, real, err := e.open(path, windows.DELETE)
	if err != nil {
		return refused(err)
	}
	defer target.close()
	keys, err := skipKeys(real, skip)
	if err != nil {
		return refused(err)
	}
	for key := range keys {
		if _, err := os.Lstat(extended(key)); !errors.Is(err, fs.ErrNotExist) {
			return refused(fmt.Errorf("contiene una cartella o un file da non toccare: %s", key))
		}
	}
	if err := probe(ctx, target, real); err != nil {
		return refused(err)
	}

	name := TempPrefix + strings.ToLower(rand.Text()[:12])
	if err := rename(target.handle, name); err != nil {
		if inUse(err) || errors.Is(err, fs.ErrPermission) {
			err = fmt.Errorf("qualcosa al suo interno è in uso: %w", err)
		}
		return refused(err)
	}
	w := work{ctx: context.Background()}
	moved := filepath.Join(filepath.Dir(real), name)
	afterRename(moved)
	if w.content(target, moved) {
		if err := remove(target.handle); err != nil {
			w.failed(moved, err)
		}
	}
	if reason := w.reason(); reason != "" {
		return inventory.Outcome{State: inventory.OutcomePartial, Freed: w.freed,
			Reason: fmt.Sprintf("Eliminazione interrotta: ciò che resta è in %s. %s", moved, reason)}
	}
	return inventory.Outcome{State: inventory.OutcomeDone, Freed: w.freed}
}

// afterRename lets a test make something busy when it is too late to refuse.
var afterRename = func(string) {}

func refused(err error) inventory.Outcome {
	return inventory.Outcome{State: inventory.OutcomeNotDone, Reason: "Non è stato toccato nulla: " + err.Error()}
}

// open opens the folder to act on and checks where it really is. Who holds the
// result works on that folder, even if something else takes its path.
func (e *Engine) open(path string, access uint32) (node, string, error) {
	if !filepath.IsAbs(path) {
		return node{}, "", fmt.Errorf("il percorso non è completo: %q", path)
	}
	name, err := windows.UTF16PtrFromString(extended(path))
	if err != nil {
		return node{}, "", err
	}
	handle, err := windows.CreateFile(name, access|windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, shareAll, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if inUse(err) {
		return node{}, "", errInUse
	}
	if err != nil {
		return node{}, "", err
	}
	target, err := newNode(handle)
	if err != nil {
		return node{}, "", err
	}
	real, err := guard.PathOfHandle(handle)
	if err == nil {
		err = e.check(target, real)
	}
	if err == nil {
		err = guard.CheckAction("", real)
	}
	if err != nil {
		target.close()
		return node{}, "", err
	}
	return target, real, nil
}

func (e *Engine) check(target node, real string) error {
	const system = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM
	if !target.isFolder() {
		return errors.New("è un collegamento o non è una cartella")
	}
	if err := e.checkPath(real); err != nil {
		return err
	}
	if target.attributes&system == system {
		return errors.New("è una cartella di sistema")
	}
	// Without it a deleted file could stay until every program has closed it.
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(target.handle, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return err
	}
	if flags&supportsPosixDelete == 0 {
		return errors.New("il tipo di disco non permette un'eliminazione sicura")
	}
	return nil
}

func (e *Engine) checkPath(real string) error {
	volume := filepath.VolumeName(real)
	if len(volume) != 2 || volume[1] != ':' {
		return errors.New("non è su un disco di questo PC")
	}
	if filepath.Dir(real) == real {
		return errors.New("è la radice di un disco")
	}
	for _, protected := range append(e.roots, e.untouchable...) {
		if inside(protected, real) {
			return errors.New("è una cartella protetta o ne contiene una")
		}
	}
	for _, protected := range e.untouchable {
		if inside(real, protected) {
			return errors.New("è dentro una cartella protetta")
		}
	}
	return nil
}

// work is the removal of the content of one folder.
type work struct {
	ctx      context.Context
	emptying bool
	skip     map[string]bool // Keys made by key.

	freed            int64
	removed          int
	busy, unremoved  int
	firstUnremoved   string
	stoppedByRequest bool
}

// content removes everything inside an open folder. It reports whether the
// folder is now empty.
func (w *work) content(folder node, path string) bool {
	entries, err := folder.list()
	empty := err == nil
	if err != nil {
		w.failed(path, err)
	}
	for _, entry := range entries {
		if w.ctx.Err() != nil {
			w.stoppedByRequest = true
			return false
		}
		if !w.entry(folder, filepath.Join(path, entry.Name()), entry) {
			empty = false
		}
	}
	return empty
}

// entry removes one file, link or folder, and reports whether it is gone.
func (w *work) entry(parent node, path string, entry fs.DirEntry) bool {
	if w.skip[key(path)] {
		return false
	}
	n, err := openEntry(parent, entry, windows.DELETE)
	// An antivirus can look at a file for a moment.
	for try := 0; try < 10 && inUse(err) && !w.emptying; try++ {
		time.Sleep(100 * time.Millisecond)
		n, err = openEntry(parent, entry, windows.DELETE)
	}
	canRemove := err == nil
	if err != nil && w.emptying && entry.IsDir() && !errors.Is(err, fs.ErrNotExist) {
		// A folder in use stays, but its content can go.
		w.failed(path, err)
		n, err = openEntry(parent, entry, 0)
		if err != nil {
			return false
		}
	}
	if err != nil {
		return w.failed(path, err)
	}
	defer n.close()
	if n.attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && !n.isLink() {
		if !n.isFolder() {
			return w.failed(path, errUnknownFolder)
		}
		if !w.content(n, path) || !canRemove {
			return false
		}
	}
	// The space returns only with the last name of a file.
	size := n.size
	if n.links > 1 || n.attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		size = 0
	}
	if err := remove(n.handle); err != nil {
		return w.failed(path, err)
	}
	w.freed += size
	w.removed++
	return true
}

// failed records what could not be removed. It reports whether the path is gone,
// because somebody else removed it.
func (w *work) failed(path string, err error) bool {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true
	case inUse(err):
		w.busy++
	default:
		if w.unremoved++; w.unremoved == 1 {
			w.firstUnremoved = fmt.Sprintf("%s: %v", path, err)
		}
	}
	return false
}

// reason explains what is left, and is empty if the work is complete.
func (w *work) reason() string {
	var parts []string
	if w.stoppedByRequest {
		parts = append(parts, "Annullata prima della fine.")
	}
	if w.busy > 0 {
		parts = append(parts, fmt.Sprintf("In uso, non tolti: %d.", w.busy))
	}
	if w.unremoved > 0 {
		parts = append(parts, fmt.Sprintf("Non eliminabili: %d. Il primo è %s.", w.unremoved, w.firstUnremoved))
	}
	return strings.Join(parts, " ")
}

// probe looks for something that would stop the deletion halfway. It changes
// nothing.
func probe(ctx context.Context, folder node, path string) error {
	entries, err := folder.list()
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return errors.New("annullata")
		}
		if err := probeEntry(ctx, folder, filepath.Join(path, entry.Name()), entry); err != nil {
			return err
		}
	}
	return nil
}

func probeEntry(ctx context.Context, parent node, path string, entry fs.DirEntry) error {
	access := uint32(windows.DELETE)
	if !entry.IsDir() {
		// A running program lets its folder be renamed, and only then refuses to
		// be deleted. Asking to write, without writing, finds it earlier.
		access |= windows.FILE_WRITE_DATA
	}
	n, err := openEntry(parent, entry, access)
	if errors.Is(err, fs.ErrPermission) {
		// shortcut: a running program with a read-only file is found only after
		// the rename, and the Outcome says what is left. Improve it if it happens.
		n, err = openEntry(parent, entry, windows.DELETE)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case inUse(err):
		return fmt.Errorf("%w: %s", errInUse, path)
	case err != nil:
		return fmt.Errorf("%s: %w", path, err)
	}
	defer n.close()
	switch {
	case n.isFolder():
		return probe(ctx, n, path)
	case n.attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && !n.isLink():
		return fmt.Errorf("%s: %w", path, errUnknownFolder)
	}
	return nil
}

// skipKeys returns the keys of the paths to skip that are inside the folder real.
func skipKeys(real string, skip []string) (map[string]bool, error) {
	keys := map[string]bool{}
	for _, path := range skip {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("il percorso da non toccare non è completo: %q", path)
		}
		path = filepath.Clean(strings.TrimPrefix(path, `\\?\`))
		// The path itself can be a link, which must stay: only its parents are
		// resolved.
		if parent, err := guard.RealPath(filepath.Dir(path)); err == nil {
			path = filepath.Join(parent, filepath.Base(path))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("percorso da non toccare non verificabile: %w", err)
		}
		// A short name such as PROGRA~1, unless the path is a link.
		if info, err := os.Lstat(extended(path)); err == nil && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			if path, err = guard.RealPath(path); err != nil {
				return nil, fmt.Errorf("percorso da non toccare non verificabile: %w", err)
			}
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("percorso da non toccare non verificabile: %w", err)
		}
		if inside(real, path) {
			return nil, errors.New("fa parte di una cartella da non toccare")
		}
		if inside(path, real) {
			keys[key(path)] = true
		}
	}
	return keys, nil
}

func key(path string) string { return strings.ToLower(path) }

// inside reports whether path is folder or is inside it. Both are real paths.
func inside(path, folder string) bool {
	path, folder = key(path), key(folder)
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, `\`)+`\`)
}

// extended adds the prefix that allows paths over 260 characters.
func extended(path string) string {
	if strings.HasPrefix(path, `\\`) {
		return path
	}
	return `\\?\` + filepath.Clean(path)
}

// Package folders reads Windows folders: how much disk space they occupy and
// when they last changed. It never writes, never follows links and never
// enters the ignored areas.
package folders

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/inventory"
)

var (
	// ErrIgnored is returned for a path inside an ignored area.
	ErrIgnored = errors.New("il percorso è in un'area ignorata")
	// ErrLink is returned for a path that is a symbolic link or a junction.
	ErrLink = errors.New("il percorso è un collegamento")

	errCloudOnly = errors.New("la cartella è solo nel cloud")
)

// workers is how many folders are read at the same time. Opening a file waits
// mostly for Windows and the antivirus, so reading one at a time is much slower.
const workers = 8

// Progress describes one folder that was just read, without its subfolders.
type Progress struct {
	Path  string
	Files int
	Size  int64
}

// Reader reads folders. Create it with NewReader.
type Reader struct {
	// OnProgress, if set, is called after each folder, never by two
	// goroutines at the same time during one Measure.
	OnProgress func(Progress)

	ignored map[string]bool // Keys made by key.

	metMu           sync.Mutex // Protects what follows.
	links           map[string]inventory.Link
	unreadableLinks map[string]bool // Links whose target cannot be read.
	leftOut         map[string]bool
}

// NewReader returns a Reader that stays out of the ignored areas of this PC.
// It fails if they cannot be determined: reading without them would not be safe.
func NewReader() (*Reader, error) {
	areas, err := IgnoredAreas()
	if err != nil {
		return nil, err
	}
	return newReader(areas), nil
}

func newReader(areas []string) *Reader {
	r := &Reader{ignored: map[string]bool{}, links: map[string]inventory.Link{}, unreadableLinks: map[string]bool{}, leftOut: map[string]bool{}}
	for _, area := range areas {
		r.ignored[key(area)] = true
	}
	return r
}

// Measurement is what Measure found.
type Measurement struct {
	Size       int64     // Bytes really occupied on disk.
	ModifiedAt time.Time // Newest file, zero if there are none.
	ReadState  inventory.ReadState
	SharedSize bool // See inventory.Item.SharedSize.
	// Exclusive is the part of Size that deleting the folder would free: without
	// the files that also have a name outside it.
	Exclusive int64
}

// Measure measures a folder, or a single file. It leaves out the paths in skip,
// with their content. A folder that cannot be read is not an error: see
// Measurement.ReadState. When ctx is cancelled it returns only the error.
func (r *Reader) Measure(ctx context.Context, path string, skip ...string) (Measurement, error) {
	if err := ctx.Err(); err != nil {
		return Measurement{}, err
	}
	info, err := r.check(path)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return Measurement{ReadState: inventory.ReadUnreadable}, nil
		}
		return Measurement{}, err
	}

	m := measuring{
		Measurement: Measurement{ReadState: inventory.ReadComplete},
		reader:      r,
		skip:        map[string]bool{},
		names:       map[fileID]linked{},
		slots:       make(chan struct{}, workers-1),
	}
	for _, s := range skip {
		m.skip[key(s)] = true
	}

	root := longPath(path)
	if info.IsDir() {
		err = m.folder(ctx, root)
	} else {
		_, err = m.file(extended(root))
	}
	switch {
	case ctx.Err() != nil:
		return Measurement{}, ctx.Err()
	case errors.Is(err, fs.ErrNotExist):
		return Measurement{}, err
	case err != nil && m.Size == 0 && m.ModifiedAt.IsZero():
		m.ReadState = inventory.ReadUnreadable
	case err != nil:
		m.ReadState = inventory.ReadPartial
	}
	// What remains are files with a name that was not met inside the folder.
	m.SharedSize = len(m.names) > 0
	m.Exclusive = m.Size
	for _, file := range m.names {
		m.Exclusive -= file.size
	}
	return m.Measurement, nil
}

// ReadDir lists a folder without links and ignored areas. Like os.ReadDir, it
// can return some entries together with an error.
func (r *Reader) ReadDir(path string) ([]fs.DirEntry, error) {
	if _, err := r.check(path); err != nil {
		return nil, err
	}
	return r.readDir(longPath(path))
}

// check refuses links and ignored areas, before anything inside them is read.
func (r *Reader) check(path string) (fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		return nil, &fs.PathError{Op: "read", Path: path, Err: fs.ErrInvalid}
	}
	for p := key(path); ; p = filepath.Dir(p) {
		if r.ignored[p] {
			return nil, ErrIgnored
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	info, err := os.Lstat(extended(path))
	if err != nil {
		return nil, err
	}
	if isLink(info) {
		return nil, ErrLink
	}
	// The root of a drive is hidden and system too, but it is not ignored.
	if isSystem(info) && filepath.Dir(path) != filepath.Clean(path) {
		return nil, ErrIgnored
	}
	return info, nil
}

func (r *Reader) readDir(path string) ([]fs.DirEntry, error) {
	entries, err := os.ReadDir(extended(path))
	kept := entries[:0]
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			if !errors.Is(infoErr, fs.ErrNotExist) {
				err = errors.Join(err, infoErr)
			}
			continue
		}
		if isLink(info) {
			r.addLink(filepath.Join(path, entry.Name()))
			continue
		}
		if isSystem(info) || r.ignored[strings.ToLower(filepath.Join(path, entry.Name()))] {
			r.metMu.Lock()
			r.leftOut[filepath.Join(path, entry.Name())] = true
			r.metMu.Unlock()
			continue
		}
		kept = append(kept, entry)
	}
	return kept, err
}

// Links returns the links met so far, each one once, and how many others have a
// target that cannot be read.
func (r *Reader) Links() (found []inventory.Link, unreadable int) {
	r.metMu.Lock()
	defer r.metMu.Unlock()
	return slices.Collect(maps.Values(r.links)), len(r.unreadableLinks)
}

// LeftOut returns the ignored areas met so far: folders, and system files.
func (r *Reader) LeftOut() []string {
	r.metMu.Lock()
	defer r.metMu.Unlock()
	return slices.Sorted(maps.Keys(r.leftOut))
}

// addLink reads where a link leads, without following it.
func (r *Reader) addLink(path string) {
	r.metMu.Lock()
	_, met := r.links[path]
	r.metMu.Unlock()
	if met {
		return
	}
	target, err := os.Readlink(extended(path))
	if errors.Is(err, fs.ErrNotExist) {
		return // Deleted during the scan.
	}
	if err == nil && strings.Contains(target, "~") && filepath.IsAbs(target) && !strings.HasPrefix(target, `\\`) {
		target = longPath(target) // It can contain short names.
	}
	r.metMu.Lock()
	defer r.metMu.Unlock()
	if err != nil {
		r.unreadableLinks[path] = true
		return
	}
	r.links[path] = inventory.Link{Path: path, Target: target}
}

type fileID struct {
	volume, high, low uint32
}

type measuring struct {
	reader *Reader
	skip   map[string]bool
	slots  chan struct{} // One for each extra goroutine.

	mu sync.Mutex // Protects what follows, and the calls to OnProgress.
	Measurement
	names map[fileID]linked // Files with more names, until all are met.
}

type linked struct {
	missing uint32 // Names not met yet.
	size    int64
}

// failed records that something inside the measured folder could not be read.
// What was deleted during the scan is not unreadable.
func (m *measuring) failed(err error) {
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ReadState = inventory.ReadPartial
}

// folder adds a folder. It returns an error only if the folder itself cannot be
// read or ctx is cancelled. Unreadable subfolders make the result partial.
func (m *measuring) folder(ctx context.Context, path string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	entries, err := m.reader.readDir(path)
	progress := Progress{Path: path}
	var subfolders []string
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		child := filepath.Join(path, entry.Name())
		if m.skip[strings.ToLower(child)] {
			continue
		}
		if entry.IsDir() {
			if info, err := entry.Info(); err == nil && attributes(info)&windows.FILE_ATTRIBUTE_RECALL_ON_OPEN != 0 {
				// Listing a cloud folder not yet on this PC would download its list.
				m.failed(errCloudOnly)
				continue
			}
			subfolders = append(subfolders, child)
			continue
		}
		size, err := m.file(extended(child))
		if err != nil {
			m.failed(err)
			continue
		}
		progress.Files++
		progress.Size += size
	}
	m.report(ctx, progress)

	var wg sync.WaitGroup
	for _, subfolder := range subfolders {
		visit := func() {
			if err := m.folder(ctx, subfolder); err != nil {
				m.failed(err)
			}
		}
		select {
		case m.slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-m.slots }()
				visit()
			})
		default: // Everyone is busy.
			visit()
		}
	}
	wg.Wait()
	return err
}

func (m *measuring) report(ctx context.Context, progress Progress) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reader.OnProgress != nil && ctx.Err() == nil {
		m.reader.OnProgress(progress)
	}
}

// file adds a file and returns the space it adds, zero for a name already met.
func (m *measuring) file(path string) (int64, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	// Reading only the attributes needs no permission on the content, works on
	// files in use, and OPEN_REPARSE_POINT never downloads a cloud file.
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(handle)

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return 0, err
	}
	var standard struct { // FILE_STANDARD_INFO
		AllocationSize, EndOfFile int64
		NumberOfLinks             uint32
		DeletePending, Directory  bool
	}
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileStandardInfo,
		(*byte)(unsafe.Pointer(&standard)), uint32(unsafe.Sizeof(standard))); err != nil {
		return 0, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if modified := time.Unix(0, info.LastWriteTime.Nanoseconds()); modified.After(m.ModifiedAt) {
		m.ModifiedAt = modified
	}
	if info.NumberOfLinks > 1 {
		id := fileID{info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow}
		file, met := m.names[id]
		if !met {
			file = linked{info.NumberOfLinks, standard.AllocationSize}
		}
		if file.missing--; file.missing == 0 {
			delete(m.names, id)
		} else {
			m.names[id] = file
		}
		if met {
			return 0, nil
		}
	}
	m.Size += standard.AllocationSize
	return standard.AllocationSize, nil
}

func attributes(info fs.FileInfo) uint32 {
	data, _ := info.Sys().(*syscall.Win32FileAttributeData)
	if data == nil {
		return 0
	}
	return data.FileAttributes
}

// isLink recognizes symbolic links, junctions and mounted volumes. For links to
// folders Go reports IsDir false although Windows sets the folder attribute.
func isLink(info fs.FileInfo) bool {
	return info.Mode()&fs.ModeSymlink != 0 ||
		attributes(info)&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && !info.IsDir()
}

// isSystem recognizes what Windows itself calls protected operating system
// files: hidden and system together.
func isSystem(info fs.FileInfo) bool {
	const both = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM
	return attributes(info)&both == both
}

// extended adds the prefix that allows paths over 260 characters and unusual names.
func extended(path string) string {
	if strings.HasPrefix(path, `\\`) {
		return path
	}
	return `\\?\` + filepath.Clean(path)
}

// key makes two spellings of the same path equal.
func key(path string) string { return strings.ToLower(longPath(path)) }

// longPath expands short names such as USERNA~1. Windows cannot do it for a
// missing path or inside an unreadable folder: there it expands the parents.
func longPath(path string) string {
	path = filepath.Clean(path)
	name, err := windows.UTF16PtrFromString(extended(path))
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		return filepath.Join(longPath(parent), filepath.Base(path))
	}
	return strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
}

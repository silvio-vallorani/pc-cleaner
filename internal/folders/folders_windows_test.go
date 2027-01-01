package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"pc-cleaner/internal/inventory"
)

const kb = 1024

// write creates a file of size bytes that are not zero, with its folders.
func write(t *testing.T, path string, size int) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// deny makes a folder unreadable until the end of the test.
func deny(t *testing.T, dir string) {
	t.Helper()
	run(t, "icacls", dir, "/deny", "*S-1-1-0:(RD)")
	t.Cleanup(func() { run(t, "icacls", dir, "/remove:d", "*S-1-1-0") })
}

func setAttributes(t *testing.T, path string, attributes uint32) {
	t.Helper()
	if err := windows.SetFileAttributes(windows.StringToUTF16Ptr(path), attributes); err != nil {
		t.Fatal(err)
	}
}

func measure(t *testing.T, path string, skip ...string) Measurement {
	t.Helper()
	m, err := newReader(nil).Measure(context.Background(), path, skip...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMeasureSizeAndDate(t *testing.T) {
	dir := t.TempDir()
	newest := time.Date(2030, 5, 1, 10, 0, 0, 0, time.UTC)
	older := newest.AddDate(-5, 0, 0)
	for path, modified := range map[string]time.Time{
		write(t, filepath.Join(dir, "a"), 64*kb):                older,
		write(t, filepath.Join(dir, "sub", "deep", "b"), 64*kb): older.AddDate(1, 0, 0),
		write(t, filepath.Join(dir, "skipped", "c"), 128*kb):    newest,
	} {
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}

	all := measure(t, dir)
	if all.Size != 256*kb || !all.ModifiedAt.Equal(newest) || all.ReadState != inventory.ReadComplete || all.SharedSize {
		t.Errorf("whole folder: %+v", all)
	}
	// Windows paths ignore case, so the skipped path does too.
	part := measure(t, dir, strings.ToUpper(filepath.Join(dir, "skipped")))
	if part.Size != 128*kb || !part.ModifiedAt.Equal(older.AddDate(1, 0, 0)) || part.ReadState != inventory.ReadComplete {
		t.Errorf("with a skipped subfolder: %+v", part)
	}
	if file := measure(t, filepath.Join(dir, "a")); file.Size != 64*kb || !file.ModifiedAt.Equal(older) {
		t.Errorf("single file: %+v", file)
	}
	if _, err := newReader(nil).Measure(context.Background(), filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing folder: error %v", err)
	}
}

func TestMeasureLongPath(t *testing.T) {
	dir := t.TempDir()
	deep := dir
	for range 10 {
		deep = filepath.Join(deep, strings.Repeat("d", 50))
	}
	write(t, filepath.Join(deep, "file"), 64*kb)
	if m := measure(t, dir); m.Size != 64*kb || m.ReadState != inventory.ReadComplete {
		t.Errorf("%+v", m)
	}
	if m := measure(t, deep); m.Size != 64*kb {
		t.Errorf("starting from a long path: %+v", m)
	}
}

func TestMeasureSpaceReallyOccupied(t *testing.T) {
	t.Run("sparse", func(t *testing.T) {
		dir := t.TempDir()
		path := write(t, filepath.Join(dir, "sparse"), 64*kb)
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		var n uint32
		err = windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil)
		if err == nil {
			err = f.Truncate(1 << 30)
		}
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
		if m := measure(t, dir); m.Size < 64*kb || m.Size > 1<<20 {
			t.Errorf("Size = %d, want about 64 KB", m.Size)
		}
	})
	for name, args := range map[string][]string{
		"NTFS compression":      {"/c"},
		"CompactOS compression": {"/c", "/exe:xpress16k"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := write(t, filepath.Join(dir, "compressed"), 1<<20)
			run(t, "compact", append(args, path)...)
			if m := measure(t, dir); m.Size <= 0 || m.Size > 512*kb {
				t.Errorf("Size = %d, want much less than 1 MB", m.Size)
			}
		})
	}
}

func TestMeasureHardLinks(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	file := write(t, filepath.Join(dir, "one"), 64*kb)
	link := func(name string) {
		write(t, filepath.Join(root, filepath.Dir(name), ".keep"), 0)
		if err := os.Link(file, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}

	link(`dir\sub\two`)
	if m := measure(t, dir); m.Size != 64*kb || m.SharedSize || m.Exclusive != m.Size {
		t.Errorf("two names inside: %+v", m)
	}
	// The skipped folder is another item, so its name counts as outside.
	if m := measure(t, dir, filepath.Join(dir, "sub")); m.Size != 64*kb || !m.SharedSize || m.Exclusive != 0 {
		t.Errorf("second name in a skipped folder: %+v", m)
	}
	link(`outside\three`)
	if m := measure(t, dir); m.Size != 64*kb || !m.SharedSize || m.Exclusive != 0 {
		t.Errorf("third name outside: %+v", m)
	}
}

func TestLinksAreNotFollowed(t *testing.T) {
	root := t.TempDir()
	dir, target := filepath.Join(root, "dir"), filepath.Join(root, "target")
	write(t, filepath.Join(dir, "file"), 64*kb)
	write(t, filepath.Join(target, "big"), 256*kb)
	junction := filepath.Join(dir, "junction")
	run(t, "cmd", "/c", "mklink", "/J", junction, target)

	if m := measure(t, dir); m.Size != 64*kb || m.ReadState != inventory.ReadComplete {
		t.Errorf("%+v", m)
	}
	if _, err := newReader(nil).Measure(context.Background(), junction); !errors.Is(err, ErrLink) {
		t.Errorf("the junction itself: error %v, want ErrLink", err)
	}
	entries, err := newReader(nil).ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "file" {
		t.Errorf("ReadDir = %v, %v", entries, err)
	}
}

func TestUnreadableFolders(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file"), 64*kb)
	closed := filepath.Join(dir, "closed")
	write(t, filepath.Join(closed, "hidden"), 64*kb)
	write(t, filepath.Join(dir, "later", "file"), 64*kb)
	deny(t, closed)

	if m := measure(t, closed); m.ReadState != inventory.ReadUnreadable || m.Size != 0 {
		t.Errorf("unreadable folder: %+v", m)
	}
	// The folder after the unreadable one is still measured.
	if m := measure(t, dir); m.ReadState != inventory.ReadPartial || m.Size != 128*kb {
		t.Errorf("folder with an unreadable subfolder: %+v", m)
	}
}

func TestCancel(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		write(t, filepath.Join(dir, name, "file"), 64*kb)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := newReader(nil)
	var read []Progress
	r.OnProgress = func(p Progress) {
		read = append(read, p)
		if len(read) == 2 {
			cancel()
		}
	}
	m, err := r.Measure(ctx, dir)
	if !errors.Is(err, context.Canceled) || m != (Measurement{}) {
		t.Errorf("Measure = %+v, %v", m, err)
	}
	if len(read) != 2 {
		t.Errorf("%d folders read, want to stop after 2", len(read))
	}
	for _, p := range read[1:] {
		if filepath.Dir(p.Path) != longPath(dir) || p.Files != 1 || p.Size != 64*kb {
			t.Errorf("progress = %+v", p)
		}
	}
}

func TestIgnoredAreas(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file"), 64*kb)
	ignored := filepath.Join(dir, "Synced")
	write(t, filepath.Join(ignored, "sub", "file"), 64*kb)
	system := filepath.Join(dir, "system")
	write(t, filepath.Join(system, "file"), 64*kb)
	setAttributes(t, system, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM)
	// If they were read before being excluded, the result would be partial.
	deny(t, ignored)
	deny(t, system)

	r := newReader([]string{strings.ToUpper(ignored)})
	if m, err := r.Measure(context.Background(), dir); err != nil || m.Size != 64*kb || m.ReadState != inventory.ReadComplete {
		t.Errorf("Measure = %+v, %v", m, err)
	}
	entries, err := r.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "file" {
		t.Errorf("ReadDir = %v, %v", entries, err)
	}
	for _, path := range []string{ignored, filepath.Join(ignored, "sub"), system} {
		if _, err := r.Measure(context.Background(), path); !errors.Is(err, ErrIgnored) {
			t.Errorf("Measure(%s): error %v, want ErrIgnored", path, err)
		}
		if _, err := r.ReadDir(path); !errors.Is(err, ErrIgnored) {
			t.Errorf("ReadDir(%s): error %v, want ErrIgnored", path, err)
		}
	}
}

func TestReadingChangesNothing(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a"), 64*kb)
	write(t, filepath.Join(dir, "sub", "b"), 3)
	snapshot := func() map[string]string {
		found := map[string]string{}
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			var content []byte
			if !entry.IsDir() {
				content, err = os.ReadFile(path)
			}
			found[path] = info.ModTime().String() + info.Mode().String() + string(content)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	before := snapshot()
	measure(t, dir)
	if after := snapshot(); len(before) != 4 || !reflect.DeepEqual(before, after) {
		t.Error("the folder changed")
	}
}

func TestSyncedFolders(t *testing.T) {
	// A private registry file: the registry of the user is not touched.
	var root registry.Key
	load := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegLoadAppKeyW")
	hive := windows.StringToUTF16Ptr(filepath.Join(t.TempDir(), "hive"))
	if code, _, _ := load.Call(uintptr(unsafe.Pointer(hive)), uintptr(unsafe.Pointer(&root)), registry.ALL_ACCESS, 0, 0); code != 0 {
		t.Fatal(windows.Errno(code))
	}
	defer root.Close()

	if got, err := syncedFolders(root, "Software"); err != nil || len(got) != 0 {
		t.Errorf("without OneDrive = %v, %v", got, err)
	}

	set := func(path, name, value string) {
		k, _, err := registry.CreateKey(root, path, registry.ALL_ACCESS)
		if err != nil {
			t.Fatal(err)
		}
		defer k.Close()
		if err := k.SetStringValue(name, value); err != nil {
			t.Fatal(err)
		}
	}
	set(`Software\SyncEngines\Providers\OneDrive\1`, "MountPoint", `C:\U\Contoso\Team - Documents`)
	set(`Software\SyncEngines\Providers\OneDrive\2`, "LibraryType", "other")
	set(`Software\Microsoft\OneDrive\Accounts\Business1`, "UserFolder", `C:\U\Cloud`)
	set(`Software\Microsoft\OneDrive\Accounts\Business1\Tenants\Contoso`, `C:\U\Contoso\Site`, "")
	set(`Software\Microsoft\OneDrive\Accounts\Personal`, "UserFolder", "")

	got, err := syncedFolders(root, "Software")
	want := []string{`C:\U\Contoso\Team - Documents`, `C:\U\Cloud`, `C:\U\Contoso\Site`}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("syncedFolders = %q, %v; want %q", got, err, want)
	}
}

func TestNamedOneDrive(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"OneDrive", "OneDrive - Contoso", "OneDriveTools", "Documents"} {
		write(t, filepath.Join(home, name, "file"), 1)
	}
	got, err := namedOneDrive(home)
	want := []string{filepath.Join(home, "OneDrive"), filepath.Join(home, "OneDrive - Contoso")}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("namedOneDrive = %q, %v; want %q", got, err, want)
	}
}

func TestWalk(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a", "b", "file"), 1)
	write(t, filepath.Join(root, "ignored", "c", "file"), 1)
	write(t, filepath.Join(root, "left", "d", "file"), 1)
	run(t, "cmd", "/c", "mklink", "/J", filepath.Join(root, "link"), filepath.Join(root, "a"))
	r := newReader([]string{filepath.Join(root, "ignored")})

	var mu sync.Mutex
	var visited []string
	visit := func(path string, entries []fs.DirEntry, err error) []fs.DirEntry {
		mu.Lock()
		defer mu.Unlock()
		name, _ := filepath.Rel(longPath(root), path)
		visited = append(visited, name)
		if err != nil || name == "left" {
			return nil
		}
		return entries
	}
	write(t, filepath.Join(root, "skipped", "e", "file"), 1)
	err := r.Walk(context.Background(), root, visit, strings.ToUpper(filepath.Join(root, "skipped")))
	slices.Sort(visited)
	if want := []string{".", "a", `a\b`, "left"}; err != nil || !reflect.DeepEqual(visited, want) {
		t.Errorf("visited %q, %v; want %q", visited, err, want)
	}
	if err := r.Walk(context.Background(), filepath.Join(root, "ignored", "c"), visit); !errors.Is(err, ErrIgnored) {
		t.Errorf("inside an ignored area: error %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.Walk(ctx, root, visit); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: error %v", err)
	}
}

func TestLinksAreCollected(t *testing.T) {
	root := longPath(t.TempDir())
	target := filepath.Join(root, "target")
	write(t, filepath.Join(target, "file"), 1)
	dir := filepath.Join(root, "dir")
	write(t, filepath.Join(dir, "sub", "file"), 1)
	junction, broken := filepath.Join(dir, "sub", "junction"), filepath.Join(dir, "broken")
	run(t, "cmd", "/c", "mklink", "/J", junction, target)
	missing := filepath.Join(root, "missing")
	run(t, "cmd", "/c", "mklink", "/J", broken, missing)

	r := newReader(nil)
	// Every analysis reads the folders again: a link counts once.
	for range 2 {
		if _, err := r.Measure(context.Background(), dir); err != nil {
			t.Fatal(err)
		}
	}
	links, unreadable := r.Links()
	got := map[string]string{}
	for _, link := range links {
		got[link.Path] = link.Target
	}
	if want := map[string]string{junction: target, broken: missing}; len(links) != 2 || unreadable != 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("Links() = %+v, %d; want %v", links, unreadable, want)
	}
}

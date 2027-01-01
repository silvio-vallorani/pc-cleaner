package deleter

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/datadir"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
)

const kb = 1024

// sandbox returns an Engine that protects nothing and a new test folder, the
// only place where a test may act.
func sandbox(t *testing.T) (*Engine, string) {
	t.Helper()
	dir, err := guard.NewTestFolder()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(extended(dir)); err != nil {
			t.Error(err)
		}
	})
	return &Engine{}, dir
}

func write(t *testing.T, size int, parts ...string) string {
	t.Helper()
	path := filepath.Join(parts...)
	if err := os.MkdirAll(extended(filepath.Dir(path)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extended(path), []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func junction(t *testing.T, target, link string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	return link
}

// open keeps a file or folder open until the end of the test or the returned
// function.
func open(t *testing.T, path string, share uint32) func() {
	t.Helper()
	handle, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	closeOnce := func() {
		if !closed {
			closed = true
			windows.CloseHandle(handle)
		}
	}
	t.Cleanup(closeOnce)
	return closeOnce
}

// contents returns what is below dir, without following links.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(extended(dir), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		found[path] = info.Mode().String()
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			found[path] += info.ModTime().String() + string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func unchanged(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	if after := contents(t, dir); !reflect.DeepEqual(before, after) {
		t.Errorf("%s changed:\nbefore %v\nafter  %v", dir, before, after)
	}
}

func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(extended(path)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is still there: %v", path, err)
	}
}

func want(t *testing.T, got inventory.Outcome, state inventory.OutcomeState, freed int64) {
	t.Helper()
	if got.State != state || got.Freed != freed || (got.Reason == "") != (state == inventory.OutcomeDone) {
		t.Errorf("outcome %+v, want %s with %d bytes", got, state, freed)
	}
}

var ctx = context.Background()

// both runs a test for the two actions.
func both(t *testing.T, test func(t *testing.T, act func(*Engine, string) inventory.Outcome)) {
	t.Run("empty", func(t *testing.T) {
		test(t, func(e *Engine, path string) inventory.Outcome { return e.Empty(ctx, path, nil) })
	})
	t.Run("delete", func(t *testing.T) {
		test(t, func(e *Engine, path string) inventory.Outcome { return e.Delete(ctx, path, nil) })
	})
}

func TestRemovesOnlyTheFolder(t *testing.T) {
	both(t, func(t *testing.T, act func(*Engine, string) inventory.Outcome) {
		e, dir := sandbox(t)
		target := filepath.Join(dir, "target")
		write(t, 64*kb, target, "a")
		write(t, 64*kb, target, "sub", "deep", "b")
		write(t, 64*kb, target, "sub", "-rf ' però", "c")
		if err := os.MkdirAll(filepath.Join(target, "void"), 0o755); err != nil {
			t.Fatal(err)
		}
		// A file with another name outside frees nothing.
		if err := os.Link(write(t, 64*kb, dir, "near", "shared"), filepath.Join(target, "shared")); err != nil {
			t.Fatal(err)
		}
		// Two names, both inside, free the space once.
		if err := os.Link(filepath.Join(target, "a"), filepath.Join(target, "sub", "a2")); err != nil {
			t.Fatal(err)
		}
		write(t, kb, dir, "target2", "x")
		write(t, kb, dir, "targe", "x")
		write(t, kb, dir, "file")
		var before []map[string]string
		beside := []string{"near", "target2", "targe", "file"}
		for _, name := range beside {
			before = append(before, contents(t, filepath.Join(dir, name)))
		}

		want(t, act(e, target), inventory.OutcomeDone, 3*64*kb)
		for n, name := range beside {
			unchanged(t, filepath.Join(dir, name), before[n])
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(t.Name(), "empty") {
			if inside, err := os.ReadDir(target); err != nil || len(inside) != 0 || len(entries) != 5 {
				t.Errorf("target holds %v, %v; beside it %v", inside, err, entries)
			}
		} else if gone(t, target); len(entries) != 4 {
			t.Errorf("left: %v", entries)
		}
	})
}

func TestLinksAreNotFollowed(t *testing.T) {
	both(t, func(t *testing.T, act func(*Engine, string) inventory.Outcome) {
		e, dir := sandbox(t)
		target, outside := filepath.Join(dir, "target"), filepath.Join(dir, "outside")
		file := write(t, 64*kb, outside, "sub", "keep")
		write(t, 0, target, "x")
		links := []string{
			junction(t, outside, filepath.Join(target, "junction")),
			junction(t, outside, filepath.Join(target, "deep", "junction")),
			junction(t, filepath.Join(dir, "missing"), filepath.Join(target, "broken")),
		}
		made, err := os.MkdirTemp("", "pc-cleaner-links-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			for try := 0; try < 50 && os.RemoveAll(made) != nil; try++ {
				time.Sleep(100 * time.Millisecond)
			}
		})
		for name, to := range map[string]string{"symlink": outside, "symlinkd": file} {
			link := filepath.Join(target, name)
			if err := os.Symlink(to, link); errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
				// WSL makes its own kind of symbolic link, without that right.
				relative, err := filepath.Rel(target, to)
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("wsl.exe", "--exec", "ln", "-s", filepath.ToSlash(relative), name)
				cmd.Dir = made
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Logf("symbolic links not tested: %v: %s", err, out)
					continue
				}
				// WSL keeps the folder where it worked open for a while.
				if err := os.Rename(filepath.Join(made, name), link); err != nil {
					t.Fatal(err)
				}
				links = append(links, link)
			} else if err != nil {
				t.Fatal(err)
			} else {
				links = append(links, link)
			}
		}
		before := contents(t, outside)
		want(t, act(e, target), inventory.OutcomeDone, 0)
		for _, link := range links {
			gone(t, link)
		}
		unchanged(t, outside, before)
	})
}

// A folder that becomes a link after it was listed.
func TestLinkThatAppearsDuringTheWork(t *testing.T) {
	_, dir := sandbox(t)
	target, outside := filepath.Join(dir, "target"), filepath.Join(dir, "outside")
	write(t, kb, outside, "keep")
	write(t, kb, target, "sub", "x")
	before := contents(t, outside)

	parent, _, err := (&Engine{}).open(target, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.close()
	entries, err := parent.list()
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if err := os.Rename(filepath.Join(target, "sub"), filepath.Join(dir, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	junction(t, outside, filepath.Join(target, "sub"))
	w := work{ctx: ctx}
	if !w.entry(parent, filepath.Join(target, "sub"), entries[0]) {
		t.Error("the link was not removed")
	}
	gone(t, filepath.Join(target, "sub"))
	unchanged(t, outside, before)
	if _, err := os.Stat(filepath.Join(dir, "elsewhere", "x")); err != nil {
		t.Error(err)
	}
}

func TestFileInUse(t *testing.T) {
	for name, share := range map[string]uint32{
		"locked":            0,
		"shared for read":   windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE,
		"shared for delete": shareAll,
	} {
		t.Run(name, func(t *testing.T) {
			e, dir := sandbox(t)
			target := filepath.Join(dir, "target")
			write(t, 64*kb, target, "a")
			used := write(t, 64*kb, target, "sub", "used")
			write(t, 64*kb, target, "sub", "z")
			before := contents(t, dir)
			closeFile := open(t, used, share)

			outcome := e.Delete(ctx, target, nil)
			want(t, outcome, inventory.OutcomeNotDone, 0)
			if !strings.Contains(outcome.Reason, used) {
				t.Errorf("the reason does not name the file: %s", outcome.Reason)
			}
			if share != 0 { // Otherwise the test cannot read it either.
				unchanged(t, dir, before)
			}

			outcome = e.Empty(ctx, target, nil)
			want(t, outcome, inventory.OutcomePartial, 2*64*kb)
			if !strings.Contains(outcome.Reason, "In uso, non tolti: 1.") {
				t.Errorf("reason: %s", outcome.Reason)
			}
			closeFile()
			if left := contents(t, target); len(left) != 3 || left[extended(used)] != before[extended(used)] {
				t.Errorf("left: %v", left)
			}
			want(t, e.Delete(ctx, target, nil), inventory.OutcomeDone, 64*kb)
		})
	}
}

// Nothing is open here: the program only runs from the folder.
func TestRunningProgram(t *testing.T) {
	if os.Getenv("PC_CLEANER_TEST_WAIT") != "" {
		io.Copy(io.Discard, os.Stdin)
		return
	}
	both(t, func(t *testing.T, act func(*Engine, string) inventory.Outcome) {
		e, dir := sandbox(t)
		target := filepath.Join(dir, "target")
		own, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(own)
		if err != nil {
			t.Fatal(err)
		}
		program := write(t, 0, target, "program.exe")
		if err := os.WriteFile(program, data, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(program, "-test.run=^TestRunningProgram$")
		cmd.Env, cmd.Dir = append(os.Environ(), "PC_CLEANER_TEST_WAIT=1"), dir
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { input.Close(); cmd.Wait() }()
		want(t, act(e, target), inventory.OutcomeNotDone, 0)
		if _, err := os.Stat(program); err != nil {
			t.Error(err)
		}
	})
}

// A folder can be in use without any open file, for example in a terminal.
func TestFolderInUse(t *testing.T) {
	e, dir := sandbox(t)
	target := filepath.Join(dir, "target")
	write(t, 64*kb, target, "sub", "a")
	open(t, filepath.Join(target, "sub"), windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	before := contents(t, dir)
	want(t, e.Delete(ctx, target, nil), inventory.OutcomeNotDone, 0)
	unchanged(t, dir, before)
	want(t, e.Empty(ctx, target, nil), inventory.OutcomePartial, 64*kb)
	if left := contents(t, target); len(left) != 2 {
		t.Errorf("left: %v", left)
	}
}

func TestReadOnlyAndLongPaths(t *testing.T) {
	both(t, func(t *testing.T, act func(*Engine, string) inventory.Outcome) {
		e, dir := sandbox(t)
		target := filepath.Join(dir, "target")
		deep := target
		for range 8 {
			deep = filepath.Join(deep, strings.Repeat("d", 50))
		}
		for _, path := range []string{write(t, 64*kb, target, "object"), write(t, 64*kb, deep, "object")} {
			if err := os.Chmod(extended(path), 0o444); err != nil {
				t.Fatal(err)
			}
		}
		// The names that Windows programs cannot normally use.
		for _, name := range []string{"nul", "dot.", "space "} {
			if err := os.WriteFile(extended(target)+`\`+name, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want(t, act(e, target), inventory.OutcomeDone, 2*64*kb)
		if entries, err := os.ReadDir(target); len(entries) != 0 {
			t.Errorf("left: %v, %v", entries, err)
		}
	})
}

func TestSkippedPaths(t *testing.T) {
	e, dir := sandbox(t)
	target, outside := filepath.Join(dir, "Target"), filepath.Join(dir, "outside")
	write(t, kb, outside, "keep")
	disk := write(t, 64*kb, target, "A1", "swap.vhdx")
	write(t, 64*kb, target, "A1", "other")
	item := filepath.Join(target, "item")
	write(t, 64*kb, item, "sub", "x")
	write(t, 64*kb, target, "item2", "x")
	link := junction(t, outside, filepath.Join(target, "link"))
	// A path to skip can be spelled in other ways.
	skip := []string{strings.ToUpper(disk), filepath.Join(junction(t, target, filepath.Join(dir, "alias")), "item"), `\\?\` + link, filepath.Join(target, "missing")}
	before := []map[string]string{contents(t, item), contents(t, disk), contents(t, outside)}

	outcome := e.Delete(ctx, target, skip)
	want(t, outcome, inventory.OutcomeNotDone, 0)
	want(t, e.Delete(ctx, item, []string{target}), inventory.OutcomeNotDone, 0)
	want(t, e.Empty(ctx, item, []string{item}), inventory.OutcomeNotDone, 0)
	want(t, e.Empty(ctx, item, []string{"relative"}), inventory.OutcomeNotDone, 0)
	want(t, e.Empty(ctx, target, skip), inventory.OutcomeDone, 2*64*kb)
	unchanged(t, item, before[0])
	unchanged(t, disk, before[1])
	unchanged(t, outside, before[2])
	if left := contents(t, target); len(left) != 7 { // Target, A1, disk, item, sub, x, link.
		t.Errorf("left: %v", left)
	}
	// What is not there protects nothing and does not stop a deletion.
	want(t, e.Delete(ctx, filepath.Join(target, "A1"), []string{filepath.Join(target, "A1", "missing")}), inventory.OutcomeDone, 64*kb)
}

func TestProtectedPaths(t *testing.T) {
	_, dir := sandbox(t)
	home, ignored := filepath.Join(dir, "users", "Persona"), filepath.Join(dir, "users", "Persona", "OneDrive")
	write(t, kb, ignored, "sub", "x")
	write(t, kb, home, "cache", "x")
	e, err := newEngine([]string{ignored, filepath.Join(dir, "missing")}, []string{home})
	if err != nil {
		t.Fatal(err)
	}
	alias := junction(t, dir, filepath.Join(dir, "alias"))
	before := contents(t, home)
	for _, path := range []string{
		home, filepath.Join(dir, "users"), ignored, filepath.Join(ignored, "sub"),
		strings.ToUpper(home), strings.ToLower(ignored), strings.ReplaceAll(home, `\`, "/"), home + `\`,
		home + `\cache\..`, home + `\cache\..\..`, `\\?\` + home, `\\?\` + home + `\cache\..`, `\\.\` + home,
		`\\localhost\` + strings.Replace(home, ":", "$", 1),
		junction(t, home, filepath.Join(dir, "link")), filepath.Join(alias, "users"), filepath.Join(alias, "users", "Persona", "OneDrive", "sub"),
		"", ".", "cache", `\`, filepath.VolumeName(home), filepath.Join(home, "missing"), filepath.Join(home, "cache", "x"),
	} {
		want(t, e.Empty(ctx, path, nil), inventory.OutcomeNotDone, 0)
		want(t, e.Delete(ctx, path, nil), inventory.OutcomeNotDone, 0)
	}
	unchanged(t, home, before)
	want(t, e.Delete(ctx, filepath.Join(home, "cache"), nil), inventory.OutcomeDone, allocated(t, dir))
}

// allocated returns the space of a file of 1 KB on the disk of the test.
func allocated(t *testing.T, dir string) int64 {
	t.Helper()
	path := write(t, kb, dir, "measure")
	handle, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.FILE_READ_ATTRIBUTES, shareAll, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	n, err := newNode(handle)
	if err != nil {
		t.Fatal(err)
	}
	defer n.close()
	return n.size
}

// The real folders of this PC: only the check on the path, never an action.
func TestRealFoldersAreProtected(t *testing.T) {
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	data, err := datadir.Path()
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		t.Fatal(err)
	}
	local := os.Getenv("LOCALAPPDATA")
	refused := []string{`C:\`, `D:\`, home, filepath.Dir(home), filepath.Dir(local), local, os.Getenv("APPDATA"), filepath.Dir(local) + `\LocalLow`,
		system, filepath.Join(system, "System32"), data, filepath.Join(data, "WebView2"), `\\?\UNC\wsl.localhost\x\home`, `\\server\share\x`}
	for _, path := range refused {
		if e.checkPath(path) == nil || e.checkPath(strings.ToUpper(path)) == nil {
			t.Errorf("%s is not protected", path)
		}
	}
	for _, path := range []string{filepath.Join(local, "Temp"), filepath.Join(home, "project"), data + "x"} {
		if err := e.checkPath(path); err != nil {
			t.Errorf("%s is refused: %v", path, err)
		}
	}
}

func TestDevelopmentVersionRefusesOtherFolders(t *testing.T) {
	both(t, func(t *testing.T, act func(*Engine, string) inventory.Outcome) {
		dir := t.TempDir() // Not a test folder for guard.
		write(t, kb, dir, "target", "x")
		before := contents(t, dir)
		outcome := act(&Engine{}, filepath.Join(dir, "target"))
		want(t, outcome, inventory.OutcomeNotDone, 0)
		if !strings.Contains(outcome.Reason, "versione di sviluppo") {
			t.Errorf("reason: %s", outcome.Reason)
		}
		unchanged(t, dir, before)
	})
}

// countdown is cancelled after Err was called n times.
type countdown struct {
	context.Context
	n int
}

func (c *countdown) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

func TestCancel(t *testing.T) {
	e, dir := sandbox(t)
	target := filepath.Join(dir, "target")
	for _, name := range []string{"a", "b", "c"} {
		write(t, 64*kb, target, name)
	}
	before := contents(t, dir)
	want(t, e.Delete(&countdown{ctx, 1}, target, nil), inventory.OutcomeNotDone, 0)
	want(t, e.Empty(&countdown{ctx, 0}, target, nil), inventory.OutcomeNotDone, 0)
	unchanged(t, dir, before)
	want(t, e.Empty(&countdown{ctx, 1}, target, nil), inventory.OutcomePartial, 64*kb)
	// The probe reads two files, then the deletion no longer looks.
	want(t, e.Delete(&countdown{ctx, 2}, target, nil), inventory.OutcomeDone, 2*64*kb)
}

// A file that gets busy after the folder was renamed.
func TestInterruptedDeletionSaysWhatIsLeft(t *testing.T) {
	e, dir := sandbox(t)
	target := filepath.Join(dir, "target")
	write(t, 64*kb, target, "a")
	used := write(t, 64*kb, target, "used")
	moved := ""
	afterRename = func(path string) {
		moved = path
		open(t, filepath.Join(path, filepath.Base(used)), windows.FILE_SHARE_READ)
	}
	defer func() { afterRename = func(string) {} }()

	outcome := e.Delete(ctx, target, nil)
	want(t, outcome, inventory.OutcomePartial, 64*kb)
	if !strings.HasPrefix(filepath.Base(moved), TempPrefix) || filepath.Dir(moved) != dir || !strings.Contains(outcome.Reason, moved) {
		t.Errorf("moved to %s, reason %s", moved, outcome.Reason)
	}
	gone(t, target)
	if left := contents(t, moved); len(left) != 2 {
		t.Errorf("left: %v", left)
	}
}

package cleaner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/deleter"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
)

const kb = 1024

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// fake is a Cleaner that finds only fake programs, with a fake npm cache of two
// files of 64 KB. The folders have names that are difficult to pass to a command.
type fake struct {
	*Cleaner
	root  string
	tools string
	item  inventory.Item
}

func newFake(t *testing.T) fake {
	t.Helper()
	root, err := guard.NewTestFolder()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// A program that was just stopped can hold its files for a moment.
		for range 50 {
			if err = os.RemoveAll(root); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Error(err)
	})
	engine, err := deleter.New()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := folders.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	f := fake{root: root, tools: filepath.Join(root, "Program Files (x86) & co")}
	f.Cleaner = &Cleaner{engine, reader, []string{f.tools}, filepath.Join(root, "work"), time.Minute}
	for _, entry := range catalog.Entries() {
		if entry.Command == "npm cache clean --force" {
			f.item = entry.Item(catalog.Software{})
		}
	}
	f.item.Path = filepath.Join(root, "my cache", "_cacache")
	write(t, filepath.Join(f.item.Path, "a"), strings.Repeat("x", 64*kb))
	write(t, filepath.Join(f.item.Path, "sub", "b"), strings.Repeat("x", 64*kb))
	return f
}

// npm creates a fake npm.cmd in dir, which says that its cache is in folder and
// runs the lines in clean when it has to clean. It records its arguments.
func (f fake) npm(t *testing.T, dir, folder string, clean ...string) {
	t.Helper()
	write(t, filepath.Join(dir, "npm.cmd"), strings.Join(append([]string{
		"@echo off",
		`echo %*>> "%~dp0log.txt"`,
		`if "%1"=="config" echo a notice`,
		`if "%1"=="config" echo ` + folder,
		`if "%1"=="config" exit /b 0`,
	}, clean...), "\r\n")+"\r\n")
}

func (f fake) log(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.tools, "log.txt"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.ReplaceAll(strings.TrimSpace(string(data)), "\r\n", "; ")
}

func (f fake) check(t *testing.T, got inventory.Outcome, state inventory.OutcomeState, freed int64, log string) {
	t.Helper()
	if got.State != state || got.Freed != freed || (got.Reason == "") != (state == inventory.OutcomeDone) {
		t.Errorf("outcome %+v, want %s with %d bytes", got, state, freed)
	}
	if found := f.log(t); found != log {
		t.Errorf("the program was called with %q, want %q", found, log)
	}
}

const both = "config get cache; cache clean --force"

var ctx = context.Background()

func TestOfficialCommand(t *testing.T) {
	f := newFake(t)
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `del "`+filepath.Join(f.item.Path, "a")+`"`, "cd > \"%~dp0cwd.txt\"", "set /p answer=Sure?", "exit /b 0")
	if command := f.Command(ctx, f.item); command != "npm cache clean --force" {
		t.Errorf("command %q", command)
	}
	if err := os.Remove(filepath.Join(f.tools, "log.txt")); err != nil {
		t.Fatal(err)
	}
	f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomeDone, 64*kb, both)
	// What the command leaves stays: the engine does not run after it.
	if _, err := os.Stat(filepath.Join(f.item.Path, "sub", "b")); err != nil {
		t.Error(err)
	}
	if cwd, err := os.ReadFile(filepath.Join(f.tools, "cwd.txt")); err != nil || strings.TrimSpace(string(cwd)) != f.workDir {
		t.Errorf("started in %q, %v", cwd, err)
	}
}

func TestNothingToClean(t *testing.T) {
	f := newFake(t)
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"))
	f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomeDone, 0, both)
}

func TestCommandThatRemovesTheFolder(t *testing.T) {
	f := newFake(t)
	// A file with another name elsewhere frees no space.
	if err := os.Link(filepath.Join(f.item.Path, "a"), filepath.Join(f.root, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `rd /s /q "`+f.item.Path+`"`)
	f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomeDone, 64*kb, both)
}

func TestFailedCommand(t *testing.T) {
	f := newFake(t)
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), "echo the reason 1>&2", "exit /b 3")
	outcome := f.Clean(ctx, f.item, nil)
	f.check(t, outcome, inventory.OutcomeNotDone, 0, both)
	if !strings.Contains(outcome.Reason, "the reason") || !strings.Contains(outcome.Reason, "npm cache clean --force") {
		t.Errorf("reason: %s", outcome.Reason)
	}
	if _, err := os.Stat(filepath.Join(f.item.Path, "a")); err != nil {
		t.Errorf("the folder was emptied: %v", err)
	}

	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `del "`+filepath.Join(f.item.Path, "a")+`"`, "exit /b 1")
	f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomePartial, 64*kb, both+"; "+both)

	// What was removed is never reported as not done, even if it took no space.
	empty := write(t, filepath.Join(f.item.Path, "empty"), "")
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `del "`+empty+`"`, "exit /b 1")
	f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomePartial, 0, both+"; "+both+"; "+both)
}

func TestCommandThatDoesNotEnd(t *testing.T) {
	f := newFake(t)
	late := filepath.Join(f.root, "late")
	// The child of the .cmd file must end too.
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `cmd /c "ping -n 6 127.0.0.1 > nul & echo x> ^"`+late+`^""`)
	f.commandTimeout = 2 * time.Second
	started := time.Now()
	outcome := f.Clean(ctx, f.item, nil)
	f.check(t, outcome, inventory.OutcomeNotDone, 0, both)
	if !strings.Contains(outcome.Reason, errTimeout.Error()) || time.Since(started) > 20*time.Second {
		t.Errorf("after %v: %s", time.Since(started), outcome.Reason)
	}
	time.Sleep(6 * time.Second)
	if _, err := os.Stat(late); err == nil {
		t.Error("the program went on after the timeout")
	}
}

func TestCancelledCommand(t *testing.T) {
	f := newFake(t)
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), "ping -n 30 127.0.0.1 > nul")
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		for strings.Count(f.log(t), ";") == 0 {
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomeNotDone, 0, both)
}

// Every time that the command is not safe to run, the folder is emptied.
func TestEmptiesTheFolder(t *testing.T) {
	const located = "config get cache"
	for name, tt := range map[string]struct {
		prepare func(t *testing.T, f *fake)
		log     string
	}{
		"no program": {func(*testing.T, *fake) {}, ""},
		"acts elsewhere": {func(t *testing.T, f *fake) {
			write(t, filepath.Join(f.root, "other", "_cacache", "x"), "x")
			f.npm(t, f.tools, filepath.Join(f.root, "other"))
		}, located},
		"acts on a folder that is not there": {func(t *testing.T, f *fake) { f.npm(t, f.tools, filepath.Join(f.root, "missing")) }, located},
		"does not say where it acts":         {func(t *testing.T, f *fake) { f.npm(t, f.tools, "undefined") }, located},
		"cannot say where it acts": {func(t *testing.T, f *fake) {
			write(t, filepath.Join(f.tools, "npm.cmd"), "@echo off\r\necho %*>> \"%~dp0log.txt\"\r\nexit /b 1\r\n")
		}, located},
		"program in a repository": {func(t *testing.T, f *fake) {
			f.npm(t, f.tools, filepath.Join(f.root, "my cache"))
			write(t, filepath.Join(f.root, ".git", "HEAD"), "x")
		}, ""},
		"program in a relative folder": {func(t *testing.T, f *fake) {
			f.npm(t, f.tools, filepath.Join(f.root, "my cache"))
			f.programs = []string{"", ".", filepath.Base(f.tools)}
		}, ""},
		"program only in the work folder": {func(t *testing.T, f *fake) { f.npm(t, f.workDir, filepath.Join(f.root, "my cache")) }, ""},
		"command that is not in the catalog": {func(t *testing.T, f *fake) {
			f.npm(t, f.tools, filepath.Join(f.root, "my cache"))
			f.item.CleanupCommand = "npm cache clean --force && calc"
		}, ""},
		"cache without a command": {func(t *testing.T, f *fake) {
			f.npm(t, f.tools, filepath.Join(f.root, "my cache"))
			f.item.CleanupCommand = ""
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			tt.prepare(t, &f)
			f.check(t, f.Clean(ctx, f.item, nil), inventory.OutcomeDone, 128*kb, tt.log)
			if left, err := os.ReadDir(f.item.Path); err != nil || len(left) != 0 {
				t.Errorf("left %v, %v", left, err)
			}
			if f.Command(ctx, f.item) != "" {
				t.Error("it shows a command that does not run")
			}
		})
	}
}

func TestSkippedPathStays(t *testing.T) {
	f := newFake(t)
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `rd /s /q "`+f.item.Path+`"`)
	kept := filepath.Join(f.item.Path, "sub")
	f.check(t, f.Clean(ctx, f.item, []string{kept}), inventory.OutcomeDone, 64*kb, "")
	if _, err := os.Stat(filepath.Join(kept, "b")); err != nil {
		t.Error(err)
	}
}

func TestFileInUse(t *testing.T) {
	f := newFake(t)
	handle, err := windows.CreateFile(windows.StringToUTF16Ptr(filepath.Join(f.item.Path, "a")), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	outcome := f.Clean(ctx, f.item, nil)
	f.check(t, outcome, inventory.OutcomePartial, 64*kb, "")
	if !strings.Contains(outcome.Reason, "In uso, non tolti: 1.") {
		t.Errorf("reason: %s", outcome.Reason)
	}
}

func TestRefusedItems(t *testing.T) {
	f := newFake(t)
	f.npm(t, f.tools, filepath.Join(f.root, "my cache"), `rd /s /q "`+f.item.Path+`"`)
	link := filepath.Join(f.root, "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, f.item.Path).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	outside := write(t, filepath.Join(t.TempDir(), "cache", "x"), "x") // Not a test folder for guard.
	for name, change := range map[string]func(*inventory.Item){
		"blocked":         func(i *inventory.Item) { i.BlockReasons = []string{"motivo"} },
		"not a cache":     func(i *inventory.Item) { i.KnownCache = false },
		"unknown purpose": func(i *inventory.Item) { i.Purpose = "" },
		"in WSL":          func(i *inventory.Item) { i.Distribution = "Prova" },
		"link":            func(i *inventory.Item) { i.Path = link },
		"real folder":     func(i *inventory.Item) { i.Path = filepath.Dir(outside) },
	} {
		item := f.item
		change(&item)
		if outcome := f.Clean(ctx, item, nil); outcome.State != inventory.OutcomeNotDone || outcome.Reason == "" {
			t.Errorf("%s: %+v", name, outcome)
		}
	}
	if log := f.log(t); log != "" {
		t.Errorf("the program was called with %q", log)
	}
	for _, path := range []string{filepath.Join(f.item.Path, "a"), outside} {
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
}

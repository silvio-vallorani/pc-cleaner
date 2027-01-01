package repositories

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/gitstate"
	"pc-cleaner/internal/inventory"
)

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	run(t, "git", append([]string{"-C", dir, "-c", "user.name=Prova", "-c", "user.email=prova@example.com",
		"-c", "protocol.file.allow=always", "-c", "init.defaultBranch=main"}, args...)...)
}

func newReader(t *testing.T) *folders.Reader {
	t.Helper()
	reader, err := folders.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	return reader
}

func TestAnalyze(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir()) // Without short names.
	if err != nil {
		t.Fatal(err)
	}
	at := func(path string) string { return filepath.Join(root, path) }
	git(t, root, "init", "-q", "--bare", at("remotes/a.git"))
	git(t, root, "init", "-q", at("code/a"))
	git(t, at("code/a"), "remote", "add", "origin", at("remotes/a.git"))
	write(t, at("code/a/.gitignore"), 0)
	if err := os.WriteFile(at("code/a/.gitignore"), []byte("build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, at("code/a"), "add", "-A")
	git(t, at("code/a"), "commit", "-qm", "a")
	git(t, at("code/a"), "push", "-q", "-u", "origin", "main")

	git(t, root, "clone", "-q", at("remotes/a.git"), at("code/clean"))
	git(t, at("code/clean"), "submodule", "--quiet", "add", at("remotes/a.git"), "sub")
	git(t, at("code/clean"), "commit", "-qm", "sub")
	git(t, at("code/clean"), "push", "-q")

	write(t, at("code/a/build/out"), 64*1024)
	git(t, root, "init", "-q", at("code/a/build/nested"))
	git(t, root, "init", "-q", at("cache/part-of-the-cache"))
	write(t, at("unknown/big"), 1024)
	write(t, at("denied/x"), 1)
	run(t, "icacls", at("denied"), "/deny", "*S-1-1-0:(RD)")
	t.Cleanup(func() { run(t, "icacls", at("denied"), "/remove:d", "*S-1-1-0") })

	items, warnings, err := Analyze(context.Background(), newReader(t), []string{root, at("missing")}, []string{strings.ToUpper(at("cache"))})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	byPath := map[string]inventory.Item{}
	for _, item := range items {
		name, _ := filepath.Rel(root, item.Path)
		name = filepath.ToSlash(name)
		paths = append(paths, name)
		byPath[name] = item
		if item.Area != inventory.AreaRepositories || !item.IsProposal() || item.ReadState != inventory.ReadComplete || item.ModifiedAt.IsZero() {
			t.Errorf("%s: %+v", name, item)
		}
	}
	if want := []string{"code/a", "code/a/build/nested", "code/clean", "remotes/a.git"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
	if clean := byPath["code/clean"]; !clean.IsSelectable() {
		t.Errorf("clean repository blocked: %q", clean.BlockReasons)
	}
	a := byPath["code/a"]
	if a.IsSelectable() || a.Size < 64*1024 || len(a.IgnoredFiles) != 1 || a.IgnoredFiles[0].Path != "build/" || a.IgnoredFiles[0].Size < 64*1024 {
		t.Errorf("repository with ignored files: %+v", a)
	}
	if len(warnings) != 1 || !strings.HasSuffix(warnings[0], at("denied")) {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestAnalyzeWithoutGit(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a", ".git", "HEAD"), 1)
	t.Setenv("PATH", "")
	items, warnings, err := Analyze(context.Background(), newReader(t), []string{root}, nil)
	if err != nil || len(items) != 1 || !items[0].IsBlocked() || len(warnings) != 1 || !strings.Contains(warnings[0], "Git non è installato") {
		t.Errorf("Analyze() = %+v, %q, %v", items, warnings, err)
	}
}

func TestAnalyzeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Analyze(ctx, newReader(t), []string{t.TempDir()}, nil); err == nil {
		t.Error("no error after the cancellation")
	}
}

func TestGitOpensNoConsole(t *testing.T) {
	inspector, err := gitstate.Local()
	if err != nil {
		t.Skip("git is not installed")
	}
	const createNoWindow = 0x08000000
	attributes := inspector.Command(context.Background(), "version").SysProcAttr
	if attributes == nil || attributes.CreationFlags&createNoWindow == 0 {
		t.Error("git would open a console window")
	}
}

func TestRoots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	roots, err := Roots()
	if err != nil || !slices.Contains(roots, home) {
		t.Errorf("Roots() = %q, %v", roots, err)
	}
}

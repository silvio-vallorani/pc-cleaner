package gitstate

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain isolates git from the configuration of this PC.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "gitstate")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "none"))
	err = os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(`[user]
	name = Prova
	email = prova@example.com
[init]
	defaultBranch = main
[protocol "file"]
	allow = always
[core]
	autocrlf = false
[gc]
	auto = 0
[advice]
	detachedHead = false
`), 0o644)
	if err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func setup(t *testing.T) (Inspector, string) {
	t.Helper()
	t.Parallel()
	inspector, err := Local()
	if err != nil {
		t.Skip("git is not installed")
	}
	return inspector, t.TempDir()
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, name string) {
	t.Helper()
	write(t, filepath.Join(dir, name), name)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", name)
}

// clone returns a repository with one commit, already on its remote.
func clone(t *testing.T, root, name string) string {
	t.Helper()
	remote, dir := filepath.Join(root, name+"-remote"), filepath.Join(root, name)
	git(t, root, "init", "-q", "--bare", remote)
	git(t, root, "init", "-q", dir)
	git(t, dir, "remote", "add", "origin", remote)
	write(t, filepath.Join(dir, ".gitignore"), "*.log\nbuild/\n")
	commit(t, dir, "file")
	git(t, dir, "push", "-q", "-u", "origin", "main")
	return dir
}

func inspect(t *testing.T, g Inspector, dir string) State {
	t.Helper()
	state, err := g.Inspect(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// expect compares the beginning of each reason.
func expect(t *testing.T, state State, want ...string) {
	t.Helper()
	ok := len(state.BlockReasons) == len(want)
	for i := 0; ok && i < len(want); i++ {
		ok = strings.HasPrefix(state.BlockReasons[i], want[i])
	}
	if !ok {
		t.Errorf("BlockReasons = %q, want %q", state.BlockReasons, want)
	}
}

const (
	changes = "Contiene modifiche"
	unsent  = "Contiene commit non inviati: "
	stash   = "Contiene stash"
	ignored = "Contiene file ignorati"
)

func TestInspect(t *testing.T) {
	g, root := setup(t)
	tests := []struct {
		name   string
		change func(t *testing.T, dir string)
		want   []string
	}{
		{"clean", func(*testing.T, string) {}, nil},
		{"clean with a detached HEAD on the remote", func(t *testing.T, dir string) {
			git(t, dir, "checkout", "-q", "--detach")
		}, nil},
		{"modified file", func(t *testing.T, dir string) { write(t, filepath.Join(dir, "file"), "altro") }, []string{changes}},
		{"staged file", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "file"), "altro")
			git(t, dir, "add", "file")
		}, []string{changes}},
		{"deleted file", func(t *testing.T, dir string) { os.Remove(filepath.Join(dir, "file")) }, []string{changes}},
		{"untracked file, hidden by the configuration", func(t *testing.T, dir string) {
			git(t, dir, "config", "status.showUntrackedFiles", "no")
			write(t, filepath.Join(dir, "nuovo"), "x")
		}, []string{changes}},
		{"modified file marked assume-unchanged", func(t *testing.T, dir string) {
			git(t, dir, "update-index", "--assume-unchanged", "file")
			write(t, filepath.Join(dir, "file"), "altro")
		}, []string{unverifiable}},
		{"modified file marked skip-worktree", func(t *testing.T, dir string) {
			git(t, dir, "update-index", "--skip-worktree", "file")
			write(t, filepath.Join(dir, "file"), "altro")
		}, []string{unverifiable}},
		{"clean sparse checkout", func(t *testing.T, dir string) {
			commit(t, dir, "sub/a")
			git(t, dir, "push", "-q")
			git(t, dir, "sparse-checkout", "set", "altrove")
		}, nil},
		{"unsent commit", func(t *testing.T, dir string) { commit(t, dir, "b") }, []string{unsent + "1"}},
		{"unsent commit on another branch", func(t *testing.T, dir string) {
			git(t, dir, "checkout", "-q", "-b", "altro")
			commit(t, dir, "b")
			git(t, dir, "checkout", "-q", "main")
		}, []string{unsent + "1"}},
		{"unsent commit only in a tag", func(t *testing.T, dir string) {
			commit(t, dir, "b")
			git(t, dir, "tag", "v1")
			git(t, dir, "reset", "-q", "--hard", "HEAD~1")
		}, []string{unsent + "1"}},
		{"unsent commit only in a detached HEAD", func(t *testing.T, dir string) {
			git(t, dir, "checkout", "-q", "--detach")
			commit(t, dir, "b")
		}, []string{unsent + "1"}},
		{"no remote", func(t *testing.T, dir string) { git(t, dir, "remote", "remove", "origin") }, []string{unsent + "1"}},
		{"stash", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "file"), "altro")
			git(t, dir, "stash", "-q")
		}, []string{stash}},
		{"ignored file", func(t *testing.T, dir string) { write(t, filepath.Join(dir, "x.log"), "x") }, []string{ignored}},
		{"every reason", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "file"), "altro")
			git(t, dir, "stash", "-q")
			commit(t, dir, "b")
			write(t, filepath.Join(dir, "x.log"), "x")
			write(t, filepath.Join(dir, "nuovo"), "x")
		}, []string{changes, ignored, unsent + "1", stash}},
		{"damaged branch", func(t *testing.T, dir string) {
			commit(t, dir, "b")
			git(t, dir, "branch", "rotto")
			git(t, dir, "reset", "-q", "--hard", "HEAD~1")
			write(t, filepath.Join(dir, ".git", "refs", "heads", "rotto"), "")
		}, []string{unverifiable, unverifiable}},
		{"damaged index", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".git", "index"), "rotto")
		}, []string{unverifiable}},
		{"linked worktree elsewhere", func(t *testing.T, dir string) {
			git(t, dir, "worktree", "add", "-q", "--detach", dir+"-linked")
		}, []string{"Ha worktree collegati"}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := clone(t, root, fmt.Sprint("repo", i))
			tt.change(t, dir)
			expect(t, inspect(t, g, dir), tt.want...)
		})
	}
}

func TestInspectListsIgnoredFiles(t *testing.T) {
	g, root := setup(t)
	dir := clone(t, root, "repo")
	write(t, filepath.Join(dir, "build", "deep", "a"), "x")
	write(t, filepath.Join(dir, "build", "b"), "x")
	write(t, filepath.Join(dir, "però nuovo.log"), "x")
	state := inspect(t, g, dir)
	slices.Sort(state.Ignored)
	if want := []string{"build/", "però nuovo.log"}; !reflect.DeepEqual(state.Ignored, want) {
		t.Errorf("Ignored = %q, want %q", state.Ignored, want)
	}
}

func TestInspectKinds(t *testing.T) {
	g, root := setup(t)
	dir := clone(t, root, "repo")
	linked := filepath.Join(root, "linked")
	git(t, dir, "worktree", "add", "-q", "--detach", linked)

	state := inspect(t, g, linked)
	expect(t, state)
	if state.Kind != LinkedWorktree {
		t.Errorf("linked worktree: Kind = %v", state.Kind)
	}
	commit(t, linked, "b") // Detached: no branch has it.
	expect(t, inspect(t, g, linked), unsent+"1")
	expect(t, inspect(t, g, dir), "Ha worktree collegati", unsent+"1")

	// When the folder of a clean worktree disappears, the repository loses
	// nothing, but git still lists the worktree until it is pruned.
	git(t, linked, "reset", "-q", "--hard", "HEAD~")
	if err := os.RemoveAll(linked); err != nil {
		t.Fatal(err)
	}
	expect(t, inspect(t, g, dir), "Ha worktree collegati")
	git(t, dir, "fsck", "--strict")
	git(t, dir, "worktree", "prune")
	expect(t, inspect(t, g, dir))

	state = inspect(t, g, filepath.Join(root, "repo-remote"))
	expect(t, state, unsent+"1")
	if state.Kind != Bare {
		t.Errorf("bare: Kind = %v", state.Kind)
	}

	empty := filepath.Join(root, "empty")
	git(t, root, "init", "-q", empty)
	if state := inspect(t, g, empty); !state.Empty || len(state.BlockReasons) != 0 {
		t.Errorf("empty repository: %+v", state)
	}

	// A damaged .git must not make git answer for the parent repository.
	broken := filepath.Join(dir, "broken")
	if err := os.MkdirAll(filepath.Join(broken, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	expect(t, inspect(t, g, broken), unverifiable)
	expect(t, inspect(t, g, root), unverifiable)
}

func TestInspectSubmodules(t *testing.T) {
	g, root := setup(t)
	library := clone(t, root, "library")
	dir := clone(t, root, "repo")
	git(t, dir, "submodule", "--quiet", "add", filepath.Join(root, "library-remote"), "libs/x")
	git(t, dir, "commit", "-qm", "submodule")
	git(t, dir, "push", "-q")
	sub := filepath.Join(dir, "libs", "x")

	state := inspect(t, g, dir)
	expect(t, state)
	if !reflect.DeepEqual(state.Submodules, []string{"libs/x"}) {
		t.Errorf("Submodules = %q", state.Submodules)
	}

	write(t, filepath.Join(sub, "x.log"), "x")
	state = inspect(t, g, dir)
	expect(t, state, ignored+" (sottomodulo libs/x)")
	if !reflect.DeepEqual(state.Ignored, []string{"libs/x/x.log"}) {
		t.Errorf("Ignored = %q", state.Ignored)
	}
	os.Remove(filepath.Join(sub, "x.log"))

	write(t, filepath.Join(sub, "file"), "altro")
	expect(t, inspect(t, g, dir), changes+" (sottomodulo libs/x)")
	git(t, sub, "checkout", "-q", "file")

	commit(t, sub, "b")
	expect(t, inspect(t, g, dir), changes, unsent+"1 (sottomodulo libs/x)")
	git(t, sub, "branch", "salvato")
	git(t, sub, "checkout", "-q", "salvato~1")

	// No longer in the working folder, but the commit is still in .git.
	git(t, dir, "submodule", "--quiet", "deinit", "libs/x")
	expect(t, inspect(t, g, dir), unsent+"1 (sottomodulo libs/x)")

	write(t, filepath.Join(sub, "perso"), "x")
	expect(t, inspect(t, g, dir), changes+" (sottomodulo libs/x)", unsent)
	_ = library
}

// contents returns the content and the date of every file in the git folder.
// Windows updates the dates of folders late, so they prove nothing.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			found[path] = ""
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		found[path] = info.ModTime().String() + string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestInspectRunsAndWritesNothing(t *testing.T) {
	g, root := setup(t)
	clone(t, root, "library")
	dir := clone(t, root, "repo")
	git(t, dir, "submodule", "--quiet", "add", filepath.Join(root, "library-remote"), "sub")
	sub := filepath.Join(dir, "sub")
	git(t, dir, "commit", "-qm", "submodule")
	git(t, dir, "push", "-q")

	signal := filepath.Join(root, "signal")
	trap := "touch '" + filepath.ToSlash(signal) + "'; cat"
	for _, repo := range []string{dir, sub} {
		gitDir := git(t, repo, "rev-parse", "--absolute-git-dir")
		hook := filepath.Join(gitDir, "trap.sh")
		write(t, hook, "#!/bin/sh\ntouch '"+filepath.ToSlash(signal)+"'\n")
		os.Chmod(hook, 0o755)
		git(t, repo, "config", "filter.Uno.due.clean", trap)
		git(t, repo, "config", "filter.Uno.due.required", "true")
		write(t, filepath.Join(gitDir, "more"), "[filter \"lungo\"]\n\tprocess = \""+trap+"\"\n")
		git(t, repo, "config", "include.path", "more")
		write(t, filepath.Join(gitDir, "info", "attributes"), "file filter=Uno.due\n.gitignore filter=lungo\n")
		// Same content with another date: git must read them again.
		for _, name := range []string{"file", ".gitignore"} {
			date := time.Now().Add(-time.Hour)
			if err := os.Chtimes(filepath.Join(repo, name), date, date); err != nil {
				t.Fatal(err)
			}
		}

		// The traps work when git is not controlled.
		for _, args := range [][]string{
			{"-c", "filter.lungo.process=", "status"},
			{"-c", "filter.Uno.due.clean=", "-c", "filter.Uno.due.required=false", "status"},
			{"-c", "core.fsmonitor=" + filepath.ToSlash(hook), "-c", "filter.Uno.due.clean=", "-c", "filter.Uno.due.required=false", "-c", "filter.lungo.process=", "status"},
		} {
			exec.Command("git", append([]string{"-C", repo, "--no-optional-locks"}, args...)...).Run()
			if err := os.Remove(signal); err != nil {
				t.Fatalf("the trap does not work with %v: %v", args, err)
			}
		}
		git(t, repo, "config", "core.fsmonitor", filepath.ToSlash(hook))
	}

	before := contents(t, filepath.Join(dir, ".git"))
	state := inspect(t, g, dir)
	if _, err := os.Stat(signal); !os.IsNotExist(err) {
		t.Errorf("the repository ran a program")
	}
	if after := contents(t, filepath.Join(dir, ".git")); !reflect.DeepEqual(before, after) {
		for path := range after {
			if before[path] != after[path] {
				t.Errorf("changed in .git: %s: %.60q, before %.60q", path, after[path], before[path])
			}
		}
		t.Errorf("the files in .git changed: %d, before %d", len(after), len(before))
	}
	expect(t, state)

	// A name that cannot be disabled.
	git(t, dir, "config", "filter.a=b.clean", trap)
	expect(t, inspect(t, g, dir), unverifiable)
	if _, err := os.Stat(signal); !os.IsNotExist(err) {
		t.Errorf("the repository ran a program")
	}
}

func TestInspectCancelled(t *testing.T) {
	g, root := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.Inspect(ctx, root); err == nil {
		t.Error("no error after the cancellation")
	}
}

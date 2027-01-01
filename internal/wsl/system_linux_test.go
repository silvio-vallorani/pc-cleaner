package wsl

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/plan"
)

// recordedSystem works on a fake distribution and never changes it: what the
// deleter would run is only written down.
func recordedSystem(t *testing.T) (system, string, *[]string) {
	t.Helper()
	d := fake(t)
	// The name that guard wants for a test folder.
	d.root = filepath.Join(d.root, "pc-cleaner-test-wsl")
	home := d.root + "/home/persona"
	t.Setenv("HOME", home)
	write(t, home+"/.profile", 1)
	write(t, d.root+"/usr/bin/ls", 1)
	write(t, d.root+"/var/lib/dpkg/info/base-files.list", 1)
	if err := guard.AllowWSLTestFolder("Prova", d.root); err != nil {
		t.Fatal(err)
	}
	var calls []string
	command := d.command
	d.command = func(ctx context.Context, args ...string) *exec.Cmd {
		if args[0] == "env" && args[1] == "LC_ALL=C" { // Only the deleter starts so.
			calls = append(calls, strings.Join(args[2:], " "))
			args = []string{"true"}
		}
		return command(ctx, args...)
	}
	return system{d, &Systems{newDistribution: func(string) distribution { return d }}}, home, &calls
}

func TestForbiddenFoldersInWSL(t *testing.T) {
	s, home, calls := recordedSystem(t)
	write(t, home+"/folder/x", 1)
	write(t, home+"/.cache/x/x", 1)
	write(t, home+"/file", 1)
	if err := os.Symlink(home+"/folder", home+"/link"); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{
		"/", "", "/usr", "/home", s.root, s.root + "/usr", home, home + "/", home + "/folder/..", home + "/folder/../../..",
		home + "/.cache", home + "/link", "folder", home + "/missing", home + "/file",
	} {
		if got := s.Delete(context.Background(), folder, nil); got.State != inventory.OutcomeNotDone || got.Reason == "" {
			t.Errorf("Delete(%q) = %+v", folder, got)
		}
		if got := s.Empty(context.Background(), folder, nil); got.State != inventory.OutcomeNotDone || got.Reason == "" {
			t.Errorf("Empty(%q) = %+v", folder, got)
		}
	}
	busy, err := os.Open(home + "/folder/x")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if got := s.Delete(context.Background(), home+"/folder", nil); !strings.Contains(got.Reason, "la sta usando") {
		t.Errorf("folder in use: %+v", got)
	}
	if len(*calls) != 0 {
		t.Errorf("calls = %q", *calls)
	}
}

func TestPlanInWSL(t *testing.T) {
	s, home, calls := recordedSystem(t)
	write(t, home+"/.cline/big/x", mb)
	write(t, home+"/.cline/y", 1)
	write(t, home+"/.qwen/x", 1)
	write(t, home+"/.cache/node-gyp/x", mb)
	for _, name := range []string{"repo", "changed"} {
		git(t, "init", "-q", home+"/"+name)
	}
	// A clean linked worktree, whose repository is elsewhere.
	git(t, "init", "-q", home+"/main")
	git(t, "-C", home+"/main", "commit", "-q", "--allow-empty", "-m", "a")
	git(t, "-C", home+"/main", "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "-C", home+"/main", "remote", "add", "origin", "/missing")
	git(t, "-C", home+"/main", "worktree", "add", "-q", "--detach", home+"/linked")

	items, found, _, err := s.analyze(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	scan := &inventory.Scan{Format: inventory.CurrentFormat, Date: time.Now(), Items: items, Links: found}
	planner := &plan.Planner{Scan: func() (*inventory.Scan, error) { return scan, nil }, System: s.all.System}
	var ids []inventory.ItemID
	for _, name := range []string{".cline", ".qwen", ".cache/node-gyp", "repo", "changed", "linked"} {
		n := slices.IndexFunc(items, func(item inventory.Item) bool { return item.Path == home+"/"+name })
		if n < 0 {
			t.Fatalf("%s is not an item: %+v", name, items)
		}
		ids = append(ids, items[n].ID())
	}
	got, err := planner.Prepare(context.Background(), ids, func(int, int, string) {})
	if err != nil || len(got.Items) != len(ids) || len(got.Refused) != 0 {
		t.Fatalf("items %+v\nrefused %+v, %v", got.Items, got.Refused, err)
	}
	for _, item := range got.Items {
		if item.Path == home+"/.cline" && (item.Action != inventory.ActionDelete || len(item.Contents) != 2 || item.Contents[0].Path != home+"/.cline/big" || !around(item.Size, mb)) {
			t.Errorf("%+v", item)
		}
	}

	// Changes between the plan and its execution.
	write(t, home+"/changed/new", 1)
	write(t, home+"/.local/bin/qwen", 1)
	s.all.software = nil // As after a minute.
	if _, err := planner.Execute(context.Background(), got.Code, nil, func(int, int, string) {}); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(*calls, "\n")
	for _, name := range []string{".cline", "repo", "linked", ".cache/node-gyp"} {
		if !strings.Contains(all, home+"/"+name+" ") {
			t.Errorf("no action on %s:\n%s", name, all)
		}
	}
	for _, name := range []string{"changed", ".qwen", "main"} {
		if strings.Contains(all, home+"/"+name) {
			t.Errorf("action on %s:\n%s", name, all)
		}
	}
}

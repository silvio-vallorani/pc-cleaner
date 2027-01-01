package wsl

import (
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/plan"
)

// These tests really empty and delete, only inside a folder that each of them
// creates in the temporary folder.

// fakeSystem is like fake, in a folder where a development version may act.
// change, if set, replaces the arguments of each program.
func fakeSystem(t *testing.T, change func(args []string) []string) (system, string) {
	t.Helper()
	root, err := os.MkdirTemp("", "pc-cleaner-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.WalkDir(root, func(path string, entry os.DirEntry, _ error) error {
			if entry != nil && entry.IsDir() {
				os.Chmod(path, 0o755)
			}
			return nil
		})
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	if err := guard.AllowWSLTestFolder("Prova", root); err != nil {
		t.Fatal(err)
	}
	d := fake(t)
	d.root = root
	home := root + "/home/persona"
	t.Setenv("HOME", home)
	write(t, home+"/.profile", 1)
	write(t, root+"/usr/bin/ls", 1)
	write(t, root+"/var/lib/dpkg/info/base-files.list", 1)
	command := d.command
	d.command = func(ctx context.Context, args ...string) *exec.Cmd {
		if change != nil {
			args = change(args)
		}
		return command(ctx, args...)
	}
	return system{d, &Systems{newDistribution: func(string) distribution { return d }}}, home
}

func exists(name string) bool {
	_, err := os.Lstat(name)
	return err == nil
}

// strangeNames would do harm if a program read them as options or a shell ran them.
var strangeNames = []string{"-rf", "--help", "con spazi", "'apici' \"doppi\"", "a\ncapo", "$HOME `x`", "*", `\`, "[a]"}

// fill puts strange names, links to the outside and a read-only folder in folder.
// It returns a function that checks that the outside did not change.
func fill(t *testing.T, folder string) func() {
	t.Helper()
	outside := folder + "-outside"
	write(t, outside+"/dir/file", 10)
	write(t, folder+"/big", mb)
	for _, name := range strangeNames {
		write(t, filepath.Join(folder, name, name), 1)
	}
	write(t, folder+"/read-only/x", 1)
	for link, target := range map[string]string{"link": outside, "file-link": outside + "/dir/file", "up": "..", "broken": "/missing"} {
		if err := os.Symlink(target, filepath.Join(folder, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(outside+"/dir/file", folder+"/hard"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(folder+"/read-only", 0o555); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if data, err := os.ReadFile(outside + "/dir/file"); err != nil || len(data) != 10 {
			t.Errorf("outside the folder: %q, %v", data, err)
		}
	}
}

func TestEmpty(t *testing.T) {
	s, home := fakeSystem(t, nil)
	folder := home + "/-strano 'x' *"
	unchanged := fill(t, folder)
	skip := folder + "/keep [x]*/inner"
	write(t, skip+"/deep/file", 1)
	write(t, folder+"/keep [x]*/other", 1)
	busy, err := os.Open(folder + "/con spazi/con spazi")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	got := s.Empty(context.Background(), folder, []string{skip})
	if got.State != inventory.OutcomePartial || got.Reason != "In uso, non tolti: 1." || got.Freed < mb || got.Freed > 2*mb {
		t.Errorf("%+v", got)
	}
	unchanged()
	var left []string
	filepath.WalkDir(folder, func(path string, _ os.DirEntry, _ error) error {
		left = append(left, strings.TrimPrefix(path, folder))
		return nil
	})
	if want := []string{"", "/con spazi", "/con spazi/con spazi", "/keep [x]*", "/keep [x]*/inner", "/keep [x]*/inner/deep", "/keep [x]*/inner/deep/file"}; !slices.Equal(left, want) {
		t.Errorf("left %q, want %q", left, want)
	}

	busy.Close()
	if got := s.Empty(context.Background(), folder, nil); got.State != inventory.OutcomeDone || got.Reason != "" {
		t.Errorf("without anything in use: %+v", got)
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 0 {
		t.Errorf("the folder must stay, empty: %v, %v", entries, err)
	}
}

func TestDelete(t *testing.T) {
	s, home := fakeSystem(t, nil)
	folder := home + "/-strano\n'x' *"
	unchanged := fill(t, folder)
	busy, err := os.Open(folder + "/big")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Delete(context.Background(), folder, nil); got.State != inventory.OutcomeNotDone || !strings.Contains(got.Reason, "la sta usando") || !exists(folder+"/big") {
		t.Errorf("folder in use: %+v", got)
	}
	busy.Close()
	if got := s.Delete(context.Background(), folder, []string{folder + "/big"}); got.State != inventory.OutcomeNotDone || !exists(folder+"/big") {
		t.Errorf("with something to keep: %+v", got)
	}
	if got := s.Delete(context.Background(), folder, nil); got.State != inventory.OutcomeDone || got.Reason != "" || got.Freed < mb || got.Freed > 2*mb {
		t.Errorf("%+v", got)
	}
	unchanged()
	var left []string
	entries, err := os.ReadDir(home)
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if want := []string{filepath.Base(folder) + "-outside", ".profile"}; err != nil || !slices.Equal(left, want) {
		t.Errorf("left %q, want %q, %v", left, want, err)
	}
}

// A read-only folder that chmod cannot change plays the part of another user's.
func TestFilesOfAnotherUser(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can remove everything")
	}
	s, home := fakeSystem(t, func(args []string) []string {
		if slices.Contains(args, "chmod") {
			return []string{"false"}
		}
		return args
	})
	for _, name := range []string{"emptied", "deleted"} {
		write(t, home+"/"+name+"/theirs/file", 1)
		write(t, home+"/"+name+"/mine", mb)
		if err := os.Chmod(home+"/"+name+"/theirs", 0o555); err != nil {
			t.Fatal(err)
		}
	}
	got := s.Empty(context.Background(), home+"/emptied", nil)
	if got.State != inventory.OutcomePartial || !strings.Contains(got.Reason, "Non eliminabili: 1.") || got.Freed < mb ||
		exists(home+"/emptied/mine") || !exists(home+"/emptied/theirs/file") {
		t.Errorf("Empty() = %+v", got)
	}
	got = s.Delete(context.Background(), home+"/deleted", nil)
	left, _ := filepath.Glob(home + "/pc-cleaner-delete-*")
	if got.State != inventory.OutcomePartial || got.Freed < mb || len(left) != 1 || !strings.Contains(got.Reason, left[0]) ||
		exists(left[0]+"/mine") || !exists(left[0]+"/theirs/file") {
		t.Errorf("Delete() = %+v, left %q", got, left)
	}
}

func TestLostAnswerOfTheRename(t *testing.T) {
	s, home := fakeSystem(t, func(args []string) []string {
		if slices.Contains(args, "mv") {
			return append([]string{"sh", "-c", `"$@"; exit 1`, "sh"}, args...)
		}
		return args
	})
	write(t, home+"/folder/x", 1)
	got := s.Delete(context.Background(), home+"/folder", nil)
	left, _ := filepath.Glob(home + "/pc-cleaner-delete-*/x")
	if got.State != inventory.OutcomePartial || !strings.Contains(got.Reason, "pc-cleaner-delete-") || len(left) != 1 {
		t.Errorf("%+v, left %q", got, left)
	}
}

func TestOtherFileSystemInside(t *testing.T) {
	mount := ""
	s, home := fakeSystem(t, func(args []string) []string {
		if args[0] == "cat" {
			return []string{"printf", "%s", "22 1 8:32 / / rw - ext4 /dev/sdc rw\n25 22 0:5 / " + mount + " rw - tmpfs none rw\n"}
		}
		return args
	})
	// The whole home is elsewhere, such as on a Windows drive.
	mount = path.Dir(home)
	write(t, home+"/folder/x", 1)
	for _, got := range []inventory.Outcome{s.Delete(context.Background(), home+"/folder", nil), s.Empty(context.Background(), home+"/folder", nil)} {
		if got.State != inventory.OutcomeNotDone || !strings.Contains(got.Reason, "altro file system") || !exists(home+"/folder/x") {
			t.Errorf("home on another file system: %+v", got)
		}
	}
	mount = home + "/folder/mounted"
	write(t, mount+"/x", 1)
	write(t, home+"/folder/x", 1)
	for _, folder := range []string{home + "/folder", mount} {
		if got := s.Delete(context.Background(), folder, nil); got.State != inventory.OutcomeNotDone {
			t.Errorf("Delete(%q) = %+v", folder, got)
		}
	}
	if got := s.Empty(context.Background(), home+"/folder", nil); got.State != inventory.OutcomeDone || exists(home+"/folder/x") || !exists(mount+"/x") {
		t.Errorf("Empty() = %+v", got)
	}
}

func TestExecutePlanInWSL(t *testing.T) {
	s, home := fakeSystem(t, nil)
	write(t, home+"/.cline/big/x", mb)
	write(t, home+"/.qwen/x", 1)
	write(t, home+"/.cache/uv/x", mb)
	git(t, "init", "-q", home+"/.cache/uv/part-of-the-cache")
	write(t, home+"/.cache/uv/part-of-the-cache/new", 1)
	for _, name := range []string{"repo", "changed"} {
		git(t, "init", "-q", home+"/"+name)
	}

	items, found, _, err := s.analyze(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	scan := &inventory.Scan{Format: inventory.CurrentFormat, Date: time.Now(), Items: items, Links: found}
	planner := &plan.Planner{Scan: func() (*inventory.Scan, error) { return scan, nil }, System: s.all.System}
	var ids []inventory.ItemID
	for _, name := range []string{".cline", ".qwen", ".cache/uv", "repo", "changed"} {
		n := slices.IndexFunc(items, func(item inventory.Item) bool { return item.Path == home+"/"+name })
		if n < 0 {
			t.Fatalf("%s is not an item: %+v", name, items)
		}
		ids = append(ids, items[n].ID())
	}
	got, err := planner.Prepare(context.Background(), ids, func(int, int, string) {})
	if err != nil || len(got.Items) != len(ids) {
		t.Fatalf("%+v, %v", got, err)
	}

	// Changes between the plan and its execution.
	write(t, home+"/changed/new", 1)
	write(t, home+"/.local/bin/qwen", 1)
	s.all.software = nil // As after a minute.
	result, err := planner.Execute(context.Background(), got.Code, nil, func(int, int, string) {})
	if err != nil || len(result.Outcomes) != len(ids) {
		t.Fatalf("%+v, %v", result, err)
	}
	for _, outcome := range result.Outcomes {
		stays := outcome.Path == home+"/changed" || outcome.Path == home+"/.qwen"
		if stays != (outcome.State == inventory.OutcomeNotDone) || stays != (outcome.Reason != "") {
			t.Errorf("%+v", outcome)
		}
	}
	for name, want := range map[string]bool{
		"/changed/new": true, "/.qwen/x": true, "/.cache/uv": true, "/.profile": true,
		"/.cache/uv/x": false, "/.cache/uv/part-of-the-cache": false, "/.cline": false, "/repo": false,
	} {
		if exists(home+name) != want {
			t.Errorf("%s: exists = %v", name, !want)
		}
	}
}

func TestOfficialCommands(t *testing.T) {
	const script = "#!/bin/sh\necho \"$@\" >> \"$HOME/calls\"\n"
	for name, tt := range map[string]struct {
		program string // Empty: not installed.
		in      string
		state   inventory.OutcomeState
		command bool
		emptied bool
	}{
		"command":       {script + `if [ "$2" = dir ]; then echo notice; echo "$HOME/.cache/uv"; else rm "$HOME/.cache/uv/x"; fi`, ".local/bin", inventory.OutcomeDone, true, true},
		"absent":        {"", "", inventory.OutcomeDone, false, true},
		"elsewhere":     {script + `echo "$HOME/.cache/other"`, ".local/bin", inventory.OutcomeDone, false, true},
		"failed":        {script + `if [ "$2" = dir ]; then echo "$HOME/.cache/uv"; else echo guasto >&2; exit 3; fi`, ".local/bin", inventory.OutcomeNotDone, true, false},
		"in repository": {script + `echo "$HOME/.cache/uv"`, "go/bin", inventory.OutcomeDone, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			s, home := fakeSystem(t, nil)
			write(t, home+"/.cache/uv/x", mb)
			write(t, home+"/go/.git/x", 1)
			if tt.program != "" {
				program := home + "/" + tt.in + "/uv"
				write(t, program, 1)
				if err := os.WriteFile(program, []byte(tt.program), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			items, _, _, err := s.analyze(context.Background())
			n := slices.IndexFunc(items, func(item inventory.Item) bool { return item.Path == home+"/.cache/uv" })
			if err != nil || n < 0 {
				t.Fatalf("%+v, %v", items, err)
			}
			if got := s.Command(context.Background(), items[n]); (got != "") != tt.command {
				t.Errorf("Command() = %q", got)
			}
			got := s.Clean(context.Background(), items[n], nil)
			if got.State != tt.state || (got.Freed >= mb) != tt.emptied || exists(home+"/.cache/uv/x") == tt.emptied || (got.Reason == "") != tt.emptied {
				t.Errorf("Clean() = %+v", got)
			}
			calls, _ := os.ReadFile(home + "/calls")
			if strings.Contains(string(calls), "cache clean") != tt.command {
				t.Errorf("calls = %q", calls)
			}
		})
	}
}

// The answer of the distribution can be cut when it is busy. What was removed
// must never be reported as not done.
func TestInterruptedMeasure(t *testing.T) {
	for name, tt := range map[string]struct {
		cut    int // How many measures after the action are cut.
		failed bool
		state  inventory.OutcomeState
	}{
		"once":                    {1, false, inventory.OutcomeDone},
		"always":                  {100, false, inventory.OutcomePartial},
		"always, command failed":  {100, true, inventory.OutcomePartial},
		"once, command failed":    {1, true, inventory.OutcomePartial},
		"never, only empty files": {0, false, inventory.OutcomeDone},
	} {
		t.Run(name, func(t *testing.T) {
			acted, cut, deletions := false, 0, 0
			s, home := fakeSystem(t, func(args []string) []string {
				switch {
				case slices.Contains(args, "-delete") || args[0] == "timeout" && slices.Contains(args, "clean"):
					acted = true
					deletions++
				case acted && args[0] == "find" && slices.Contains(args, lastRead) && cut < tt.cut:
					cut++
					return []string{"true"}
				}
				return args
			})
			folder := home + "/.cache/uv"
			write(t, folder+"/empty", 0)
			if tt.failed {
				program := home + "/.local/bin/uv"
				write(t, program, 1)
				script := "#!/bin/sh\nif [ \"$2\" = dir ]; then echo \"$HOME/.cache/uv\"; else rm \"$HOME/.cache/uv/empty\"; exit 3; fi"
				if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			item := inventory.Item{Area: inventory.AreaWSL, Distribution: "Prova", Path: folder, Purpose: "Pacchetti Python scaricati da uv",
				Reason: "r", KnownCache: true, CleanupCommand: "uv cache clean"}
			got := s.Clean(context.Background(), item, nil)
			if got.State != tt.state || (got.Reason == "") != (tt.state == inventory.OutcomeDone) || exists(folder+"/empty") {
				t.Errorf("Clean() = %+v", got)
			}
			if deletions != 1 {
				t.Errorf("%d deletions, want 1", deletions)
			}
		})
	}
}

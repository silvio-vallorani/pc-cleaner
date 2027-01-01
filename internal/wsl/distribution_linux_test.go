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

	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/links"
)

const mb = 1 << 20

func write(t *testing.T, name string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(strings.Repeat("x", size)), 0o755); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Prova", "-c", "user.email=prova@example.com"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// fake is a folder that looks like the root of a distribution.
func fake(t *testing.T) distribution {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root+"/home/persona")
	write(t, root+"/home/persona/.profile", 1)
	write(t, root+"/usr/bin/ls", 1)
	write(t, root+"/var/lib/dpkg/info/base-files.list", 1)
	return distribution{
		name: "Prova",
		root: root,
		command: func(ctx context.Context, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, args[0], args[1:]...)
		},
		timeout:     20 * time.Second,
		unknownOver: 5 * mb,
	}
}

// analyze returns the items by path inside the fake distribution.
func analyze(t *testing.T, d distribution) (map[string]inventory.Item, []string) {
	t.Helper()
	items, found, warnings, err := d.analyze(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	links.Block(items, found)
	byPath := map[string]inventory.Item{}
	for _, item := range items {
		isRepository := strings.Contains(strings.ToLower(item.Purpose), "repository git")
		if (item.Area == inventory.AreaRepositories) != isRepository || !isRepository && item.Area != inventory.AreaWSL || item.Distribution != "Prova" {
			t.Errorf("area or distribution: %+v", item)
		}
		byPath[strings.TrimPrefix(item.Path, d.root)] = item
	}
	return byPath, warnings
}

func around(size int64, want int) bool { return size >= int64(want) && size < int64(want)+mb/2 }

func TestNothingIsCountedTwice(t *testing.T) {
	d := fake(t)
	home := d.root + "/home/persona"
	write(t, home+"/.cache/pip/a", 2*mb)
	git(t, "init", "-q", home+"/code/repo")
	write(t, home+"/code/repo/file", 3*mb)
	git(t, "init", "-q", home+"/code/repo/inner")
	write(t, home+"/code/repo/inner/file", 1*mb)
	git(t, "init", "-q", home+"/.cache/pip/part-of-the-cache")
	write(t, home+"/big unknown/x", 6*mb)
	write(t, home+"/small unknown/x", 4*mb)
	write(t, d.root+"/mnt/c/x", 9*mb)
	if err := os.Link(home+"/small unknown/x", home+"/small unknown/y"); err != nil {
		t.Fatal(err)
	}

	// A package installed with a link to the cache, like pnpm and uv do.
	if err := os.Link(home+"/.cache/pip/a", home+"/code/repo/a"); err != nil {
		t.Fatal(err)
	}

	items, warnings := analyze(t, d)
	if len(warnings) != 0 {
		t.Errorf("warnings: %q", warnings)
	}
	var total int64
	for path, want := range map[string]int{
		"/home/persona":                 4 * mb,
		"/home/persona/.cache/pip":      2 * mb,
		"/home/persona/code/repo":       3 * mb,
		"/home/persona/code/repo/inner": 1 * mb,
		"/home/persona/big unknown":     6 * mb,
		"/usr":                          0,
		"/var":                          0,
	} {
		if item, ok := items[path]; !ok || !around(item.Size, want) || item.ReadState != inventory.ReadComplete {
			t.Errorf("%s: %+v, want about %d", path, item, want)
		}
		total += items[path].Size
	}
	if len(items) != 7 {
		t.Errorf("%d items: %+v", len(items), items)
	}
	if !around(total, 16*mb) {
		t.Errorf("total = %d", total)
	}
	if cache := items["/home/persona/.cache/pip"]; !cache.IsSelectable() || !cache.KnownCache || !cache.SharedSize {
		t.Errorf("cache: %+v", cache)
	}
	if unknown := items["/home/persona/big unknown"]; unknown.Purpose != "" || unknown.IsProposal() {
		t.Errorf("unknown folder: %+v", unknown)
	}
}

func TestVeryBigUnknownFolderIsSplit(t *testing.T) {
	d := fake(t)
	d.unknownOver = mb
	home := d.root + "/home/persona"
	write(t, home+"/work/trials/one/deep/x", 7*mb)
	write(t, home+"/work/trials/two/x", 5*mb)
	write(t, home+"/work/trials/small/x", mb/2)
	write(t, home+"/medium/part/x", 9*mb)
	items, _ := analyze(t, d)
	for path, want := range map[string]int{
		"/home/persona/work/trials/one": 7 * mb,
		"/home/persona/work/trials/two": 5 * mb,
		"/home/persona/medium":          9 * mb,
		"/home/persona":                 mb / 2, // What is left of the folders that were split.
	} {
		if item, ok := items[path]; !ok || !around(item.Size, want) {
			t.Errorf("%s: %+v, want about %d", path, item, want)
		}
	}
	for path := range items {
		if strings.HasSuffix(path, "/deep") || strings.HasSuffix(path, "/part") || strings.HasSuffix(path, "/small") {
			t.Errorf("unexpected item %s", path)
		}
	}
}

func TestLeftovers(t *testing.T) {
	d := fake(t)
	home := d.root + "/home/persona"
	write(t, home+"/.qwen/x", 1)
	write(t, home+"/.openhands/x", 1)
	write(t, home+"/.local/node/bin/qwen", 1)
	write(t, home+"/.cline/x", 1)

	items, _ := analyze(t, d)
	if item := items["/home/persona/.cline"]; !item.IsSelectable() {
		t.Errorf("absent program: %+v", item)
	}
	for _, path := range []string{"/home/persona/.qwen", "/home/persona/.openhands"} {
		if item, ok := items[path]; !ok || item.IsProposal() {
			t.Errorf("%s: installed or unknown, but %+v", path, item)
		}
	}

	// Not everything can be read: absence proves nothing.
	if os.Getuid() == 0 {
		t.Skip("root can read everything")
	}
	hidden := d.root + "/opt/hidden"
	write(t, hidden+"/bin/x", 1)
	os.Chmod(hidden, 0)
	defer os.Chmod(hidden, 0o755)
	items, warnings := analyze(t, d)
	if item, ok := items["/home/persona/.cline"]; !ok || item.IsProposal() {
		t.Errorf("unknown because of an unreadable folder: %+v", item)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], hidden) {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestStrangeNamesAndUnreadableFolders(t *testing.T) {
	d := fake(t)
	home := d.root + "/home/persona"
	strange := home + "/però \"due\" 'tre'\na capo $HOME `x` \\n *"
	git(t, "init", "-q", strange)
	write(t, strange+"/.gitignore", 0)
	os.WriteFile(strange+"/.gitignore", []byte("*.log\nbuild/\n"), 0o644)
	write(t, strange+"/con spazi\n.log", 1*mb)
	write(t, strange+"/build/x", 2*mb)
	write(t, d.root+"/root/x", 1)
	write(t, home+"/data/private/x", 1)
	os.Chmod(d.root+"/root", 0)
	os.Chmod(home+"/data/private", 0)
	defer os.Chmod(d.root+"/root", 0o755)
	defer os.Chmod(home+"/data/private", 0o755)

	items, _ := analyze(t, d)
	repo, ok := items[strings.TrimPrefix(strange, d.root)]
	if !ok || !around(repo.Size, 3*mb) {
		t.Fatalf("repository with a strange name: %+v", items)
	}
	if want := []string{"Contiene modifiche", "Contiene file ignorati"}; !slices.Equal(repo.BlockReasons, want) {
		t.Errorf("BlockReasons = %q, want %q", repo.BlockReasons, want)
	}
	if len(repo.IgnoredFiles) != 2 {
		t.Fatalf("IgnoredFiles = %+v", repo.IgnoredFiles)
	}
	for _, file := range repo.IgnoredFiles {
		want := map[string]int{"con spazi\n.log": 1 * mb, "build/": 2 * mb}[file.Path]
		if want == 0 || !around(file.Size, want) {
			t.Errorf("ignored: %+v", file)
		}
	}
	if os.Getuid() != 0 {
		if item := items["/root"]; item.ReadState != inventory.ReadUnreadable {
			t.Errorf("unreadable folder: %+v", item)
		}
		if item := items["/home/persona"]; item.ReadState != inventory.ReadPartial {
			t.Errorf("home with an unreadable folder: %+v", item)
		}
	}
}

func TestWithoutGit(t *testing.T) {
	d := fake(t)
	git(t, "init", "-q", d.root+"/home/persona/repo")
	command := d.command
	d.command = func(ctx context.Context, args ...string) *exec.Cmd {
		if args[0] == "git" {
			args = []string{"false"}
		}
		return command(ctx, args...)
	}
	items, warnings := analyze(t, d)
	if item := items["/home/persona/repo"]; !item.IsBlocked() {
		t.Errorf("repository without git: %+v", item)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "git non è installato") {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestDistributionThatDoesNotAnswer(t *testing.T) {
	for _, silent := range []string{"printenv", "find"} {
		d := fake(t)
		d.timeout = 300 * time.Millisecond
		command := d.command
		d.command = func(ctx context.Context, args ...string) *exec.Cmd {
			if args[0] == silent {
				args = []string{"sleep", "30"}
			}
			return command(ctx, args...)
		}
		start := time.Now()
		items, warnings := analyze(t, d)
		if len(items) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0], errTimeout.Error()) || time.Since(start) > 5*time.Second {
			t.Errorf("%s: %v, %q after %v", silent, items, warnings, time.Since(start))
		}
	}
}

func TestInterruptedReading(t *testing.T) {
	d := fake(t)
	out, _ := exec.Command("find", findArgs(d.root)[1:]...).Output()
	for _, size := range []int{0, 10, len(out) / 2, strings.LastIndex(strings.TrimSuffix(string(out), "\x00"), "\x00") + 1} {
		tree := newTree(d.root, d.root+"/home/persona", nil)
		if err := tree.read(strings.NewReader(string(out[:size])), func(string, int, int64) {}); err == nil {
			t.Errorf("no error with %d bytes of %d", size, len(out))
		}
	}
}

func TestParseMounts(t *testing.T) {
	mounts := parseMounts("22 1 8:32 / / rw - ext4 /dev/sdc rw\n25 22 0:5 / /home/con\\040spazi rw - tmpfs none rw\n26 22 8:32 /snap /snap rw - ext4 /dev/sdc rw\n")
	if len(mounts) != 1 || !mounts["/home/con spazi"] {
		t.Errorf("mounts = %v", mounts)
	}
	tree := newTree("/", "/home/con spazi", mounts)
	for _, record := range []string{"d 8 3 1 1.5 /", "d 8 3 2 1.5 /home", "d 8 3 3 1.5 /home/con spazi", "f 8 1 4 1.5 /home/con spazi/x"} {
		if _, _, err := tree.add(record); err != nil {
			t.Fatal(err)
		}
	}
	if m, _ := tree.measure(tree.dirs["/"], nil, nil); m.size != 2*8*512 {
		t.Errorf("a mounted folder was counted: %+v", m)
	}
	if _, err := tree.ReadDir("/home/con spazi/repo/.git/modules"); err == nil || os.IsNotExist(err) {
		t.Errorf("a folder that was not read is not a missing folder: %v", err)
	}
}

func TestUsedThroughLinks(t *testing.T) {
	d := fake(t)
	home := d.root + "/home/persona"
	link := func(target, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"to-item", "to-subfolder", "internal", "unused"} {
		git(t, "init", "-q", home+"/"+name)
		write(t, home+"/"+name+"/.git/sub/x", 1)
	}
	write(t, home+"/.cache/pip/sub/x", 1)
	strange := home + "/links/con spazi\na capo"
	link(home+"/to-item", strange)
	link("../to-subfolder/.git/sub", home+"/links/b")
	link(home+"/.cache/pip/sub", home+"/links/c")
	link(home+"/missing", home+"/links/broken")
	link("sub", home+"/internal/.git/link")

	// A worktree somewhere else: without the repository it does not work.
	git(t, "init", "-q", home+"/main")
	git(t, "-C", home+"/main", "commit", "-q", "--allow-empty", "-m", "a")
	git(t, "-C", home+"/main", "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "-C", home+"/main", "remote", "add", "origin", "/missing")
	git(t, "-C", home+"/main", "worktree", "add", "-q", "--detach", home+"/elsewhere")

	items, warnings := analyze(t, d)
	if len(warnings) != 0 {
		t.Errorf("warnings: %q", warnings)
	}
	for name, want := range map[string][]string{
		"to-item":      {"È usata tramite un collegamento da " + strange + " (WSL Prova)"},
		"to-subfolder": {"È usata tramite un collegamento da " + home + "/links/b (WSL Prova)"},
		"internal":     nil,
		"unused":       nil,
		".cache/pip":   nil,
		"main":         {"Ha worktree collegati, che senza il repository non funzionano: 1"},
		"elsewhere":    nil,
	} {
		item, ok := items["/home/persona/"+name]
		if !ok || !slices.Equal(item.BlockReasons, want) {
			t.Errorf("%s: found %v, BlockReasons = %q, want %q", name, ok, item.BlockReasons, want)
		}
	}
}

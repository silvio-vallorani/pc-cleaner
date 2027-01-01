package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/repositories"
)

const kb = 1024

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fake returns a Scanner that searches repositories only in a new folder. The
// other analyses find the items in found, measured like the real ones.
func fake(t *testing.T, found map[string]inventory.Item) (Scanner, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // Without short names.
	if err != nil {
		t.Fatal(err)
	}
	return Scanner{
		NewReader: folders.NewReader,
		Caches: func(*folders.Reader) ([]string, error) {
			var caches []string
			for name, item := range found {
				if item.KnownCache {
					caches = append(caches, filepath.Join(root, name))
				}
			}
			return caches, nil
		},
		Repositories: func(ctx context.Context, r *folders.Reader, caches []string) ([]inventory.Item, []string, error) {
			return repositories.Analyze(ctx, r, []string{root}, caches)
		},
		UserData: func(ctx context.Context, r *folders.Reader, repos []string) ([]inventory.Item, []string, error) {
			var items []inventory.Item
			for name, item := range found {
				item.Path = filepath.Join(root, name)
				var skip []string
				for _, repo := range repos {
					if repo != item.Path {
						skip = append(skip, repo)
					}
				}
				m, err := r.Measure(ctx, item.Path, skip...)
				if err != nil {
					return nil, nil, err
				}
				item.Size, item.ModifiedAt, item.ReadState = m.Size, m.ModifiedAt, m.ReadState
				items = append(items, item)
			}
			return items, nil, nil
		},
		WSL: func(context.Context, *folders.Reader) ([]inventory.Item, []inventory.VirtualDisk, []inventory.Link, []string, error) {
			return nil, nil, nil, nil, nil
		},
	}, root
}

func run(t *testing.T, s Scanner, root string) (map[string]inventory.Item, inventory.Scan) {
	t.Helper()
	scan, err := s.Run(context.Background(), func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]inventory.Item{}
	for _, item := range scan.Items {
		name := strings.TrimPrefix(strings.TrimPrefix(item.Path, root), `\`)
		if _, double := byPath[name]; double {
			t.Errorf("%s appears twice", name)
		}
		byPath[name] = item
	}
	return byPath, scan
}

func initRepository(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

var (
	cache   = inventory.Item{Area: inventory.AreaAppData, Purpose: "cache", Reason: "si ricrea", KnownCache: true}
	residue = inventory.Item{Area: inventory.AreaAgents, Purpose: "residuo", Reason: "non più installato"}
)

func TestRepositoriesInsideOtherItems(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	s, root := fake(t, map[string]inventory.Item{
		"cache": cache, "dirty": residue, "clean": residue, "same": residue,
	})
	for _, name := range []string{"cache", "dirty", "clean"} {
		write(t, filepath.Join(root, name, "own"), 64*kb)
		initRepository(t, filepath.Join(root, name, "repo"))
	}
	write(t, filepath.Join(root, "cache", "repo", "new"), 128*kb)
	write(t, filepath.Join(root, "dirty", "repo", "new"), 128*kb)
	initRepository(t, filepath.Join(root, "same"))
	write(t, filepath.Join(root, "same", "new"), 64*kb)
	initRepository(t, filepath.Join(root, "outer"))
	write(t, filepath.Join(root, "outer", "file"), 64*kb)
	initRepository(t, filepath.Join(root, "outer", "inner"))
	write(t, filepath.Join(root, "outer", "inner", "file"), 512*kb)

	items, _ := run(t, s, root)
	if len(items) != 8 {
		t.Errorf("%d items: %+v", len(items), items)
	}
	if item, ok := items[`cache\repo`]; ok {
		t.Errorf("a repository inside a cache is an item: %+v", item)
	}
	if item := items["cache"]; !item.IsSelectable() || item.Size < 192*kb {
		t.Errorf("cache with a repository: %+v", item)
	}
	if item := items["dirty"]; len(item.BlockReasons) != 1 || item.BlockReasons[0] != "Contiene un repository non pulito" {
		t.Errorf("residue with a repository that is not clean: %+v", item)
	}
	if item := items["clean"]; !item.IsSelectable() {
		t.Errorf("residue with a clean repository: %+v", item)
	}
	// Found by two analyses: one item, with the purpose of the catalog.
	if item := items["same"]; item.Purpose != "residuo" || !item.IsBlocked() {
		t.Errorf("residue that is a repository: %+v", item)
	}
	// Nothing is counted twice. Git adds some small files of its own.
	for name, want := range map[string]int64{"dirty": 64 * kb, `dirty\repo`: 128 * kb, "outer": 64 * kb, `outer\inner`: 512 * kb} {
		if size := items[name].Size; size < want || size > want+250*kb {
			t.Errorf("%s: size %d, want about %d", name, size, want)
		}
	}
}

func TestBlockedInsideWSL(t *testing.T) {
	in := func(distribution, path string, item inventory.Item) inventory.Item {
		item.Distribution, item.Path = distribution, path
		return item
	}
	dirty := inventory.Item{Area: inventory.AreaRepositories, Purpose: "repository", Reason: "r", BlockReasons: []string{"modifiche"}}
	items, _ := combine(context.Background(), nil, []inventory.Item{
		in("A", "/home/p/.x", residue),
		in("B", "/home/p/.x", residue),
		in("A", "/home/p/.X", residue),
		in("A", "/home/p/.x/repo", dirty),
		in("A", "/home/p/.xyz", residue),
	})
	for i, blocked := range []bool{true, false, false, true, false} {
		if items[i].IsBlocked() != blocked {
			t.Errorf("%s %s: blocked = %v", items[i].Distribution, items[i].Path, !blocked)
		}
	}
}

func TestOneFailureDoesNotHideTheOthers(t *testing.T) {
	s, root := fake(t, map[string]inventory.Item{"cache": cache, "residue": residue})
	write(t, filepath.Join(root, "cache", "x"), 1)
	write(t, filepath.Join(root, "residue", "x"), 1)
	s.WSL = func(context.Context, *folders.Reader) ([]inventory.Item, []inventory.VirtualDisk, []inventory.Link, []string, error) {
		return nil, nil, nil, nil, errors.New("guasto WSL")
	}
	items, scan := run(t, s, root)
	if len(items) != 2 || len(scan.Warnings) != 1 || !strings.Contains(scan.Warnings[0], "guasto WSL") {
		t.Errorf("items %+v, warnings %q", items, scan.Warnings)
	}

	// Without the repositories, nobody knows what a residue contains.
	s.Repositories = func(context.Context, *folders.Reader, []string) ([]inventory.Item, []string, error) {
		return nil, nil, errors.New("guasto git")
	}
	items, scan = run(t, s, root)
	if len(scan.Warnings) != 2 || !items["cache"].IsSelectable() || !items["residue"].IsBlocked() {
		t.Errorf("items %+v, warnings %q", items, scan.Warnings)
	}
}

func TestProgress(t *testing.T) {
	s, root := fake(t, map[string]inventory.Item{"cache": cache})
	write(t, filepath.Join(root, "cache", "x"), 1)
	var steps []int
	if _, err := s.Run(context.Background(), func(p Progress) {
		if p.Steps != 3 || p.Message == "" {
			t.Errorf("%+v", p)
		}
		if len(steps) == 0 || steps[len(steps)-1] != p.Step {
			steps = append(steps, p.Step)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 || steps[0] != 0 || steps[2] != 2 {
		t.Errorf("steps = %v", steps)
	}
}

// contents returns the content and the date of every file below dir.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			found[path] = "" // Windows updates the dates of folders late.
			return err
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

func TestScanChangesNothing(t *testing.T) {
	s, root := fake(t, map[string]inventory.Item{"cache": cache, "residue": residue})
	write(t, filepath.Join(root, "cache", "x"), 64*kb)
	write(t, filepath.Join(root, "residue", "x"), 64*kb)
	initRepository(t, filepath.Join(root, "residue", "repo"))
	write(t, filepath.Join(root, "residue", "repo", "new"), 1)
	before := contents(t, root)
	if _, scan := run(t, s, root); !scan.CanAct() {
		t.Error("a new scan does not allow the actions")
	}
	if after := contents(t, root); !reflect.DeepEqual(before, after) {
		t.Errorf("the scan changed the folders: %d files, before %d", len(after), len(before))
	}
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

func TestUsedThroughLinks(t *testing.T) {
	names := []string{"to-item", "to-subfolder", "internal", "unused"}
	found := map[string]inventory.Item{"cache": cache}
	for _, name := range names {
		found[name] = residue
	}
	s, root := fake(t, found)
	for name := range found {
		write(t, filepath.Join(root, name, "sub", "x"), 1)
	}
	outside := filepath.Join(root, "outside")
	junction(t, filepath.Join(outside, "a"), filepath.Join(root, "to-item"))
	junction(t, filepath.Join(outside, "b"), filepath.Join(root, "to-subfolder", "sub"))
	junction(t, filepath.Join(outside, "c"), filepath.Join(root, "cache", "sub"))
	junction(t, filepath.Join(outside, "broken"), filepath.Join(root, "missing"))
	junction(t, filepath.Join(root, "internal", "link"), filepath.Join(root, "internal", "sub"))

	items, scan := run(t, s, root)
	for name, link := range map[string]string{"to-item": "a", "to-subfolder": "b", "internal": "", "unused": "", "cache": ""} {
		var want []string
		if link != "" {
			want = []string{"È usata tramite un collegamento da " + filepath.Join(outside, link)}
		}
		if got := items[name].BlockReasons; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: BlockReasons = %q, want %q", name, got, want)
		}
	}
	if len(scan.Links) != 2 {
		t.Errorf("Links = %+v, want the two that lead into a proposal", scan.Links)
	}
}

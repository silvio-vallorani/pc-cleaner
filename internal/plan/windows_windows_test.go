package plan

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/guard"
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

func command(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// pc is a small fake PC inside a test folder. Nothing is ever deleted: the
// engine only records.
type pc struct {
	*Planner
	root    string
	engine  *recorder
	catalog map[string]inventory.Item // By name inside root.
	disks   []string
}

func newPC(t *testing.T) *pc {
	t.Helper()
	root, err := guard.NewTestFolder()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	residue := inventory.Item{Area: inventory.AreaAgents, Purpose: "residuo", Reason: "assente"}
	computer := &pc{root: root, engine: &recorder{}, catalog: map[string]inventory.Item{
		"cache":     {Area: inventory.AreaAppData, Purpose: "cache", Reason: "si ricrea", KnownCache: true},
		"temp":      {Area: inventory.AreaAppData, Purpose: "temporanei", Reason: "temporanei", KeepFolder: true},
		"residue":   residue,
		"other":     residue,
		"sensitive": residue,
	}}
	w := Windows{
		Engine: computer.engine,
		CatalogItem: func(_ *folders.Reader, path string) (inventory.Item, bool, error) {
			name, _ := filepath.Rel(root, path)
			item, ok := computer.catalog[name]
			return item, ok, nil
		},
		Caches:    func(*folders.Reader) ([]string, error) { return []string{filepath.Join(root, "cache")}, nil },
		Disks:     func(*folders.Reader) ([]string, error) { return computer.disks, nil },
		Sensitive: func(path string) (bool, error) { return filepath.Base(path) == "sensitive", nil },
	}
	scan := inventory.Scan{Format: inventory.CurrentFormat, Date: time.Now()}
	for name, item := range computer.catalog {
		write(t, filepath.Join(root, name, "big", "a"), 64<<10)
		write(t, filepath.Join(root, name, "b"), 8<<10)
		item.Path, item.ReadState = filepath.Join(root, name), inventory.ReadComplete
		scan.Items = append(scan.Items, item)
	}
	command(t, "git", "init", "-q", filepath.Join(root, "repo"))
	scan.Items = append(scan.Items, inventory.Item{Area: inventory.AreaRepositories, Path: filepath.Join(root, "repo"),
		Purpose: "repository", Reason: "r", ReadState: inventory.ReadComplete})
	computer.Planner = &Planner{
		Scan:   func() (*inventory.Scan, error) { return &scan, nil },
		System: func(string) (System, error) { return w, nil },
	}
	return computer
}

func (c *pc) at(parts ...string) string { return filepath.Join(append([]string{c.root}, parts...)...) }

func TestWindowsPlan(t *testing.T) {
	c := newPC(t)
	disk := c.at("temp", "0A", "swap.vhdx")
	write(t, disk, 1<<20)
	c.disks = []string{disk}
	system := c.at("temp", "system")
	write(t, system, 1)
	if err := windows.SetFileAttributes(windows.StringToUTF16Ptr(system), windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM); err != nil {
		t.Fatal(err)
	}
	write(t, c.at("cache", "repo", "new"), 1)
	command(t, "git", "init", "-q", c.at("cache", "repo")) // Part of the cache, clean or not.

	plan := prepare(t, c.Planner, c.at("cache"), c.at("temp"), c.at("residue"), c.at("sensitive"), c.at("repo"))
	if len(plan.Refused) != 0 || len(plan.Items) != 5 {
		t.Fatalf("items %+v\nrefused %+v", plan.Items, plan.Refused)
	}
	for _, item := range plan.Items {
		switch filepath.Base(item.Path) {
		case "residue":
			if item.Size != 72<<10 || len(item.Contents) != 2 || item.Contents[0] != (inventory.Content{Path: c.at("residue", "big"), Size: 64 << 10}) {
				t.Errorf("residue: %+v", item)
			}
		case "sensitive":
			if item.RequiredName != "sensitive" {
				t.Errorf("sensitive: %+v", item)
			}
		case "temp":
			if item.Size >= 1<<20 || !slices.Equal(item.Skip, []string{disk, system}) {
				t.Errorf("temp: %+v", item)
			}
		}
	}
	if _, err := c.Execute(context.Background(), plan.Code, nil, noReport); err == nil || len(c.engine.calls) != 0 {
		t.Errorf("without the name: %v, calls %q", err, c.engine.calls)
	}
	plan = prepare(t, c.Planner, c.at("temp"), c.at("sensitive"), c.at("repo"))
	if _, err := c.Execute(context.Background(), plan.Code, written(plan), noReport); err != nil {
		t.Fatal(err)
	}
	slices.Sort(c.engine.calls)
	want := []string{"delete " + c.at("repo"), "delete " + c.at("sensitive"), "empty " + c.at("temp") + " " + disk + " " + system}
	if !slices.Equal(c.engine.calls, want) {
		t.Errorf("calls = %q, want %q", c.engine.calls, want)
	}
}

// Each change happens after the scan, then again between the plan and its execution.
func TestWindowsChanges(t *testing.T) {
	for name, tt := range map[string]struct {
		item   string
		change func(t *testing.T, c *pc)
		reason string
	}{
		"repository no longer clean": {"repo", func(t *testing.T, c *pc) { write(t, c.at("repo", "new"), 1) }, "Contiene modifiche"},
		"new dirty repository inside": {"residue", func(t *testing.T, c *pc) {
			command(t, "git", "init", "-q", c.at("residue", "big", "repo"))
			write(t, c.at("residue", "big", "repo", "new"), 1)
		}, "repository non pulito"},
		"program installed again": {"residue", func(_ *testing.T, c *pc) {
			item := c.catalog["residue"]
			item.Reason = ""
			c.catalog["residue"] = item
		}, "Non è più una proposta"},
		"replaced by a junction": {"residue", func(t *testing.T, c *pc) {
			if err := os.RemoveAll(c.at("residue")); err != nil {
				t.Fatal(err)
			}
			command(t, "cmd", "/c", "mklink", "/J", c.at("residue"), c.at("other"))
		}, "collegamento"},
		"gone": {"residue", func(t *testing.T, c *pc) {
			if err := os.RemoveAll(c.at("residue")); err != nil {
				t.Fatal(err)
			}
		}, "Non esiste più"},
		"read only in part": {"residue", func(t *testing.T, c *pc) {
			dir := c.at("residue", "big")
			command(t, "icacls", dir, "/deny", "*S-1-1-0:(RD)")
			t.Cleanup(func() { command(t, "icacls", dir, "/remove:d", "*S-1-1-0") })
		}, "legg"},
		"virtual disk inside": {"residue", func(_ *testing.T, c *pc) { c.disks = []string{c.at("residue", "big")} }, "non va toccato"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newPC(t)
			early := prepare(t, c.Planner, c.at(tt.item), c.at("cache"))
			if len(early.Items) != 2 {
				t.Fatalf("before the change: %+v", early)
			}
			tt.change(t, c)
			result, err := c.Execute(context.Background(), early.Code, nil, noReport)
			if err != nil || !slices.Equal(c.engine.calls, []string{"clean " + c.at("cache")}) {
				t.Errorf("after the plan: %+v, %v; calls %q", result, err, c.engine.calls)
			}
			plan := prepare(t, c.Planner, c.at(tt.item), c.at("cache"))
			if got := refusals(plan)[c.at(tt.item)]; !strings.Contains(got, tt.reason) || len(plan.Items) != 1 {
				t.Errorf("refused with %q, want %q", got, tt.reason)
			}
		})
	}
}

// Nothing real is acceptable for a development version, even if a scan lists it.
func TestDevelopmentRefusesRealFolders(t *testing.T) {
	c := newPC(t)
	dir := t.TempDir()
	real, err := guard.RealPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	scan, _ := c.Scan()
	scan.Items = append(scan.Items, inventory.Item{Area: inventory.AreaAppData, Path: real, Purpose: "p", Reason: "r"})
	if got := refusals(prepare(t, c.Planner, real))[real]; !strings.Contains(got, "versione di sviluppo") {
		t.Errorf("refused with %q", got)
	}
}

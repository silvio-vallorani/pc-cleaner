package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pc-cleaner/internal/cleaner"
	"pc-cleaner/internal/deleter"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/plan"
	"pc-cleaner/internal/repositories"
	"pc-cleaner/internal/scanner"
	"pc-cleaner/internal/storage"
)

// fakePC is an App on a small fake PC. It really deletes, only inside a test
// folder that it creates.
type fakePC struct {
	*App
	root  string
	after func(item string) // Called right after acting on an item.
}

// engine is the real one, which tells when it has acted.
type engine struct {
	*cleaner.Cleaner
	*deleter.Engine
	pc *fakePC
}

func (e engine) Clean(ctx context.Context, item inventory.Item, skip []string) inventory.Outcome {
	defer e.pc.after(filepath.Base(item.Path))
	return e.Cleaner.Clean(ctx, item, skip)
}

func (e engine) Empty(ctx context.Context, path string, skip []string) inventory.Outcome {
	defer e.pc.after(filepath.Base(path))
	return e.Engine.Empty(ctx, path, skip)
}

func (e engine) Delete(ctx context.Context, path string, skip []string) inventory.Outcome {
	defer e.pc.after(filepath.Base(path))
	return e.Engine.Delete(ctx, path, skip)
}

func (pc *fakePC) at(parts ...string) string {
	return filepath.Join(append([]string{pc.root}, parts...)...)
}

func (pc *fakePC) write(t *testing.T, size int, parts ...string) {
	t.Helper()
	path := pc.at(parts...)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644)); err != nil {
		t.Fatal(err)
	}
}

func command(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %q: %v\n%s", name, args, err, out)
	}
}

const kb = 1 << 10

func newFakePC(t *testing.T) *fakePC {
	t.Helper()
	root, err := guard.NewTestFolder()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	pc := &fakePC{root: root, after: func(string) {}}
	catalog := map[string]inventory.Item{
		"cache":   {Area: inventory.AreaAppData, Purpose: "cache", Reason: "si ricrea", KnownCache: true},
		"residue": {Area: inventory.AreaAgents, Purpose: "residuo", Reason: "programma assente"},
		"Temp":    {Area: inventory.AreaAppData, Purpose: "temporanei", Reason: "temporanei", KeepFolder: true},
		"program": {Area: inventory.AreaAgents, Purpose: "dati di un programma"},
	}
	for name := range catalog {
		pc.write(t, 256*kb, "data", name, "big", "a")
		pc.write(t, 8*kb, "data", name, "b")
	}
	// What a mistake would reach through a link or a name.
	pc.write(t, 10*kb, "data", "residue-other", "a")
	pc.write(t, 10*kb, "outside", "a")
	command(t, "cmd", "/c", "mklink", "/J", pc.at("data", "residue", "junction"), pc.at("outside"))
	command(t, "cmd", "/c", "mklink", "/J", pc.at("data", "Temp", "junction"), pc.at("outside"))
	if err := os.Link(pc.at("outside", "a"), pc.at("data", "cache", "hard")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clean", "sensitive", "changed"} {
		repo := pc.at("repos", name)
		command(t, "git", "init", "-q", repo)
		pc.write(t, 64*kb, "repos", name, "file")
		command(t, "git", "-C", repo, "add", ".")
		command(t, "git", "-C", repo, "-c", "user.name=p", "-c", "user.email=p@example.com", "commit", "-q", "-m", "a")
		command(t, "git", "-C", repo, "remote", "add", "origin", pc.at("missing"))
		command(t, "git", "-C", repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	}
	pc.write(t, 1, "repos", "changed", "new")

	caches := func(*folders.Reader) ([]string, error) { return []string{pc.at("data", "cache")}, nil }
	scan := scanner.Scanner{
		NewReader: folders.NewReader,
		Caches:    caches,
		Repositories: func(ctx context.Context, r *folders.Reader, caches []string) ([]inventory.Item, []string, error) {
			return repositories.Analyze(ctx, r, []string{pc.at("repos")}, caches)
		},
		UserData: func(ctx context.Context, r *folders.Reader, _ []string) ([]inventory.Item, []string, error) {
			var items []inventory.Item
			for name, item := range catalog {
				item.Path = pc.at("data", name)
				m, err := r.Measure(ctx, item.Path)
				if err != nil {
					return nil, nil, err
				}
				item.Size, item.ModifiedAt, item.ReadState, item.SharedSize = m.Size, m.ModifiedAt, m.ReadState, m.SharedSize
				items = append(items, item)
			}
			return items, nil, nil
		},
		WSL: func(context.Context, *folders.Reader) ([]inventory.Item, []inventory.VirtualDisk, []inventory.Link, []string, error) {
			return nil, nil, nil, nil, nil
		},
	}
	remover, err := deleter.New()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := folders.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	cleaning, err := cleaner.New(remover, reader)
	if err != nil {
		t.Fatal(err)
	}
	windows := plan.NewWindows(engine{cleaning, remover, pc})
	windows.Caches = caches
	windows.CatalogItem = func(_ *folders.Reader, path string) (inventory.Item, bool, error) {
		item, ok := catalog[filepath.Base(path)]
		return item, ok, nil
	}
	windows.Sensitive = func(path string) (bool, error) { return filepath.Base(path) == "sensitive", nil }
	pc.App = newApp(storage.Store{Dir: pc.at("saved")}, scan.Run, func(string) (plan.System, error) { return windows, nil })
	if _, err := pc.StartScan(); err != nil {
		t.Fatal(err)
	}
	return pc
}

// choose prepares a plan for the items with these names, and returns the names
// that the person would write.
func (pc *fakePC) choose(t *testing.T, names ...string) (*inventory.Plan, []inventory.WrittenName) {
	t.Helper()
	scan, err := pc.LastScan()
	if err != nil {
		t.Fatal(err)
	}
	var ids []inventory.ItemID
	for _, item := range scan.Items {
		if slices.Contains(names, filepath.Base(item.Path)) {
			ids = append(ids, item.ID())
		}
	}
	prepared, err := pc.PreparePlan(ids)
	if err != nil || len(ids) != len(names) {
		t.Fatalf("%d of %q, %v", len(ids), names, err)
	}
	var written []inventory.WrittenName
	for _, item := range prepared.Items {
		if item.RequiredName != "" {
			written = append(written, inventory.WrittenName{ItemID: item.ItemID, Name: item.RequiredName})
		}
	}
	return prepared, written
}

// sizes returns the size of each item of the saved scan, by name.
func (pc *fakePC) sizes(t *testing.T) map[string]int64 {
	t.Helper()
	// Like opening the window again.
	scan, err := (&App{store: pc.store}).LastScan()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int64{}
	for _, item := range scan.Items {
		found[filepath.Base(item.Path)] = item.Size
	}
	return found
}

// state describes everything in the fake PC except some paths: content, dates
// and attributes. A folder from which an item disappears gets a new date, so
// those in changing are without.
func (pc *fakePC) state(t *testing.T, except, changing []string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(pc.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if slices.Contains(except, path) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		text := info.Mode().String()
		if !slices.Contains(changing, path) {
			text += info.ModTime().String()
		}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text += string(data)
		}
		found[path] = text
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestWholePathOfTheActions(t *testing.T) {
	pc := newFakePC(t)
	first, err := pc.LastScan()
	if err != nil || len(first.Warnings) != 0 {
		t.Fatalf("%+v, %v", first, err)
	}
	usage, _ := os.ReadFile(pc.at("saved", "usage-dates.txt"))
	chosen := []string{pc.at("data", "cache"), pc.at("data", "residue"), pc.at("data", "Temp"), pc.at("repos", "clean"), pc.at("repos", "sensitive")}
	parents := []string{pc.at("data"), pc.at("repos")}
	except := append(slices.Clone(chosen), pc.at("saved"))
	before := pc.state(t, except, parents)

	// The interface sends one action at a time.
	prepared, written := pc.choose(t, "cache")
	if _, err := pc.ExecutePlan(prepared.Code, written); err != nil {
		t.Fatal(err)
	}
	prepared, written = pc.choose(t, "residue", "Temp", "clean", "sensitive", "changed", "program")
	if len(prepared.Items) != 4 || len(prepared.Refused) != 2 || len(written) != 1 || written[0].Name != "sensitive" {
		t.Fatalf("items %+v\nrefused %+v", prepared.Items, prepared.Refused)
	}
	if _, err := pc.ExecutePlan(prepared.Code, nil); err == nil || !maps.Equal(pc.state(t, except, parents), before) {
		t.Fatalf("without the name: %v", err)
	}
	prepared, written = pc.choose(t, "residue", "Temp", "clean", "sensitive")
	result, err := pc.ExecutePlan(prepared.Code, written)
	if err != nil || len(result.Outcomes) != 4 || len(result.Warnings) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	for _, outcome := range result.Outcomes {
		if outcome.State != inventory.OutcomeDone || outcome.Freed < 64*kb {
			t.Errorf("%+v", outcome)
		}
	}

	if after := pc.state(t, except, parents); !maps.Equal(after, before) {
		t.Errorf("something outside the chosen items changed:\nbefore %q\nafter  %q", before, after)
	}
	for n, path := range chosen {
		entries, err := os.ReadDir(path)
		if kept := n == 0 || n == 2; kept != (err == nil) || len(entries) != 0 {
			t.Errorf("%s: %v, %v", path, entries, err)
		}
	}

	// After opening again.
	sizes := pc.sizes(t)
	if names := slices.Sorted(maps.Keys(sizes)); !slices.Equal(names, []string{"Temp", "cache", "changed", "program"}) {
		t.Errorf("saved items = %q", names)
	}
	if sizes["Temp"] != 0 || sizes["cache"] > 16*kb || sizes["program"] < 256*kb {
		t.Errorf("sizes = %v", sizes)
	}
	last, err := (&App{store: pc.store}).LastScan()
	if err != nil || !last.Date.Equal(first.Date) || !last.CanAct() {
		t.Errorf("saved scan: %+v, %v", last, err)
	}
	if now, _ := os.ReadFile(pc.at("saved", "usage-dates.txt")); string(now) != string(usage) || len(files(t, pc.at("saved"))) != 2 {
		t.Errorf("usage dates %q, files %q", now, files(t, pc.at("saved")))
	}
}

func TestOneOperationAtATime(t *testing.T) {
	pc := newFakePC(t)
	before := pc.sizes(t)
	acting, goOn := make(chan string), make(chan bool)
	pc.after = func(item string) {
		acting <- item
		<-goOn
	}
	var messages []string
	pc.emit = func(event string, p scanner.Progress) { messages = append(messages, event+" "+p.Message) }
	if pc.keepOpen() {
		t.Error("the window cannot close when nothing happens")
	}
	prepared, written := pc.choose(t, "residue", "program", "clean")
	done := make(chan *ActionResult)
	go func() {
		result, err := pc.ExecutePlan(prepared.Code, written)
		if err != nil {
			t.Error(err)
		}
		done <- result
	}()
	item := <-acting

	if _, err := pc.StartScan(); !errors.Is(err, errBusy) {
		t.Errorf("scan during an action: %v", err)
	}
	if _, err := pc.PreparePlan(nil); !errors.Is(err, errBusy) {
		t.Errorf("second plan: %v", err)
	}
	if _, err := pc.ExecutePlan(prepared.Code, written); !errors.Is(err, errBusy) {
		t.Errorf("second action: %v", err)
	}
	if err := pc.DeleteSavedScans(); !errors.Is(err, errBusy) {
		t.Errorf("deletion of the scans: %v", err)
	}
	// Closing the window finishes this item, and does not start the next one.
	if !pc.keepOpen() || !strings.HasPrefix(messages[len(messages)-1], "action:progress Finisco la voce") {
		t.Errorf("the window closes during an action, messages %q", messages)
	}
	goOn <- true
	result := <-done
	if len(result.Outcomes) != 2 || result.Outcomes[0].State != inventory.OutcomeDone || filepath.Base(result.Outcomes[0].Path) != item ||
		result.Outcomes[1].State != inventory.OutcomeNotDone || result.Outcomes[1].Reason == "" {
		t.Errorf("%+v", result.Outcomes)
	}
	if pc.keepOpen() {
		t.Error("the window stays open after the action")
	}
	delete(before, item)
	if got := pc.sizes(t); !maps.Equal(got, before) {
		t.Errorf("saved after the cancellation: %v, want %v", got, before)
	}
	if data, err := json.Marshal(result); err != nil || !strings.Contains(string(data), `"outcomes":[`) || !strings.Contains(string(data), `"scan":{`) {
		t.Errorf("contract: %s, %v", data, err)
	}
}

func TestSavedScanAfterAnAction(t *testing.T) {
	pc := newFakePC(t)
	before := pc.sizes(t)
	busy, err := os.Open(pc.at("data", "Temp", "b"))
	if err != nil {
		t.Fatal(err)
	}
	prepared, written := pc.choose(t, "Temp")
	result, err := pc.ExecutePlan(prepared.Code, written)
	busy.Close()
	if err != nil || result.Outcomes[0].State != inventory.OutcomePartial {
		t.Fatalf("%+v, %v", result, err)
	}
	after := pc.sizes(t)
	if after["Temp"] != before["Temp"]-result.Freed || after["Temp"] < 8*kb || after["Temp"] > 16*kb {
		t.Errorf("partial: %v, before %v, freed %d", after, before, result.Freed)
	}

	// The scan cannot be saved: the outcome is shown with a warning.
	if err := os.Rename(pc.at("saved"), pc.at("elsewhere")); err != nil {
		t.Fatal(err)
	}
	pc.write(t, 1, "saved") // Not a folder.
	scan := *pc.current
	var ids []inventory.ItemID
	for _, item := range scan.Items {
		if filepath.Base(item.Path) == "residue" {
			ids = append(ids, item.ID())
		}
	}
	prepared, err = pc.PreparePlan(ids)
	if err != nil {
		t.Fatal(err)
	}
	result, err = pc.ExecutePlan(prepared.Code, nil)
	if err != nil || result.Outcomes[0].State != inventory.OutcomeDone || len(result.Warnings) != 1 || len(result.Scan.Items) != len(scan.Items)-1 {
		t.Errorf("scan that cannot be saved: %+v, %v", result, err)
	}

	// Without a scan nothing can be chosen.
	if err := os.Remove(pc.at("saved")); err != nil {
		t.Fatal(err)
	}
	if err := pc.DeleteSavedScans(); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.PreparePlan(ids); err == nil {
		t.Error("a plan without a scan")
	}
}

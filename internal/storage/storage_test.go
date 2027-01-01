package storage

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"pc-cleaner/internal/inventory"
)

var day = time.Date(2027, 1, 2, 3, 4, 5, 678, time.UTC)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func save(t *testing.T, s Store, date time.Time) {
	t.Helper()
	if err := s.SaveScan(inventory.Scan{Date: date}); err != nil {
		t.Fatal(err)
	}
}

// linkDir makes a folder link that needs no administrator rights.
func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("mklink: %v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestSaveAndLoad(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "data")}
	if scan, warnings, err := s.LastScan(); scan != nil || warnings != nil || err != nil {
		t.Fatalf("LastScan() without data = %v, %v, %v", scan, warnings, err)
	}
	want := inventory.Scan{
		Format: inventory.CurrentFormat,
		Date:   day,
		Items: []inventory.Item{{
			Area: inventory.AreaWSL, Distribution: "Prova", Path: "/home/prova/però", Size: 1 << 40,
			Purpose: "repository", ModifiedAt: day.Add(-time.Hour), Reason: "già sul remoto", KnownCache: true,
			BlockReasons: []string{"modifiche", "stash"}, CleanupCommand: "pulisci --tutto",
			IgnoredFiles: []inventory.IgnoredFile{{Path: "build", Size: 7}},
			ReadState:    inventory.ReadPartial, SharedSize: true, KeepFolder: true, ProgramName: "Programma di prova",
		}},
		Warnings:     []string{"avviso"},
		VirtualDisks: []inventory.VirtualDisk{{Distribution: "Prova", Path: `C:\prova\ext4.vhdx`, Size: 9}},
	}
	if err := s.SaveScan(want); err != nil {
		t.Fatal(err)
	}
	save(t, s, day.Add(-time.Second)) // Older: must not win.

	got, warnings, err := s.LastScan()
	if err != nil || len(warnings) != 0 || !reflect.DeepEqual(*got, want) {
		t.Fatalf("LastScan() = %+v, %v, %v; want %+v", got, warnings, err, want)
	}
}

func TestLastScanIgnoresDamagedFiles(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	save(t, s, day)
	for i, content := range []string{"", `{"date":"2027-01-02T03`, "null"} {
		write(t, filepath.Join(s.Dir, day.Add(time.Duration(i+1)*time.Hour).Format(scanLayout)), content)
	}
	// An interrupted save never got its final name.
	write(t, filepath.Join(s.Dir, day.Add(9*time.Hour).Format(scanLayout)+tempSuffix), `{"date":`)

	got, warnings, err := s.LastScan()
	if err != nil || got == nil || !got.Date.Equal(day) || len(warnings) != 3 {
		t.Fatalf("LastScan() = %v, %q, %v; want the scan of %v and 3 warnings", got, warnings, err, day)
	}
}

func TestUsageDates(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "data")}
	path := filepath.Join(s.Dir, usageFile)

	// What the tool does when it opens, and a save, add nothing.
	save(t, s, day)
	if _, _, err := s.LastScan(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("usage dates exist before any use: %v", err)
	}

	for i, want := range []string{"2027-01-02T03:04:05Z\n", "2027-01-02T03:04:05Z\n2027-01-03T03:04:05Z\n"} {
		if err := s.AddUsageDate(day.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("usage dates = %q, %v; want %q", got, err, want)
		}
	}
}

func TestDeleteScans(t *testing.T) {
	root := t.TempDir()
	s := Store{Dir: filepath.Join(root, "data")}
	if err := s.DeleteScans(); err != nil {
		t.Fatalf("DeleteScans() without data: %v", err)
	}
	name := day.Format(scanLayout)
	kept := []string{
		filepath.Join(root, name),
		filepath.Join(root, "outside", name),
		filepath.Join(s.Dir, "WebView2", name),
		filepath.Join(s.Dir, "notes.txt"),
		filepath.Join(s.Dir, "scan-mine.json"),
		filepath.Join(s.Dir, "copy of "+name),
		filepath.Join(s.Dir, name+".bak"),
	}
	for _, path := range kept {
		write(t, path, "x")
	}
	// A folder and a link that have the name of a scan.
	folder := filepath.Join(s.Dir, day.Add(time.Hour).Format(scanLayout))
	write(t, filepath.Join(folder, "inside.txt"), "x")
	link := filepath.Join(s.Dir, day.Add(2*time.Hour).Format(scanLayout))
	linkDir(t, filepath.Join(root, "outside"), link)
	kept = append(kept, filepath.Join(folder, "inside.txt"), filepath.Join(link, name), filepath.Join(s.Dir, usageFile))

	if err := s.AddUsageDate(day); err != nil {
		t.Fatal(err)
	}
	save(t, s, day)
	save(t, s, day.Add(time.Minute))
	write(t, filepath.Join(s.Dir, day.Add(time.Second).Format(scanLayout)+tempSuffix), "{")

	if err := s.DeleteScans(); err != nil {
		t.Fatal(err)
	}
	if names, err := s.scanFiles(); err != nil || len(names) != 0 {
		t.Errorf("scans left: %v, %v", names, err)
	}
	for _, path := range kept {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("deleted by mistake: %v", err)
		}
	}
}

func TestDeleteScansRefusesLinkedDataFolder(t *testing.T) {
	root := t.TempDir()
	target := Store{Dir: filepath.Join(root, "target")}
	save(t, target, day)
	link := Store{Dir: filepath.Join(root, "link")}
	linkDir(t, target.Dir, link.Dir)

	if err := link.DeleteScans(); err == nil || !strings.Contains(err.Error(), "collegamento") {
		t.Errorf("DeleteScans() through a link = %v, want an error", err)
	}
	if names, _ := target.scanFiles(); len(names) != 1 {
		t.Errorf("scans behind the link = %v, want 1", names)
	}
}

// The format of the scans saved before the actions existed.
func TestLastScanOpensOldFormat(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	write(t, filepath.Join(s.Dir, day.Format(scanLayout)), `{"date":"2027-01-02T03:04:05.000000678Z","items":[
		{"area":"appdata","distribution":"","path":"C:\\prova\\Temp","size":7,"purpose":"File temporanei","modifiedAt":"2027-01-01T00:00:00Z",
		"reason":"Sono file temporanei","knownCache":false,"blockReasons":null,"cleanupCommand":"","ignoredFiles":null,"readState":"complete","sharedSize":false}],
		"warnings":null,"virtualDisks":null}`)

	scan, warnings, err := s.LastScan()
	if err != nil || scan == nil || len(warnings) != 0 || len(scan.Items) != 1 {
		t.Fatalf("LastScan() = %+v, %q, %v", scan, warnings, err)
	}
	if item := scan.Items[0]; item.Path != `C:\prova\Temp` || item.Size != 7 || item.KeepFolder || item.ProgramName != "" {
		t.Errorf("%+v", item)
	}
	if scan.CanAct() {
		t.Error("the scan does not say which folders to keep, but it allows the actions")
	}
}

func TestSaveScanReplacesTheSameDate(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	save(t, s, day)
	save(t, s, day.Add(time.Hour))
	// An interrupted save must not prevent the next one.
	write(t, filepath.Join(s.Dir, day.Format(scanLayout)+tempSuffix), "{")
	if err := s.SaveScan(inventory.Scan{Date: day, Warnings: []string{"new"}}); err != nil {
		t.Fatal(err)
	}
	if names, err := s.scanFiles(); err != nil || len(names) != 2 {
		t.Errorf("files = %q, %v, want one for each date", names, err)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, day.Format(scanLayout)))
	if err != nil || !strings.Contains(string(data), `"new"`) {
		t.Errorf("saved %s, %v", data, err)
	}
}

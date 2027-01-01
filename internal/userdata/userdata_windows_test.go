package userdata

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/inventory"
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

func newAnalysis(t *testing.T) (*analysis, string) {
	t.Helper()
	reader, err := folders.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(t.TempDir()) // Also expands short names.
	if err != nil {
		t.Fatal(err)
	}
	return &analysis{
		reader: reader,
		roots: map[string]string{
			"~":        home,
			"local":    filepath.Join(home, `AppData\Local`),
			"roaming":  filepath.Join(home, `AppData\Roaming`),
			"locallow": filepath.Join(home, `AppData\LocalLow`),
		},
		entries:     catalog.Entries(),
		unknownOver: 100 * kb,
	}, home
}

// items runs the analysis. The keys are the paths inside home, with "/".
func items(t *testing.T, a *analysis, home string) map[string]inventory.Item {
	t.Helper()
	found, err := a.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]inventory.Item{}
	for _, item := range found {
		relative, err := filepath.Rel(home, item.Path)
		if err != nil {
			t.Fatal(err)
		}
		byPath[filepath.ToSlash(relative)] = item
	}
	if len(byPath) != len(found) {
		t.Errorf("%d items but %d paths", len(found), len(byPath))
	}
	return byPath
}

func TestAnalysis(t *testing.T) {
	a, home := newAnalysis(t)
	for path, size := range map[string]int{
		`AppData\Local\npm-cache\_cacache\a`:                 64 * kb,
		`AppData\Local\npm-cache\_logs\b`:                    128 * kb,
		`AppData\Local\Discord\app.exe`:                      64 * kb,
		`AppData\Roaming\Code\User\settings`:                 64 * kb,
		`AppData\Roaming\Code\CachedData\c`:                  64 * kb,
		`AppData\Roaming\Big\d`:                              128 * kb,
		`AppData\Roaming\Small\e`:                            64 * kb,
		`AppData\Local\Microsoft\Big\f`:                      128 * kb,
		`AppData\Local\Microsoft\Small\g`:                    64 * kb,
		`AppData\Local\Programs\Python\Python312\python.exe`: 64 * kb,
		`AppData\Local\Programs\Python\Python312\Lib\h`:      64 * kb,
		`AppData\Local\Programs\Python\NotPython\i`:          4 * kb,
		`AppData\Local\Programs\Editor\j`:                    128 * kb,
		`AppData\Local\Docker\wsl\disk\docker_data.vhdx`:     512 * kb,
		`AppData\Local\Docker\log`:                           4 * kb,
		`AppData\Local\Packages\Distro\LocalState\ext4.vhdx`: 512 * kb,
		`AppData\Local\Temp\0A1B\swap.vhdx`:                  512 * kb,
		`AppData\Local\Temp\k`:                               4 * kb,
		`.claude\projects\l`:                                 64 * kb,
		`OtherPython\python.exe`:                             64 * kb,
		`Documents\never`:                                    512 * kb,
	} {
		write(t, filepath.Join(home, path), size)
	}
	a.software = catalog.Software{Names: []string{"Microsoft Visual Studio Code (User)"}}
	// The same installation is registered and in a known place.
	a.pythons = []python{{path: filepath.Join(home, "OtherPython")}, {path: strings.ToUpper(filepath.Join(home, `AppData\Local\Programs\Python\Python312`))}, {path: filepath.Join(home, "Removed")}}
	a.disks = []string{filepath.Join(home, `AppData\Local\Packages\Distro\LocalState`)}

	got := items(t, a, home)
	// Without regard to case, because of the registered path above.
	for path, item := range got {
		delete(got, path)
		got[strings.ToLower(path)] = item
	}
	tests := []struct {
		path                     string
		area                     inventory.Area
		size                     int64
		proposal, cache, purpose bool
		command                  string
	}{
		{"AppData/Local/npm-cache/_cacache", inventory.AreaAppData, 64 * kb, true, true, true, "npm cache clean --force"},
		{"AppData/Local/npm-cache", inventory.AreaAppData, 128 * kb, false, false, false, ""},
		{"AppData/Local/Discord", inventory.AreaAppData, 64 * kb, true, false, true, ""},
		{"AppData/Roaming/Code", inventory.AreaAppData, 64 * kb, false, false, true, ""},
		{"AppData/Roaming/Code/CachedData", inventory.AreaAppData, 64 * kb, true, true, true, ""},
		{"AppData/Roaming/Big", inventory.AreaAppData, 128 * kb, false, false, false, ""},
		{"AppData/Local/Microsoft/Big", inventory.AreaAppData, 128 * kb, false, false, false, ""},
		{"AppData/Local/Programs/Python/Python312", inventory.AreaPython, 128 * kb, false, false, true, ""},
		{"OtherPython", inventory.AreaPython, 64 * kb, false, false, true, ""},
		{"AppData/Local/Programs/Editor", inventory.AreaAppData, 128 * kb, false, false, true, ""},
		{"AppData/Local/Docker", inventory.AreaAppData, 4 * kb, true, false, true, ""},
		{"AppData/Local/Temp", inventory.AreaAppData, 4 * kb, true, false, true, ""},
		{".claude", inventory.AreaAgents, 64 * kb, true, false, true, ""},
	}
	for _, tt := range tests {
		item, ok := got[strings.ToLower(tt.path)]
		if !ok {
			t.Errorf("%s: missing", tt.path)
			continue
		}
		delete(got, strings.ToLower(tt.path))
		if item.Area != tt.area || item.Size != tt.size || item.IsSelectable() != tt.proposal || item.KnownCache != tt.cache ||
			(item.Purpose != "") != tt.purpose || item.CleanupCommand != tt.command ||
			item.ModifiedAt.IsZero() || item.ReadState != inventory.ReadComplete {
			t.Errorf("%s: %+v", tt.path, item)
		}
	}
	for path, item := range got {
		t.Errorf("unexpected item %s: %+v", path, item)
	}
	if len(a.warnings) != 0 {
		t.Errorf("warnings: %q", a.warnings)
	}
}

func TestSumIsNotOverTheFolder(t *testing.T) {
	a, home := newAnalysis(t)
	a.unknownOver = 0
	// Known folders inside other known, unknown and container folders.
	for _, path := range []string{
		`AppData\Roaming\Code\Cache\a`, `AppData\Roaming\Code\b`, `AppData\Local\Arduino15\staging\c`, `AppData\Local\Arduino15\d`,
		`AppData\Local\uv\cache\e`, `AppData\Local\uv\f`, `AppData\Local\Google\Chrome\User Data\Default\Cache\g`,
		`AppData\Local\Google\Chrome\User Data\h`, `AppData\Local\Microsoft\Edge\i`, `AppData\Local\Microsoft\Other\j`,
		`AppData\LocalLow\NVIDIA\PerDriverVersion\DXCache\k`, `AppData\LocalLow\NVIDIA\l`, `AppData\Roaming\uv\python\cpython\python.exe`,
		`AppData\Roaming\uv\m`, `.vscode\extensions\n`, `.vscode\o`,
	} {
		write(t, filepath.Join(home, path), 64*kb)
	}
	var sum int64
	for _, item := range items(t, a, home) {
		sum += item.Size
	}
	all, err := a.reader.Measure(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	if sum != all.Size { // Here every file belongs to an item.
		t.Errorf("sum of the items = %d, folder = %d", sum, all.Size)
	}
}

func TestResidue(t *testing.T) {
	a, home := newAnalysis(t)
	write(t, filepath.Join(home, `.codex\sessions\a`), 64*kb)
	for name, tt := range map[string]struct {
		software catalog.Software
		want     bool
	}{
		"absent":    {catalog.Software{}, true},
		"installed": {catalog.Software{Commands: []string{"codex"}}, false},
		"unknown":   {catalog.Software{Incomplete: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			a.software = tt.software
			item, ok := items(t, a, home)[".codex"]
			if !ok || item.IsProposal() != tt.want || item.Purpose == "" || item.CleanupCommand != "" {
				t.Errorf("found = %v, item = %+v", ok, item)
			}
		})
	}
}

func TestProgramName(t *testing.T) {
	a, home := newAnalysis(t)
	for _, path := range []string{
		`.codex\a`, `Registered\python.exe`, `Conda\python.exe`, `Unlisted\python.exe`,
		`AppData\Local\Python\managed\python.exe`, `AppData\Roaming\uv\python\cpython\python.exe`,
		`.pyenv\pyenv-win\versions\3.12.4\python.exe`,
	} {
		write(t, filepath.Join(home, path), 4*kb)
	}
	const name = "Python 3.12.4 (64-bit)"
	a.pythons = []python{
		{filepath.Join(home, "Registered"), name},
		{filepath.Join(home, "Conda"), "Conda 1"},
		{filepath.Join(home, "Unlisted"), "Python 3.11.1 (64-bit)"},
		// Registered with the name of the one above, as pyenv can do.
		{filepath.Join(home, `.pyenv\pyenv-win\versions\3.12.4`), name},
		{filepath.Join(home, `AppData\Roaming\uv\python\cpython`), name},
	}
	a.software = catalog.Software{Names: []string{"Codex"}, Listed: []catalog.ListedProgram{
		{Name: "Codex"},
		{Name: name},
		{Name: "Conda 1 (Python 3.12)", Folder: strings.ToUpper(filepath.Join(home, "Conda")) + `\`},
		{Name: "Python 3.14.0", Folder: filepath.Join(home, `AppData\Local\Python\managed`)},
	}}
	got := items(t, a, home)
	for path, want := range map[string]string{
		".codex":                            "Codex",
		"Registered":                        name,
		"Conda":                             "Conda 1 (Python 3.12)",
		"Unlisted":                          "",
		"AppData/Local/Python/managed":      "Python 3.14.0",
		"AppData/Roaming/uv/python/cpython": "",
		".pyenv/pyenv-win/versions/3.12.4":  "",
	} {
		item, ok := got[path]
		if !ok || item.ProgramName != want || item.IsProposal() {
			t.Errorf("%s: found = %v, %+v, want the program %q", path, ok, item, want)
		}
	}

	// Uninstalled: a new scan proposes the data left behind.
	a.software = catalog.Software{}
	if item := items(t, a, home)[".codex"]; item.ProgramName != "" || !item.IsSelectable() {
		t.Errorf("after the uninstallation: %+v", item)
	}
}

func TestPythonName(t *testing.T) {
	for _, tt := range [][4]string{
		{"Python 3.12 (64-bit)", "3.12", "3.12.4", "Python 3.12.4 (64-bit)"},
		{"Python 3.12 (64-bit)", "3.12", "", ""},
		{"Python 3.12 (64-bit)", "", "3.12.4", ""},
	} {
		if got := pythonName(tt[0], tt[1], tt[2]); got != tt[3] {
			t.Errorf("pythonName(%q, %q, %q) = %q, want %q", tt[0], tt[1], tt[2], got, tt[3])
		}
	}
}

func TestUnreadableFolderIsShown(t *testing.T) {
	a, home := newAnalysis(t)
	closed := filepath.Join(home, `AppData\Roaming\Closed`)
	write(t, filepath.Join(closed, "a"), 4*kb)
	write(t, filepath.Join(home, `AppData\Roaming\Open\b`), 128*kb)
	if out, err := exec.Command("icacls", closed, "/deny", "*S-1-1-0:(RD)").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	defer exec.Command("icacls", closed, "/remove:d", "*S-1-1-0").Run()

	got := items(t, a, home)
	if item := got["AppData/Roaming/Closed"]; item.ReadState != inventory.ReadUnreadable || item.IsProposal() {
		t.Errorf("closed folder: %+v", item)
	}
	if _, ok := got["AppData/Roaming/Open"]; !ok {
		t.Error("the other folder is missing")
	}
}

func TestCancelledAnalysis(t *testing.T) {
	a, home := newAnalysis(t)
	write(t, filepath.Join(home, `AppData\Roaming\Big\a`), 128*kb)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if found, err := a.run(ctx); !errors.Is(err, context.Canceled) || found != nil {
		t.Errorf("run = %v, %v", found, err)
	}
}

// TestInstalledSoftware only reads this PC: it checks that the sources exist.
func TestInstalledSoftware(t *testing.T) {
	reader, err := folders.NewReader()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	write(t, filepath.Join(home, `.local\bin\tool.exe`), 1)
	write(t, filepath.Join(home, `.local\bin\readme.txt`), 1)
	write(t, filepath.Join(home, `.vscode\extensions\acme.helper-1.0.0\a`), 1)
	t.Setenv("PATH", filepath.Join(home, "missing"))
	s, err := installedSoftware(reader, map[string]string{
		"~": home, "local": filepath.Join(home, "local"), "roaming": filepath.Join(home, "roaming"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Incomplete || len(s.Names) == 0 {
		t.Errorf("incomplete = %v, %d names", s.Incomplete, len(s.Names))
	}
	// Every Windows has components that the page does not show.
	if len(s.Listed) == 0 || len(s.Listed) >= len(s.Names) {
		t.Errorf("%d listed programs, %d names", len(s.Listed), len(s.Names))
	}
	for _, program := range s.Listed {
		if program.Name == "" || strings.HasPrefix(program.Name, "ms-resource:") || strings.HasPrefix(program.Name, "@") {
			t.Errorf("name that Windows does not show: %q", program.Name)
		}
	}
	if len(s.Commands) != 1 || s.Commands[0] != "tool" || len(s.Extensions) != 1 {
		t.Errorf("commands = %q, extensions = %q", s.Commands, s.Extensions)
	}
}

func TestCatalogItem(t *testing.T) {
	a, home := newAnalysis(t)
	for _, name := range []string{`.cline`, `AppData\Local\npm-cache\_cacache`, `AppData\Local\Temp`, `AppData\Roaming\Big`} {
		write(t, filepath.Join(home, name, "x"), 1)
	}
	absent := func() (catalog.Software, error) { return catalog.Software{}, nil }
	never := func() (catalog.Software, error) { return catalog.Software{}, errors.New("guasto") }
	for name, tt := range map[string]struct {
		path     string
		software func() (catalog.Software, error)
		action   inventory.Action
		known    bool
		fails    bool
	}{
		"absent program": {`.cline`, absent, inventory.ActionDelete, true, false},
		"installed again": {`.cline`, func() (catalog.Software, error) {
			return catalog.Software{Commands: []string{"cline"}, Extensions: []string{"saoudrizwan.claude-dev-1"}}, nil
		}, inventory.ActionNone, true, false},
		"cannot tell": {`.cline`, never, "", false, true},
		"cache":       {`AppData\Local\npm-cache\_cacache`, never, inventory.ActionClean, true, false},
		"Temp":        {`appdata\local\TEMP`, never, inventory.ActionDelete, true, false},
		"unknown":     {`AppData\Roaming\Big`, never, "", false, false},
		"missing":     {`.qwen`, never, "", false, false},
	} {
		item, known, err := a.catalogItem(filepath.Join(home, tt.path), tt.software)
		if known != tt.known || (err != nil) != tt.fails || item.Action() != tt.action {
			t.Errorf("%s: %+v, %v, %v", name, item, known, err)
		}
	}
}

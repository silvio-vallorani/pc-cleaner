package catalog

import (
	"path"
	"slices"
	"strings"
	"testing"

	"pc-cleaner/internal/inventory"
)

func TestState(t *testing.T) {
	software := Software{
		Commands:   []string{"Tool"},
		Names:      []string{"Example Editor (User)"},
		Extensions: []string{"acme.helper-1.2.3"},
	}
	incomplete := software
	incomplete.Incomplete = true
	tests := []struct {
		name     string
		software Software
		program  Program
		want     State
	}{
		{"by command", software, Program{Commands: []string{"tool"}}, Installed},
		{"by part of the name", software, Program{Names: []string{"example editor"}}, Installed},
		{"by extension", software, Program{Extensions: []string{"Acme.helper"}}, Installed},
		{"absent", software, Program{Commands: []string{"too"}, Names: []string{"Other"}, Extensions: []string{"acme.other"}}, Absent},
		{"no way to recognize it", software, Program{Name: "Tool"}, Unknown},
		{"absent, but not all was read", incomplete, Program{Commands: []string{"other"}}, Unknown},
		{"found, although not all was read", incomplete, Program{Commands: []string{"tool"}}, Installed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.software.State(tt.program); got != tt.want {
				t.Errorf("State() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProgramName(t *testing.T) {
	editor := Program{Name: "Editor", Commands: []string{"editor"}, Names: []string{"Editor", "Suite"}}
	listed := func(names ...string) Software {
		s := Software{Names: names}
		for _, name := range names {
			s.Listed = append(s.Listed, ListedProgram{Name: name})
		}
		return s
	}
	for _, tt := range []struct {
		name     string
		software Software
		program  Program
		want     string
		proposal bool
	}{
		{"registered", listed("Other", "Acme Editor 1.2 (User)"), editor, "Acme Editor 1.2 (User)", false},
		{"registered twice", listed("Editor 1", "Editor 1"), editor, "Editor 1", false},
		{"its own name wins", listed("Editor Updater", "editor", "Suite"), editor, "editor", false},
		{"inside another program", listed("Suite 3"), editor, "Suite 3", false},
		{"more than one could be it", listed("Editor 1", "Editor Plugin"), editor, "", false},
		{"only part of a word", listed("EditorDesk"), editor, "", false},
		{"registered but hidden by Windows", Software{Names: []string{"Editor"}}, editor, "", false},
		{"only a command", Software{Commands: []string{"editor"}}, editor, "", false},
		{"absent", Software{}, editor, "", true},
		{"not all was read", Software{Incomplete: true}, editor, "", false},
		{"no way to recognize it", listed("Pi Imager"), Program{Name: "Pi"}, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			item := Entry{Purpose: "dati", Program: tt.program}.Item(tt.software)
			if item.ProgramName != tt.want || item.IsProposal() != tt.proposal {
				t.Errorf("program %q, proposal %v, want %q, %v", item.ProgramName, item.IsProposal(), tt.want, tt.proposal)
			}
		})
	}
	cache := Entry{Purpose: "cache", Kind: Cache, Program: editor}
	if item := cache.Item(listed("Editor")); item.ProgramName != "" {
		t.Errorf("a cache has the program %q", item.ProgramName)
	}
}

func TestEntries(t *testing.T) {
	seen := map[string]bool{}
	for _, entry := range Entries() {
		if entry.Purpose == "" || len(entry.Paths) == 0 {
			t.Errorf("incomplete entry: %+v", entry)
		}
		if entry.Command != "" && entry.Kind != Cache {
			t.Errorf("%s: only a cache can have a command", entry.Purpose)
		}
		if entry.Area == inventory.AreaAgents && entry.Kind != Data {
			t.Errorf("%s: the data of an agent is not a cache", entry.Purpose)
		}
		if item := entry.Item(Software{Incomplete: true}); item.IsProposal() != (entry.Kind != Data) {
			t.Errorf("%s: proposal = %v with nothing known", entry.Purpose, item.IsProposal())
		}
		if item := entry.Item(Software{}); item.KeepFolder != (entry.Kind == Temporary) {
			t.Errorf("%s: KeepFolder = %v", entry.Purpose, item.KeepFolder)
		}
		for _, p := range entry.Paths {
			root, rest, _ := strings.Cut(p, "/")
			if !strings.Contains(" ~ local roaming locallow ", " "+root+" ") || rest == "" || path.Clean(p) != p {
				t.Errorf("invalid path %q", p)
			}
			if _, err := path.Match(p, ""); err != nil {
				t.Errorf("invalid pattern %q", p)
			}
			if seen[strings.ToLower(p)] {
				t.Errorf("%q appears twice", p)
			}
			seen[strings.ToLower(p)] = true
		}
	}
}

// Every command of the catalog runs with a known program, or is on this list of
// those that the tool replaces by emptying the folder.
func TestCleanup(t *testing.T) {
	emptied := map[string]bool{
		"npm --force cache npx rm": true, "yarn cache clean --mirror": true,
		"dart pub cache clean": true, "npx playwright uninstall --all": true,
	}
	programs := []string{"npm", "pnpm", "yarn", "bun", "pip", "uv", "dotnet", "go", "ccache"}
	for _, entry := range Entries() {
		item := entry.Item(Software{})
		cleanup, ok := CleanupOf(item)
		if want := entry.Command != "" && !emptied[entry.Command]; ok != want {
			t.Errorf("%s: runs %q = %v, want %v", entry.Purpose, entry.Command, ok, want)
			continue
		}
		if !ok {
			continue
		}
		if command := strings.Join(append([]string{cleanup.Program}, cleanup.Args...), " "); command != entry.Command {
			t.Errorf("it shows %q and runs %q", entry.Command, command)
		}
		if !slices.Contains(programs, cleanup.Program) || len(cleanup.Locate) == 0 || strings.ContainsAny(entry.Command+strings.Join(cleanup.Locate, " "), "\"'`&|<>^%$;") {
			t.Errorf("unexpected command %q: %+v", entry.Command, cleanup)
		}
		item.KnownCache = false
		if _, ok := CleanupOf(item); ok {
			t.Errorf("%q runs on something that is not a cache", entry.Command)
		}
	}
}

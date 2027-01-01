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

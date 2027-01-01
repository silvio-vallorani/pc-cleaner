package links

import (
	"reflect"
	"strings"
	"testing"

	"pc-cleaner/internal/inventory"
)

func TestBlock(t *testing.T) {
	const residue = `C:\Users\Prova\Residuo`
	win := func(path, target string) inventory.Link { return inventory.Link{Path: path, Target: target} }
	wsl := func(path, target string) inventory.Link {
		return inventory.Link{Distribution: "Prova", Path: path, Target: target}
	}
	for name, tt := range map[string]struct {
		distribution, path string // The item, a residue.
		links              []inventory.Link
		by                 string // Empty if the item stays selectable.
	}{
		"to the item":             {"", residue, []inventory.Link{win(`C:\altro\l`, `c:\users\prova\residuo\`)}, `C:\altro\l`},
		"to a subfolder":          {"", residue, []inventory.Link{win(`C:\altro\l`, `\\?\C:\Users\Prova\Residuo\a\b`)}, `C:\altro\l`},
		"relative":                {"", residue, []inventory.Link{win(`C:\Users\Prova\x\l`, `..\Residuo\a`)}, `C:\Users\Prova\x\l`},
		"from the drive":          {"", residue, []inventory.Link{win(`C:\altro\l`, `\Users\Prova\Residuo`)}, `C:\altro\l`},
		"same start of the name":  {"", residue, []inventory.Link{win(`C:\altro\l`, residue+`2\a`)}, ""},
		"to a folder above":       {"", residue, []inventory.Link{win(`C:\altro\l`, `C:\Users\Prova`)}, ""},
		"internal":                {"", residue, []inventory.Link{win(residue+`\a\l`, residue+`\b`), win(residue+`\m`, `a`)}, ""},
		"broken":                  {"", residue, []inventory.Link{win(`C:\altro\l`, `E:\manca`)}, ""},
		"loop":                    {"", residue, []inventory.Link{win(`C:\a`, `C:\b`), win(`C:\b`, `C:\a`)}, ""},
		"through another link":    {"", residue, []inventory.Link{win(`C:\altro\l`, `C:\m\Residuo\a`), win(`C:\m`, `C:\Users\Prova`)}, `C:\altro\l`},
		"item behind a link":      {"", `C:\dati\Residuo`, []inventory.Link{win(`C:\dati`, `D:\dati`), win(`D:\l`, `D:\dati\Residuo`)}, `D:\l`},
		"from WSL to Windows":     {"", residue, []inventory.Link{wsl("/home/p/l", "/mnt/c/Users/Prova/Residuo")}, "/home/p/l (WSL Prova)"},
		"in WSL":                  {"Prova", "/home/p/r", []inventory.Link{wsl("/home/p/l", "r/a")}, "/home/p/l (WSL Prova)"},
		"in WSL, other case":      {"Prova", "/home/p/r", []inventory.Link{wsl("/home/p/l", "R/a")}, ""},
		"in another distribution": {"Altra", "/home/p/r", []inventory.Link{wsl("/home/p/l", "r/a")}, ""},
		"from Windows to WSL":     {"Prova", "/home/p/r", []inventory.Link{win(`C:\l`, `\\wsl.localhost\prova\home\p\r`)}, `C:\l`},
		"two links": {"", residue, []inventory.Link{win(`C:\l2`, residue), win(`C:\l1`, residue)},
			`C:\l1 (altri collegamenti: 1)`},
	} {
		t.Run(name, func(t *testing.T) {
			item := inventory.Item{Distribution: tt.distribution, Path: tt.path, Purpose: "residuo", Reason: "assente"}
			cache, unknown := item, item
			cache.KnownCache, unknown.Reason = true, ""
			items := []inventory.Item{item, cache, unknown}
			kept := Block(items, tt.links)
			var want []string
			if tt.by != "" {
				want = []string{"È usata tramite un collegamento da " + tt.by}
			}
			if !reflect.DeepEqual(items[0].BlockReasons, want) {
				t.Errorf("BlockReasons = %q, want %q", items[0].BlockReasons, want)
			}
			if items[1].IsBlocked() || items[2].IsBlocked() {
				t.Errorf("a cache or an item that is not a proposal is blocked: %+v", items[1:])
			}
			if (len(kept) > 0) != (tt.by != "") {
				t.Errorf("kept %+v", kept)
			}
			// The kept links alone give the same answer.
			again := []inventory.Item{item}
			if Block(again, kept); !reflect.DeepEqual(again[0].BlockReasons, want) {
				t.Errorf("with the kept links: %q, want %q", again[0].BlockReasons, want)
			}
		})
	}
}

func TestBlockKeepsOtherReasons(t *testing.T) {
	items := []inventory.Item{{Path: `C:\r`, Purpose: "repository", Reason: "r", BlockReasons: []string{"Contiene modifiche"}}}
	Block(items, []inventory.Link{{Path: `C:\l`, Target: `C:\r`}})
	if got := strings.Join(items[0].BlockReasons, "; "); got != `Contiene modifiche; È usata tramite un collegamento da C:\l` {
		t.Errorf("BlockReasons = %q", got)
	}
}

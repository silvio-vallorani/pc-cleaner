package datadir

import (
	"path/filepath"
	"testing"
)

func TestPath(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	got, err := Path()
	if want := filepath.Join(base, "pc-cleaner-dev"); err != nil || got != want {
		t.Fatalf("Path() = %q, %v; want %q", got, err, want)
	}

	t.Setenv("LOCALAPPDATA", "")
	if got, err := Path(); err == nil {
		t.Fatalf("Path() without LOCALAPPDATA = %q, want an error", got)
	}
}

func TestIsRelease(t *testing.T) {
	if IsRelease() {
		t.Fatal("a test counts as the release version")
	}
	t.Cleanup(func(old string) func() { return func() { name = old } }(name))
	for value, want := range map[string]bool{"pc-cleaner": true, "": false, "PC-Cleaner": false, "pc-cleaner2": false} {
		if name = value; IsRelease() != want {
			t.Errorf("name %q: IsRelease() = %v", value, !want)
		}
	}
}

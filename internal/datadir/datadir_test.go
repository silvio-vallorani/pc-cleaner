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

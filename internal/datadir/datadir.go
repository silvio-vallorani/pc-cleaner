// Package datadir decides where the tool keeps its own data.
package datadir

import (
	"errors"
	"os"
	"path/filepath"
)

// name is the development folder unless scripts/build.sh --release replaces it,
// so tests and development builds never touch the real data.
var name = "pc-cleaner-dev"

// IsRelease reports whether this is the version for real use. Any name other
// than the one set by scripts/build.sh --release counts as development.
func IsRelease() bool { return name == "pc-cleaner" }

// Path returns the data folder. It does not create it.
func Path() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", errors.New("la variabile LOCALAPPDATA non è impostata")
	}
	return filepath.Join(base, name), nil
}

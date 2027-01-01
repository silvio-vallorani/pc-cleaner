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

// Path returns the data folder. It does not create it.
func Path() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", errors.New("la variabile LOCALAPPDATA non è impostata")
	}
	return filepath.Join(base, name), nil
}

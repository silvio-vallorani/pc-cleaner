//go:build !windows

package guard

import "path/filepath"

// RealPath returns the absolute path without links. The path must exist.
func RealPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

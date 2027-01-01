// Package guard holds the limits that every action must check on the real path:
// where a development version may act, and what is in the Area delicata.
package guard

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"pc-cleaner/internal/datadir"
)

// testPrefix starts the name of every test folder, so that a real folder cannot
// become one by mistake.
const testPrefix = "pc-cleaner-test-"

// ErrDevelopment is returned when a development version would act on something real.
var ErrDevelopment = errors.New("questa è una versione di sviluppo: agisce solo nelle cartelle di prova")

// place is a real path, in a WSL distribution or outside WSL if it is empty.
type place struct{ distribution, path string }

var (
	mu          sync.Mutex // Protects testFolders.
	testFolders []place
)

// NewTestFolder creates a folder in the temporary folder of the system, where a
// development version may act until the process ends. The caller removes it.
func NewTestFolder() (string, error) {
	dir, err := os.MkdirTemp("", testPrefix)
	if err != nil {
		return "", err
	}
	if dir, err = RealPath(dir); err != nil {
		return "", err
	}
	allow(place{path: dir})
	return dir, nil
}

// AllowWSLTestFolder is like NewTestFolder for a folder that the caller has just
// created in a distribution. Its name must start with "pc-cleaner-test-" and
// dir must be its real path.
func AllowWSLTestFolder(distribution, dir string) error {
	if distribution == "" || !isCleanWSL(dir) || !strings.HasPrefix(path.Base(dir), testPrefix) {
		return fmt.Errorf("%q non è una cartella di prova di WSL", dir)
	}
	allow(place{distribution, dir})
	return nil
}

func allow(folder place) {
	mu.Lock()
	defer mu.Unlock()
	testFolders = append(testFolders, folder)
}

// CheckAction returns an error if this version of the tool may not act on a
// path: a development version acts only inside a test folder. It follows links
// and mapped drives. Inside WSL it cannot: there the caller passes the real path.
//
// It does not say that the action is right: that is up to the plan.
func CheckAction(distribution, target string) error {
	if datadir.IsRelease() {
		return nil
	}
	if distribution == "" {
		realPath, err := RealPath(target)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrDevelopment, err)
		}
		target = realPath
	} else if !isCleanWSL(target) {
		return fmt.Errorf("%w: %q", ErrDevelopment, target)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, folder := range testFolders {
		if folder.distribution == distribution && inside(distribution, target, folder.path) {
			return nil
		}
	}
	return fmt.Errorf("%w: %q", ErrDevelopment, target)
}

// inside reports whether target is strictly below folder. Both are real paths.
func inside(distribution, target, folder string) bool {
	separator := "/"
	if distribution == "" {
		separator = string(filepath.Separator)
		if runtime.GOOS == "windows" {
			target, folder = strings.ToLower(target), strings.ToLower(folder)
		}
	}
	return strings.HasPrefix(target, folder+separator)
}

func isCleanWSL(dir string) bool { return path.IsAbs(dir) && path.Clean(dir) == dir }

// InSensitiveArea reports whether a Windows path is really on drive D, also when
// it gets there through a link or a mapped drive. On an error do not act.
func InSensitiveArea(target string) (bool, error) {
	realPath, err := RealPath(target)
	if err != nil {
		return false, err
	}
	return onSensitiveDrive(realPath), nil
}

func onSensitiveDrive(realPath string) bool {
	return len(realPath) >= 2 && strings.EqualFold(realPath[:2], "D:")
}

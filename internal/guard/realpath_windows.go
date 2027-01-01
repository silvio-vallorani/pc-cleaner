package guard

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// RealPath returns the path as Windows knows it: without links, mapped drives
// (subst) and short names. The path must exist.
func RealPath(path string) (string, error) {
	failed := func(err error) (string, error) {
		return "", &fs.PathError{Op: "realpath", Path: path, Err: err}
	}
	if !filepath.IsAbs(path) {
		return failed(fs.ErrInvalid)
	}
	long := path
	if !strings.HasPrefix(long, `\\`) {
		long = `\\?\` + filepath.Clean(long)
	}
	name, err := windows.UTF16PtrFromString(long)
	if err != nil {
		return failed(err)
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return failed(err)
	}
	defer windows.CloseHandle(handle)
	final, err := PathOfHandle(handle)
	if err != nil {
		return failed(err)
	}
	return final, nil
}

// PathOfHandle is RealPath for a file or folder that is already open, which
// nobody can replace with another one.
func PathOfHandle(handle windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
	if err != nil {
		return "", err
	}
	if int(n) >= len(buf) {
		return "", errors.New("percorso troppo lungo")
	}
	final := windows.UTF16ToString(buf[:n])
	// A network path stays as it is: it is never on a local drive.
	if rest := strings.TrimPrefix(final, `\\?\`); len(rest) >= 2 && rest[1] == ':' {
		return rest, nil
	}
	return final, nil
}

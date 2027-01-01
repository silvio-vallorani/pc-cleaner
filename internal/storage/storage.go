// Package storage keeps the saved scans and the usage dates in the data folder.
// Only this package and deleter may delete files: only_deleter_test.go checks it.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"pc-cleaner/internal/inventory"
)

const (
	// The names are in UTC and have a fixed width, so their order is chronological.
	scanLayout = "scan-20060102T150405.000000000Z.json"
	tempSuffix = ".tmp"
	usageFile  = "usage-dates.txt"
)

// scanName matches the files created by SaveScan, also the temporary ones left
// by an interrupted save, because they contain scan results too.
var scanName = regexp.MustCompile(`^scan-\d{8}T\d{6}\.\d{9}Z\.json(\.tmp)?$`)

// Store reads and writes the data folder Dir, which may not exist yet.
type Store struct{ Dir string }

// SaveScan writes the scan to its own dated file. A scan with the same date
// replaces the saved one: an interruption leaves the old one or the new one,
// complete. It does not add a usage date.
func (s Store) SaveScan(scan inventory.Scan) (err error) {
	data, err := json.Marshal(scan)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(s.Dir, scan.Date.UTC().Format(scanLayout))
	temp := path + tempSuffix
	// An interrupted save may have left it. Without this no other could work.
	if err := os.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(temp)
		}
	}()
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	// Only a complete file gets the final name.
	return os.Rename(temp, path)
}

// LastScan returns the most recent valid scan, or nil if there is none, and a
// warning for each more recent file that it had to ignore.
func (s Store) LastScan() (*inventory.Scan, []string, error) {
	names, err := s.scanFiles()
	if err != nil {
		return nil, nil, err
	}
	var warnings []string
	for i := len(names) - 1; i >= 0; i-- {
		if strings.HasSuffix(names[i], tempSuffix) {
			continue
		}
		var scan inventory.Scan
		data, err := os.ReadFile(filepath.Join(s.Dir, names[i]))
		if err == nil {
			err = json.Unmarshal(data, &scan)
		}
		if err == nil && scan.Date.IsZero() {
			err = errors.New("manca la data")
		}
		if err == nil {
			return &scan, warnings, nil
		}
		warnings = append(warnings, fmt.Sprintf("La scansione salvata %s non si può leggere ed è stata ignorata: %v", names[i], err))
	}
	return nil, warnings, nil
}

// AddUsageDate records one use of the tool. Call it only for a scan started
// with "Scansiona".
func (s Store) AddUsageDate(date time.Time) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(s.Dir, usageFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(date.Format(time.RFC3339) + "\n")
	return errors.Join(err, file.Close())
}

// DeleteScans deletes the saved scans and nothing else. If a file cannot be
// deleted it goes on with the others and returns the errors.
func (s Store) DeleteScans() error {
	names, err := s.scanFiles()
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		errs = append(errs, os.Remove(filepath.Join(s.Dir, name)))
	}
	return errors.Join(errs...)
}

// scanFiles lists the names created by SaveScan, oldest first. It skips links
// and refuses a data folder that is itself a link, which could lead elsewhere.
func (s Store) scanFiles() ([]string, error) {
	info, err := os.Lstat(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsDir() || info.Mode()&fs.ModeIrregular != 0 {
		return nil, fmt.Errorf("la cartella dati %s è un collegamento o non è una cartella", s.Dir)
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && scanName.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

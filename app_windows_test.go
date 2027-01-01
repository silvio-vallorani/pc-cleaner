package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/scanner"
	"pc-cleaner/internal/storage"
)

// newApp returns an App that scans and saves only in fake folders.
func newApp(t *testing.T) (*App, string) {
	t.Helper()
	root := t.TempDir()
	cache := filepath.Join(root, "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := scanner.Scanner{
		NewReader: folders.NewReader,
		Caches:    func(*folders.Reader) ([]string, error) { return nil, nil },
		Repositories: func(context.Context, *folders.Reader, []string) ([]inventory.Item, []string, error) {
			return nil, nil, nil
		},
		UserData: func(ctx context.Context, r *folders.Reader, _ []string) ([]inventory.Item, []string, error) {
			m, err := r.Measure(ctx, cache)
			return []inventory.Item{{Path: cache, Size: m.Size}}, nil, err
		},
		WSL: func(context.Context, *folders.Reader) ([]inventory.Item, []inventory.VirtualDisk, []inventory.Link, []string, error) {
			return nil, nil, nil, nil, nil
		},
	}
	data := filepath.Join(root, "data")
	return &App{store: storage.Store{Dir: data}, scan: s.Run, emit: func(scanner.Progress) {}}, data
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestScanSaveReopenDelete(t *testing.T) {
	app, data := newApp(t)
	if scan, err := app.LastScan(); scan != nil || err != nil || files(t, data) != nil {
		t.Fatalf("first start: %v, %v, files %v", scan, err, files(t, data))
	}
	scan, err := app.StartScan()
	if err != nil || len(scan.Items) != 1 || len(scan.Warnings) != 0 {
		t.Fatalf("StartScan() = %+v, %v", scan, err)
	}

	reopened := &App{store: app.store}
	last, err := reopened.LastScan()
	if err != nil || !last.Date.Equal(scan.Date) || len(last.Items) != 1 || last.Items[0].Path != scan.Items[0].Path {
		t.Fatalf("LastScan() = %+v, %v", last, err)
	}
	if names := files(t, data); len(names) != 2 {
		t.Errorf("files = %v, want a scan and the usage dates", names)
	}
	if err := reopened.DeleteSavedScans(); err != nil {
		t.Fatal(err)
	}
	if last, err := reopened.LastScan(); last != nil || err != nil {
		t.Errorf("after the deletion: %v, %v", last, err)
	}
	if names := files(t, data); !slices.Equal(names, []string{"usage-dates.txt"}) {
		t.Errorf("files = %v, want only the usage dates", names)
	}
}

func TestCancelledScanLeavesNoTrace(t *testing.T) {
	app, data := newApp(t)
	started := make(chan bool)
	app.scan = func(ctx context.Context, _ func(scanner.Progress)) (inventory.Scan, error) {
		close(started)
		<-ctx.Done()
		return inventory.Scan{Date: time.Now()}, ctx.Err()
	}
	app.CancelScan() // Nothing to cancel.
	done := make(chan bool)
	go func() {
		defer close(done)
		if scan, err := app.StartScan(); scan != nil || err != nil {
			t.Errorf("StartScan() = %v, %v, want nil and no error", scan, err)
		}
	}()
	<-started
	if _, err := app.StartScan(); !errors.Is(err, errBusy) {
		t.Errorf("second scan: %v", err)
	}
	if err := app.DeleteSavedScans(); !errors.Is(err, errBusy) {
		t.Errorf("deletion during a scan: %v", err)
	}
	app.CancelScan()
	<-done
	if names := files(t, data); names != nil {
		t.Errorf("files = %v, want none", names)
	}
}

func TestFailures(t *testing.T) {
	app, data := newApp(t)
	if err := os.WriteFile(data, nil, 0o644); err != nil { // Not a folder: saving fails.
		t.Fatal(err)
	}
	if scan, err := app.StartScan(); err != nil || scan == nil || len(scan.Warnings) != 2 {
		t.Errorf("scan that cannot be saved: %+v, %v", scan, err)
	}

	app, data = newApp(t)
	app.scan = func(context.Context, func(scanner.Progress)) (inventory.Scan, error) {
		return inventory.Scan{}, errors.New("guasto")
	}
	if scan, err := app.StartScan(); scan != nil || err == nil || files(t, data) != nil {
		t.Errorf("failed scan: %v, %v, files %v", scan, err, files(t, data))
	}

	// Only damaged scans: the person must know.
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "scan-20270101T000000.000000000Z.json"), []byte("{"), 0o644)
	if scan, err := app.LastScan(); scan != nil || err == nil {
		t.Errorf("damaged scan: %v, %v", scan, err)
	}
}

func TestOpenInstalledApps(t *testing.T) {
	var opened []string
	var failure error
	app := &App{open: func(address string) error {
		opened = append(opened, address)
		return failure
	}}
	if err := app.OpenInstalledApps(); err != nil || !slices.Equal(opened, []string{"ms-settings:appsfeatures"}) {
		t.Errorf("opened %q, %v", opened, err)
	}
	failure = errors.New("guasto")
	if err := app.OpenInstalledApps(); !errors.Is(err, failure) || !strings.Contains(err.Error(), "Impostazioni, App, App installate") {
		t.Errorf("error = %v", err)
	}
}

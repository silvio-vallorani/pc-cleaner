package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/scanner"
	"pc-cleaner/internal/storage"
)

// App is the backend of the interface: frontend/main.js describes the contract.
// Wails calls each method in its own goroutine.
type App struct {
	store storage.Store
	scan  func(context.Context, func(scanner.Progress)) (inventory.Scan, error)
	emit  func(scanner.Progress)
	open  func(address string) error

	busy sync.Mutex // Held while the saved scans change.

	mu     sync.Mutex // Protects cancel.
	cancel context.CancelFunc
}

var errBusy = errors.New("un'altra operazione è ancora in corso")

// LastScan returns the last saved scan, or nil if there is none.
func (a *App) LastScan() (*inventory.Scan, error) {
	scan, warnings, err := a.store.LastScan()
	if err != nil {
		return nil, err
	}
	if scan == nil && len(warnings) > 0 {
		return nil, errors.New(strings.Join(warnings, " "))
	}
	if scan != nil {
		scan.Warnings = append(warnings, scan.Warnings...)
	}
	return scan, nil
}

// StartScan makes a scan, saves it and records one use of the tool. It returns
// nil if the scan is cancelled, and then it leaves no trace.
func (a *App) StartScan() (*inventory.Scan, error) {
	if !a.busy.TryLock() {
		return nil, errBusy
	}
	defer a.busy.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.mu.Lock()
	a.cancel = cancel
	a.mu.Unlock()

	started := time.Now()
	scan, err := a.scan(ctx, a.emit)
	if ctx.Err() != nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The person waited for this result: show it even if it cannot be saved.
	if err := a.store.SaveScan(scan); err != nil {
		scan.Warnings = append(scan.Warnings, "La scansione non è stata salvata: "+err.Error())
	}
	if err := a.store.AddUsageDate(started); err != nil {
		scan.Warnings = append(scan.Warnings, "La data di utilizzo non è stata salvata: "+err.Error())
	}
	return &scan, nil
}

// CancelScan stops the scan in progress, if there is one.
func (a *App) CancelScan() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

// installedAppsPage is the "App installate" page of Windows. It is fixed here
// because the interface must not be able to open anything else.
const installedAppsPage = "ms-settings:appsfeatures"

// OpenInstalledApps opens the page where the person uninstalls a program.
func (a *App) OpenInstalledApps() error {
	if err := a.open(installedAppsPage); err != nil {
		return fmt.Errorf("la pagina di Windows non si è aperta. Aprila a mano: Impostazioni, App, App installate. Motivo: %w", err)
	}
	return nil
}

func openAddress(address string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

// DeleteSavedScans deletes the saved scans. The usage dates stay.
func (a *App) DeleteSavedScans() error {
	if !a.busy.TryLock() {
		return errBusy
	}
	defer a.busy.Unlock()
	return a.store.DeleteScans()
}

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"pc-cleaner/internal/cleaner"
	"pc-cleaner/internal/deleter"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/plan"
	"pc-cleaner/internal/scanner"
	"pc-cleaner/internal/storage"
	"pc-cleaner/internal/wsl"
)

// App is the backend of the interface: frontend/main.js describes the contract.
// Wails calls each method in its own goroutine.
type App struct {
	store storage.Store
	scan  func(context.Context, func(scanner.Progress)) (inventory.Scan, error)
	emit  func(event string, progress scanner.Progress)
	open  func(address string) error
	plans plan.Planner

	busy    sync.Mutex      // Held during a scan, an action or a change of the saved scans.
	current *inventory.Scan // The one the person sees, also if it could not be saved. Protected by busy.

	mu     sync.Mutex // Protects cancel and acting.
	cancel context.CancelFunc
	acting bool // While ExecutePlan works.
}

// The names of the events in the contract.
const (
	scanProgress   = "scan:progress"
	actionProgress = "action:progress"
)

// newApp returns the App that acts on the systems of system.
func newApp(store storage.Store, scan func(context.Context, func(scanner.Progress)) (inventory.Scan, error), system func(distribution string) (plan.System, error)) *App {
	a := &App{store: store, scan: scan, emit: func(string, scanner.Progress) {}, open: openAddress}
	a.plans.Scan, a.plans.System = a.currentScan, system
	return a
}

// systems returns the real systems of this PC.
func systems() func(distribution string) (plan.System, error) {
	inWSL := wsl.NewSystems()
	return func(distribution string) (plan.System, error) {
		if distribution != "" {
			return inWSL.System(distribution)
		}
		engine, err := deleter.New()
		if err != nil {
			return nil, err
		}
		reader, err := folders.NewReader()
		if err != nil {
			return nil, err
		}
		caches, err := cleaner.New(engine, reader)
		if err != nil {
			return nil, err
		}
		return plan.NewWindows(struct {
			*cleaner.Cleaner
			*deleter.Engine
		}{caches, engine}), nil
	}
}

// start begins the only operation that can be in progress. The caller must call end.
func (a *App) start(acting bool) (ctx context.Context, end func(), err error) {
	if !a.busy.TryLock() {
		return nil, nil, errBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.cancel, a.acting = cancel, acting
	a.mu.Unlock()
	return ctx, func() {
		cancel()
		a.mu.Lock()
		a.acting = false
		a.mu.Unlock()
		a.busy.Unlock()
	}, nil
}

// currentScan returns the scan that the actions work on. Call it during an operation.
func (a *App) currentScan() (*inventory.Scan, error) {
	if a.current == nil {
		scan, _, err := a.store.LastScan()
		if err != nil {
			return nil, err
		}
		a.current = scan
	}
	return a.current, nil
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
	ctx, end, err := a.start(false)
	if err != nil {
		return nil, err
	}
	defer end()

	started := time.Now()
	scan, err := a.scan(ctx, func(p scanner.Progress) { a.emit(scanProgress, p) })
	if ctx.Err() != nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	current := scan
	a.current = &current // Without the warnings below, which are only about now.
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
func (a *App) CancelScan() { a.stop() }

// stop cancels the operation in progress, if there is one. It reports whether an
// action is finishing its current item.
func (a *App) stop() (acting bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	return a.acting
}

// PreparePlan checks the chosen items again and returns what would happen to
// them. It changes nothing. It returns nil if it is cancelled.
func (a *App) PreparePlan(ids []inventory.ItemID) (*inventory.Plan, error) {
	ctx, end, err := a.start(false)
	if err != nil {
		return nil, err
	}
	defer end()
	prepared, err := a.plans.Prepare(ctx, ids, a.reportAction)
	if ctx.Err() != nil {
		return nil, nil
	}
	return prepared, err
}

// ActionResult is the Result of a plan with the scan as it is now.
type ActionResult struct {
	inventory.Result
	Scan *inventory.Scan `json:"scan"`
}

// ExecutePlan acts on the items of a prepared plan. It returns an error only if
// it touched nothing. It is not a use of the tool: see AddUsageDate.
func (a *App) ExecutePlan(code string, names []inventory.WrittenName) (*ActionResult, error) {
	ctx, end, err := a.start(true)
	if err != nil {
		return nil, err
	}
	defer end()
	result, err := a.plans.Execute(ctx, code, names, a.reportAction)
	if err != nil {
		return nil, err
	}
	scan := plan.Update(*a.current, result.Outcomes) // Execute has just read it.
	a.current = &scan
	if slices.ContainsFunc(result.Outcomes, func(o inventory.Outcome) bool { return o.State != inventory.OutcomeNotDone }) {
		if err := a.store.SaveScan(scan); err != nil {
			result.Warnings = append(result.Warnings, "La scansione aggiornata non è stata salvata: alla riapertura può mostrare voci già eliminate. Motivo: "+err.Error())
		}
	}
	return &ActionResult{result, &scan}, nil
}

// CancelAction stops PreparePlan, or ExecutePlan before the next item.
func (a *App) CancelAction() { a.stop() }

func (a *App) reportAction(step, steps int, message string) {
	a.emit(actionProgress, scanner.Progress{Step: step, Steps: steps, Message: message})
}

// keepOpen reports whether the window must not close yet. Closing it in the
// middle of an item would leave it half done and hide its outcome.
func (a *App) keepOpen() bool {
	if !a.stop() {
		return false
	}
	a.reportAction(0, 0, "Finisco la voce in corso e mostro l'esito, poi puoi chiudere la finestra…")
	return true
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
	a.current = nil
	return a.store.DeleteScans()
}

//go:build windows

package main

import (
	"context"
	"embed"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailswindows "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"

	"pc-cleaner/internal/datadir"
	"pc-cleaner/internal/scanner"
	"pc-cleaner/internal/storage"
)

//go:embed frontend
var assets embed.FS

func main() {
	if err := run(); err != nil {
		// A GUI program has no console: without this box the error would be invisible.
		text, _ := windows.UTF16PtrFromString("PC Cleaner non si può aprire: " + err.Error())
		title, _ := windows.UTF16PtrFromString("PC Cleaner")
		windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
	}
}

func run() error {
	dataDir, err := datadir.Path()
	if err != nil {
		return err
	}
	app := &App{store: storage.Store{Dir: dataDir}, scan: scanner.New().Run, open: openAddress}
	return wails.Run(&options.App{
		Title:       "PC Cleaner",
		Width:       1100,
		Height:      750,
		AssetServer: &assetserver.Options{Assets: assets},
		Bind:        []any{app},
		OnStartup: func(ctx context.Context) {
			app.emit = func(p scanner.Progress) { runtime.EventsEmit(ctx, "scan:progress", p) }
		},
		Windows: &wailswindows.Options{
			// Otherwise WebView2 creates its own folder in %APPDATA%.
			WebviewUserDataPath: filepath.Join(dataDir, "WebView2"),
		},
	})
}

// Command preview shows the interface in a normal browser with an invented scan.
// It is a development tool: nothing here ends up in the .exe.
//
//	go run ./internal/preview
package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

//go:embed example.js
var exampleJS []byte

const mainScript = `<script src="main.js" defer></script>`

// handler serves the real interface, with a fake backend loaded before it and
// any extra scripts after it.
func handler(frontend string, extraScripts ...string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(frontend)))
	mux.HandleFunc("/example.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Write(exampleJS)
	})
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, _ *http.Request) {
		page, err := os.ReadFile(filepath.Join(frontend, "index.html"))
		if err == nil && !bytes.Contains(page, []byte(mainScript)) {
			err = fmt.Errorf("index.html does not contain %s", mainScript)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		scripts := `<script src="example.js"></script>` + mainScript
		for _, src := range extraScripts {
			scripts += `<script src="` + src + `" defer></script>`
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(bytes.Replace(page, []byte(mainScript), []byte(scripts), 1))
	})
	return mux
}

func main() {
	const address = "localhost:8765"
	fmt.Printf("http://%s\nAltri stati: ?state=empty, ?state=load-error, ?state=scan-error, ?state=old-scan, ?state=prepare-error, ?state=action-error\n", address)
	log.Fatal(http.ListenAndServe(address, handler("frontend")))
}

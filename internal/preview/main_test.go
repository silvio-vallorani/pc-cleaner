package main

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"testing"
)

// TestInterface runs interface_test.js in a real browser, once for each state.
func TestInterface(t *testing.T) {
	chrome := ""
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			chrome = path
			break
		}
	}
	if chrome == "" {
		t.Skip("Chrome or Chromium not found")
	}

	mux := http.NewServeMux()
	mux.Handle("/", handler("../../frontend", "interface_test.js"))
	mux.HandleFunc("/interface_test.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "interface_test.js")
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close) // After the parallel subtests.

	title := regexp.MustCompile(`<title>(.*?)</title>`)
	for _, query := range []string{"", "?state=empty", "?state=load-error", "?state=scan-error",
		"?state=actions", "?state=old-scan", "?state=prepare-error", "?state=action-error"} {
		t.Run(query, func(t *testing.T) {
			t.Parallel()
			out, err := exec.Command(chrome, "--headless", "--disable-gpu", "--no-first-run",
				"--user-data-dir="+t.TempDir(), "--virtual-time-budget=60000", "--dump-dom",
				server.URL+"/"+query).Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := title.FindSubmatch(out); got == nil || string(got[1]) != "PASS" {
				t.Errorf("result = %q, want PASS", got)
			}
		})
	}
}

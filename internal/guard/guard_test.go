package guard

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testFolder(t *testing.T) string {
	t.Helper()
	dir, err := NewTestFolder()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	dir := filepath.Join(parts...)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// linkDir makes a folder link that needs no administrator rights.
func linkDir(t *testing.T, target, link string) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	} else if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
	return link
}

func TestDevelopmentActsOnlyInTestFolders(t *testing.T) {
	dir := testFolder(t)
	inside := mkdir(t, dir, "a", "b")
	other := t.TempDir() // Created by a test, but not as a test folder.
	sibling := mkdir(t, dir+"-other")
	t.Cleanup(func() { os.RemoveAll(sibling) })

	allowed := []string{inside, filepath.Join(dir, "a"), linkDir(t, inside, filepath.Join(other, "in"))}
	refused := []string{
		dir, other, sibling, os.TempDir(), filepath.VolumeName(dir) + string(filepath.Separator),
		"", "a", filepath.Join(dir, "missing"),
		dir + string(filepath.Separator) + "a" + strings.Repeat(string(filepath.Separator)+"..", 2),
		linkDir(t, other, filepath.Join(dir, "out")),
		filepath.Join(linkDir(t, filepath.Dir(other), filepath.Join(dir, "up")), filepath.Base(other)),
	}
	if runtime.GOOS == "windows" {
		allowed = append(allowed, strings.ToUpper(inside), `\\?\`+inside)
		refused = append(refused, `\\?\`+other)
	}
	for _, path := range allowed {
		if err := CheckAction("", path); err != nil {
			t.Errorf("%q refused: %v", path, err)
		}
	}
	for _, path := range refused {
		if err := CheckAction("", path); !errors.Is(err, ErrDevelopment) {
			t.Errorf("%q: error %v, want ErrDevelopment", path, err)
		}
	}
	if err := CheckAction("Prova", inside); !errors.Is(err, ErrDevelopment) {
		t.Errorf("a Windows test folder is valid in WSL: %v", err)
	}
}

func TestDevelopmentInWSL(t *testing.T) {
	const dir = "/home/prova/pc-cleaner-test-1"
	for _, bad := range []string{"/", "/home/prova", "/home/prova/", "pc-cleaner-test-1", dir + "/..", dir + "/../pc-cleaner-test-2"} {
		if AllowWSLTestFolder("Prova", bad) == nil {
			t.Errorf("%q became a test folder", bad)
		}
	}
	if AllowWSLTestFolder("", dir) == nil {
		t.Error("a test folder without distribution")
	}
	if err := AllowWSLTestFolder("Prova", dir); err != nil {
		t.Fatal(err)
	}
	if err := CheckAction("Prova", dir+"/a"); err != nil {
		t.Error(err)
	}
	for _, refused := range [][2]string{
		{"Prova", dir}, {"Prova", dir + "2/a"}, {"Prova", dir + "/../a"}, {"Prova", "/home/prova"}, {"Prova", ""},
		{"Prova", "/home/prova/PC-CLEANER-TEST-1/a"}, {"Altra", dir + "/a"}, {"", dir + "/a"},
	} {
		if err := CheckAction(refused[0], refused[1]); !errors.Is(err, ErrDevelopment) {
			t.Errorf("%q: error %v, want ErrDevelopment", refused, err)
		}
	}
}

func TestOnSensitiveDrive(t *testing.T) {
	for path, want := range map[string]bool{
		`D:\prova`: true, `d:\`: true, `C:\D:\x`: false, `C:\prova`: false, `\\server\D`: false, "": false,
	} {
		if got := onSensitiveDrive(path); got != want {
			t.Errorf("%q: %v", path, got)
		}
	}
}

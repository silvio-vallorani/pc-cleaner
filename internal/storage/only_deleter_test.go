package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The check looks at names, whatever they belong to: a harmless function with
// one of these names must be renamed.
var (
	deletingName = regexp.MustCompile(`^(Remove|RemoveAll|Unlink|Unlinkat|Rmdir|DeleteFile\w*|RemoveDirectory\w*|SHFileOperation\w*|FILE_FLAG_DELETE_ON_CLOSE|FILE_DELETE_ON_CLOSE|FILE_DISPOSITION\w*|FileDispositionInfo\w*|SetFileInformationByHandle|NtSetInformationFile)$`)
	deletingText = regexp.MustCompile(`DeleteFile|RemoveDirectory|SHFileOperation|Remove-Item|\brmdir\b|\bunlink\b|^rm$|\brm -|^-delete$|^del$|\bdel /`)
)

// deleters are the only folders with code that deletes files.
var deleters = []string{"internal/deleter", "internal/storage"}

// findDeletions returns the position of every deletion in a Go source.
func findDeletions(name string, src any) ([]string, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, src, 0)
	if err != nil {
		return nil, err
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if deletingName.MatchString(n.Name) {
				found = append(found, files.Position(n.Pos()).String()+": "+n.Name)
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING && deletingText.MatchString(strings.Trim(n.Value, "\"`")) {
				found = append(found, files.Position(n.Pos()).String()+": "+n.Value)
			}
		}
		return true
	})
	return found, nil
}

func TestOnlyTwoPackagesDeleteFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	checked := 0
	deleting := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			hidden := strings.HasPrefix(entry.Name(), ".") && path != root
			if path == filepath.Join(root, "build") || hidden {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		checked++
		found, err := findDeletions(path, nil)
		folder, relErr := filepath.Rel(root, filepath.Dir(path))
		if relErr != nil {
			return relErr
		}
		if folder = filepath.ToSlash(folder); slices.Contains(deleters, folder) {
			deleting[folder] = deleting[folder] || len(found) > 0
			return err
		}
		for _, deletion := range found {
			t.Errorf("only %v may delete files: %s", deleters, deletion)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no source checked")
	}
	for _, folder := range deleters {
		if !deleting[folder] {
			t.Errorf("no deletion found in %s: the check does not recognize its code", folder)
		}
	}
}

func TestFindDeletions(t *testing.T) {
	for code, want := range map[string]int{
		`os.Remove("x")`:                          1,
		`f := os.RemoveAll; f("x")`:               1,
		`root.Remove("x")`:                        1,
		`windows.DeleteFile(p)`:                   1,
		`windows.NtSetInformationFile(h)`:         1,
		`kernel32.NewProc("DeleteFileW")`:         1,
		`exec.Command("rm", "-rf", "x")`:          1,
		`exec.Command("sh", "-c", "rm -rf x")`:    1,
		`delete(m, "peso del disco"); os.Open(p)`: 0,
	} {
		found, err := findDeletions("x.go", "package x\nfunc f() {\n"+code+"\n}")
		if err != nil || len(found) != want {
			t.Errorf("%s: found %v, %v; want %d", code, found, err, want)
		}
	}
}

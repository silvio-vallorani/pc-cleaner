package storage

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The check looks at names, whatever they belong to: a harmless function with
// one of these names must be renamed.
var (
	deletingName = regexp.MustCompile(`^(Remove|RemoveAll|Unlink|Unlinkat|Rmdir|DeleteFile\w*|RemoveDirectory\w*|SHFileOperation\w*|FILE_FLAG_DELETE_ON_CLOSE)$`)
	deletingText = regexp.MustCompile(`DeleteFile|RemoveDirectory|SHFileOperation|Remove-Item|\brmdir\b|\bunlink\b|^rm$|\brm -|^-delete$|^del$|\bdel /`)
)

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

func TestOnlyStorageDeletesFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	own := filepath.Join(root, "internal", "storage")
	checked := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			hidden := strings.HasPrefix(entry.Name(), ".") && path != root
			if path == own || path == filepath.Join(root, "build") || hidden {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		checked++
		found, err := findDeletions(path, nil)
		for _, deletion := range found {
			t.Errorf("only internal/storage may delete files: %s", deletion)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no source checked")
	}
}

func TestFindDeletions(t *testing.T) {
	for code, want := range map[string]int{
		`os.Remove("x")`:                          1,
		`f := os.RemoveAll; f("x")`:               1,
		`root.Remove("x")`:                        1,
		`windows.DeleteFile(p)`:                   1,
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

package userdata

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/folders"
)

// view is a part of the registry: 32 and 64 bit programs write in different ones.
type view struct {
	root   registry.Key
	access uint32
}

var views = []view{
	{registry.CURRENT_USER, 0},
	{registry.LOCAL_MACHINE, registry.WOW64_64KEY},
	{registry.LOCAL_MACHINE, registry.WOW64_32KEY},
}

// installedSoftware looks for programs in the registry, in the folders of
// commands and among the editor extensions. With an error the result is
// incomplete, and says so.
func installedSoftware(reader *folders.Reader, roots map[string]string) (catalog.Software, error) {
	var s catalog.Software
	var errs []error

	for _, v := range views {
		errs = append(errs, v.eachSubkey(`Software\Microsoft\Windows\CurrentVersion\Uninstall`, func(path string) error {
			name, err := v.value(path, "DisplayName")
			if name != "" {
				s.Names = append(s.Names, name)
			}
			return err
		}))
	}
	// Apps from the Microsoft Store.
	const packages = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`
	errs = append(errs, views[0].eachSubkey(packages, func(path string) error {
		s.Names = append(s.Names, path[strings.LastIndex(path, `\`)+1:])
		return nil
	}))

	home := roots["~"]
	for _, dir := range commandDirs(roots) {
		names, err := list(reader, dir)
		errs = append(errs, err)
		for _, name := range names {
			switch ext := strings.ToLower(filepath.Ext(name)); ext {
			case ".exe", ".cmd", ".bat", ".ps1", ".com":
				s.Commands = append(s.Commands, name[:len(name)-len(ext)])
			}
		}
	}

	for _, editor := range []string{".vscode", ".vscode-insiders", ".vscode-oss", ".cursor", ".windsurf", ".antigravity", ".kiro", ".trae"} {
		names, err := list(reader, filepath.Join(home, editor, "extensions"))
		errs = append(errs, err)
		s.Extensions = append(s.Extensions, names...)
	}
	jetbrains := filepath.Join(roots["roaming"], "JetBrains")
	products, err := list(reader, jetbrains)
	errs = append(errs, err)
	for _, product := range products {
		names, err := list(reader, filepath.Join(jetbrains, product, "plugins"))
		errs = append(errs, err)
		s.Names = append(s.Names, names...)
	}

	err = errors.Join(errs...)
	s.Incomplete = err != nil
	return s, err
}

// CommandDirs returns the folders where the programs of this PC are. Some may
// not exist.
func CommandDirs() ([]string, error) {
	roots, err := userFolders()
	if err != nil {
		return nil, err
	}
	return commandDirs(roots), nil
}

func commandDirs(roots map[string]string) []string {
	home := roots["~"]
	return append(filepath.SplitList(os.Getenv("PATH")),
		filepath.Join(roots["roaming"], "npm"),
		filepath.Join(roots["local"], "pnpm"),
		filepath.Join(roots["local"], `Microsoft\WindowsApps`),
		filepath.Join(roots["local"], `Microsoft\WinGet\Links`),
		filepath.Join(home, `.local\bin`),
		filepath.Join(home, `.bun\bin`),
		filepath.Join(home, `.cargo\bin`),
		filepath.Join(home, `.opencode\bin`),
		filepath.Join(home, `.lmstudio\bin`),
		filepath.Join(home, `go\bin`),
		filepath.Join(home, `scoop\shims`),
	)
}

// list returns the names in a folder. It is not reader.ReadDir, because programs
// are often reached through links. A missing folder is empty, and so is an
// ignored area, which must not be read.
func list(reader *folders.Reader, dir string) ([]string, error) {
	// A network folder could block the scan for a long time.
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
		return nil, nil
	}
	if _, err := reader.ReadDir(dir); errors.Is(err, folders.ErrIgnored) {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	// PATH can also name a file by mistake.
	if info, statErr := os.Stat(dir); errors.Is(err, fs.ErrNotExist) || statErr == nil && !info.IsDir() {
		return nil, nil
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names, err
}

// registeredPythons returns the installations registered as PEP 514 says.
func registeredPythons() ([]string, error) {
	var found []string
	var errs []error
	for _, v := range views {
		errs = append(errs, v.eachSubkey(`Software\Python`, func(company string) error {
			return v.eachSubkey(company, func(tag string) error {
				path, err := v.value(tag+`\InstallPath`, "")
				if filepath.IsAbs(path) {
					found = append(found, filepath.Clean(path))
				}
				return err
			})
		}))
	}
	return found, errors.Join(errs...)
}

// distributionFolders returns the folders with the virtual disks of WSL.
func distributionFolders() ([]string, error) {
	var found []string
	err := views[0].eachSubkey(`Software\Microsoft\Windows\CurrentVersion\Lxss`, func(path string) error {
		folder, err := views[0].value(path, "BasePath")
		if folder = strings.TrimPrefix(folder, `\\?\`); filepath.IsAbs(folder) {
			found = append(found, filepath.Clean(folder))
		}
		return err
	})
	return found, err
}

// eachSubkey calls f with the path of each subkey. A missing key has none. An
// error on a subkey does not stop the others.
func (v view) eachSubkey(path string, f func(string) error) error {
	k, err := registry.OpenKey(v.root, path, registry.ENUMERATE_SUB_KEYS|v.access)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	errs := []error{err}
	for _, name := range names {
		errs = append(errs, f(path+`\`+name))
	}
	return errors.Join(errs...)
}

// value returns a text, empty if the key or the value does not exist.
func (v view) value(path, name string) (string, error) {
	k, err := registry.OpenKey(v.root, path, registry.QUERY_VALUE|v.access)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer k.Close()
	value, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, registry.ErrUnexpectedType) {
		return "", nil
	}
	return value, err
}

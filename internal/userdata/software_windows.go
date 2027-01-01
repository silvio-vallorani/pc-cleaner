package userdata

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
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
			if name == "" {
				return err
			}
			s.Names = append(s.Names, name)
			folder, listed, listedErr := v.listed(path)
			if listed {
				s.Listed = append(s.Listed, catalog.ListedProgram{Name: name, Folder: folder})
			}
			return errors.Join(err, listedErr)
		}))
	}
	// Apps from the Microsoft Store.
	const packages = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`
	errs = append(errs, views[0].eachSubkey(packages, func(path string) error {
		fullName := path[strings.LastIndex(path, `\`)+1:]
		s.Names = append(s.Names, fullName)
		// A package without subkeys has no app of its own: it is a component.
		hasApp := false
		err := views[0].eachSubkey(path, func(string) error { hasApp = true; return nil })
		if !hasApp {
			return err
		}
		name, nameErr := views[0].value(path, "DisplayName")
		if name = packageName(fullName, name); name != "" {
			s.Listed = append(s.Listed, catalog.ListedProgram{Name: name})
		}
		return errors.Join(err, nameErr)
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

// listed reports whether the "App installate" page shows a registered program,
// and returns the folder that the program declares.
func (v view) listed(path string) (folder string, listed bool, err error) {
	var errs []error
	number := func(name string) uint64 {
		n, err := v.number(path, name)
		errs = append(errs, err)
		return n
	}
	text := func(name string) string {
		s, err := v.value(path, name)
		errs = append(errs, err)
		return s
	}
	uninstall := text("UninstallString")
	// Windows hides components and updates, and what cannot be uninstalled.
	listed = number("SystemComponent") != 1 && text("ParentKeyName") == "" &&
		(uninstall != "" || number("WindowsInstaller") == 1)

	folder = strings.Trim(text("InstallLocation"), `"`)
	if folder == "" && strings.HasPrefix(uninstall, `"`) {
		// Conda only declares its uninstaller, which is in the folder.
		program, _, _ := strings.Cut(uninstall[1:], `"`)
		folder = filepath.Dir(program)
	}
	return folder, listed, errors.Join(errs...)
}

var loadIndirectString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHLoadIndirectString")

// packageName turns the registered name of a Microsoft Store package into the
// one that Windows shows. It returns an empty text if that is not possible.
func packageName(fullName, name string) string {
	if resource, ok := strings.CutPrefix(name, "ms-resource:"); ok {
		if !strings.HasPrefix(resource, "//") {
			if !strings.Contains(resource, "/") {
				resource = "Resources/" + resource
			}
			identity, _, _ := strings.Cut(fullName, "_")
			resource = "//" + identity + "/" + strings.TrimPrefix(resource, "/")
		}
		name = "@{" + fullName + "?ms-resource:" + resource + "}"
	}
	if !strings.HasPrefix(name, "@") {
		return name
	}
	source, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return ""
	}
	buffer := make([]uint16, 512)
	result, _, _ := loadIndirectString.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0)
	if result != 0 {
		return ""
	}
	return windows.UTF16ToString(buffer)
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

// python is an installation registered as PEP 514 says.
type python struct {
	path string
	name string // With the full version, as its installer registers it.
}

func registeredPythons() ([]python, error) {
	var found []python
	var errs []error
	for _, v := range views {
		errs = append(errs, v.eachSubkey(`Software\Python`, func(company string) error {
			return v.eachSubkey(company, func(tag string) error {
				path, err := v.value(tag+`\InstallPath`, "")
				if !filepath.IsAbs(path) {
					return err
				}
				name, nameErr := v.value(tag, "DisplayName")
				short, shortErr := v.value(tag, "SysVersion")
				full, fullErr := v.value(tag, "Version")
				found = append(found, python{filepath.Clean(path), pythonName(name, short, full)})
				return errors.Join(err, nameErr, shortErr, fullErr)
			})
		}))
	}
	return found, errors.Join(errs...)
}

// pythonName returns the name given by the installer of python.org. The
// registration has "Python 3.12 (64-bit)", the page of Windows "Python 3.12.4 (64-bit)".
func pythonName(name, short, full string) string {
	if short == "" || full == "" {
		return ""
	}
	return strings.Replace(name, short, full, 1)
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

// number returns an integer, zero if the key or the value does not exist.
func (v view) number(path, name string) (uint64, error) {
	k, err := registry.OpenKey(v.root, path, registry.QUERY_VALUE|v.access)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer k.Close()
	value, _, err := k.GetIntegerValue(name)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, registry.ErrUnexpectedType) {
		return 0, nil
	}
	return value, err
}

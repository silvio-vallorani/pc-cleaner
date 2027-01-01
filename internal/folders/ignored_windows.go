package folders

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ignoredAreas returns the Windows folder and the OneDrive and SharePoint
// folders. Protected system files are recognized by isSystem instead.
func ignoredAreas() ([]string, error) {
	system, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return nil, fmt.Errorf("cartella di Windows non trovata: %w", err)
	}
	synced, err := syncedFolders(registry.CURRENT_USER, `Software`)
	if err != nil {
		return nil, fmt.Errorf("configurazione di OneDrive non leggibile: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	byName, err := namedOneDrive(home)
	if err != nil {
		return nil, err
	}
	return append(append([]string{system}, synced...), byName...), nil
}

// syncedFolders reads from the registry the folders that OneDrive syncs,
// SharePoint libraries included. software is the path of the Software key.
func syncedFolders(root registry.Key, software string) ([]string, error) {
	var found []string
	add := func(path string) {
		if filepath.IsAbs(path) {
			found = append(found, path)
		}
	}

	// One subkey for each synced folder.
	providers := software + `\SyncEngines\Providers\OneDrive`
	err := eachSubkey(root, providers, func(path string) error {
		return addValue(root, path, "MountPoint", add)
	})
	if err != nil {
		return nil, err
	}

	// One subkey for each account. Under Tenants, the names of the values are paths.
	accounts := software + `\Microsoft\OneDrive\Accounts`
	err = eachSubkey(root, accounts, func(account string) error {
		if err := addValue(root, account, "UserFolder", add); err != nil {
			return err
		}
		return eachSubkey(root, account+`\Tenants`, func(tenant string) error {
			k, err := registry.OpenKey(root, tenant, registry.QUERY_VALUE)
			if err != nil {
				return err
			}
			defer k.Close()
			names, err := k.ReadValueNames(-1)
			for _, name := range names {
				add(name)
			}
			return err
		})
	})
	return found, err
}

// eachSubkey calls f with the path of each subkey. A missing key has none.
func eachSubkey(root registry.Key, path string, f func(string) error) error {
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := f(path + `\` + name); err != nil {
			return err
		}
	}
	return nil
}

func addValue(root registry.Key, path, name string, add func(string)) error {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	value, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	add(value)
	return nil
}

// namedOneDrive finds the folders of accounts that were disconnected: they are
// no longer in the configuration, but they keep the name given by OneDrive.
func namedOneDrive(home string) ([]string, error) {
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if name == "onedrive" || strings.HasPrefix(name, "onedrive - ") {
			found = append(found, filepath.Join(home, entry.Name()))
		}
	}
	return found, nil
}

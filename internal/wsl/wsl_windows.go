package wsl

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/gitstate"
	"pc-cleaner/internal/inventory"
)

// timeout is how long WSL can stay silent. Starting a distribution is slow.
const timeout = 2 * time.Minute

// Analyze returns the items of every distribution, the virtual disks, the
// links and the warnings. It starts the distributions that are off, except those of Docker.
// It returns an error only if ctx is cancelled.
func Analyze(ctx context.Context, reader *folders.Reader) ([]inventory.Item, []inventory.VirtualDisk, []inventory.Link, []string, error) {
	registered, err := registeredDisks()
	if err != nil {
		return nil, nil, nil, []string{fmt.Sprintf("WSL non è stato analizzato: %v", err)}, ctx.Err()
	}
	if len(registered) == 0 {
		// Without distributions wsl.exe could offer to install one.
		return nil, nil, nil, []string{"WSL non è installato o non contiene distribuzioni."}, ctx.Err()
	}
	disks, warnings := measureDisks(ctx, reader, append(registered, dockerDisks()...))

	out, err := listNames(ctx)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("Le distribuzioni WSL non sono state analizzate: %v", err))
	}
	var items []inventory.Item
	var links []inventory.Link
	for _, name := range out {
		if ofDocker(name) {
			continue
		}
		d := newDistribution(name)
		if reader.OnProgress != nil {
			d.report = func(path string, files int, size int64) {
				reader.OnProgress(folders.Progress{Path: name + ": " + path, Files: files, Size: size})
			}
		}
		found, symlinks, more, err := d.analyze(ctx)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		items = append(items, found...)
		links = append(links, symlinks...)
		warnings = append(warnings, more...)
	}
	return items, disks, links, warnings, ctx.Err()
}

func newDistribution(name string) distribution {
	return distribution{
		name: name,
		command: func(ctx context.Context, args ...string) *exec.Cmd {
			// --exec passes the arguments as they are, without a shell.
			return wslCommand(ctx, append([]string{"--distribution", name, "--cd", "/", "--exec"}, args...)...)
		},
		root:        "/",
		timeout:     timeout,
		unknownOver: unknownOver,
	}
}

func wslCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "wsl.exe", args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")
	gitstate.HideConsole(cmd)
	return cmd
}

func listNames(ctx context.Context) ([]string, error) {
	out, err := distribution{command: wslCommand, timeout: timeout}.output(ctx, "--list", "--quiet")
	return parseNames([]byte(out)), err
}

// registeredDisks returns the disk of each distribution, without its size.
func registeredDisks() ([]inventory.VirtualDisk, error) {
	const path = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer k.Close()
	ids, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	var disks []inventory.VirtualDisk
	for _, id := range ids {
		k, err := registry.OpenKey(registry.CURRENT_USER, path+`\`+id, registry.QUERY_VALUE)
		if err != nil {
			return nil, err
		}
		name, _, nameErr := k.GetStringValue("DistributionName")
		folder, _, _ := k.GetStringValue("BasePath")
		file, _, _ := k.GetStringValue("VhdFileName")
		k.Close()
		if nameErr != nil {
			continue // Not a distribution.
		}
		if file == "" {
			file = "ext4.vhdx"
		}
		disks = append(disks, inventory.VirtualDisk{Distribution: name, Path: filepath.Join(strings.TrimPrefix(folder, `\\?\`), file)})
	}
	return disks, nil
}

// dockerDisks returns the disks where Docker Desktop keeps images and volumes:
// they are not registered as distributions.
func dockerDisks() []inventory.VirtualDisk {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(local, "Docker", "wsl", "*", "*.vhdx"))
	var disks []inventory.VirtualDisk
	for _, path := range paths {
		disks = append(disks, inventory.VirtualDisk{Distribution: "docker-desktop", Path: path})
	}
	return disks
}

func measureDisks(ctx context.Context, reader *folders.Reader, disks []inventory.VirtualDisk) ([]inventory.VirtualDisk, []string) {
	var measured []inventory.VirtualDisk
	var warnings []string
	met := map[string]bool{}
	for _, disk := range disks {
		if met[strings.ToLower(disk.Path)] {
			continue
		}
		met[strings.ToLower(disk.Path)] = true
		m, err := reader.Measure(ctx, disk.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // A distribution of WSL 1 has no disk.
		}
		if err != nil || m.ReadState != inventory.ReadComplete {
			warnings = append(warnings, fmt.Sprintf("Il disco virtuale di %s non si può misurare.", disk.Distribution))
			continue
		}
		disk.Size = m.Size
		measured = append(measured, disk)
	}
	return measured, warnings
}

// NewSystems returns what acts inside the distributions of this PC.
func NewSystems() *Systems { return &Systems{newDistribution: newDistribution} }

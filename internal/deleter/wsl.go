package deleter

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path"
	"strings"

	"pc-cleaner/internal/guard"
)

// WSL empties and deletes folders inside a distribution, as its default user. It
// needs real paths, already checked: see package wsl. The programs that it runs
// never follow a link and never enter another file system.
type WSL struct {
	Distribution string
	// Run runs a program of the distribution without a shell and returns what
	// it wrote on stderr, in English.
	Run func(ctx context.Context, args ...string) (string, error)
}

// TempPrefix starts the name that a folder gets, next to where it was, before it
// is deleted. A folder with this name is what an interrupted deletion left.
const TempPrefix = "pc-cleaner-delete-"

// maxArguments keeps a command below the limit of Windows, 32767 characters.
const maxArguments = 20000

// Empty removes the content of a folder, except the paths in skip with their
// content, and those in busy. It returns what could not be removed.
func (w WSL) Empty(ctx context.Context, folder string, skip, busy []string) ([]string, error) {
	if err := w.check(folder); err != nil {
		return nil, err
	}
	var keep []string
	kept := map[string]bool{}
	add := func(pattern string) {
		if !kept[pattern] {
			kept[pattern] = true
			keep = append(keep, "!", "-path", pattern)
		}
	}
	for n, name := range append(append([]string{}, skip...), busy...) {
		if !strings.HasPrefix(name, folder+"/") || path.Clean(name) != name {
			return nil, fmt.Errorf("il percorso da non toccare non è nella cartella: %q", name)
		}
		if n < len(skip) {
			add(literal(name) + "/*")
		}
		// A folder that contains something to keep must stay too.
		for ; name != folder; name = path.Dir(name) {
			add(literal(name))
		}
	}
	inside := append([]string{folder, "-xdev", "-mindepth", "1"}, keep...)
	size := 0
	for _, argument := range inside {
		size += len(argument) + 3
	}
	if size > maxArguments {
		return nil, errors.New("contiene troppi file in uso o da non toccare")
	}
	// Not even the owner can remove something from a read-only folder, such as
	// those of the Go modules. On the folders of others this fails, and so does
	// the next step, which says it.
	w.Run(ctx, append(append([]string{"find", folder, "-xdev", "-type", "d", "!", "-writable"}, keep...), "-exec", "chmod", "u+w", "--", "{}", "+")...)
	return result(w.Run(ctx, append(append([]string{"find"}, inside...), "-delete")...))
}

// Delete deletes a folder. First it gives it a temporary name: if that fails it
// has touched nothing, and moved is empty. Otherwise moved is where the rest is,
// if something could not be removed.
func (w WSL) Delete(ctx context.Context, folder string) (moved string, failed []string, err error) {
	if err := w.check(folder); err != nil {
		return "", nil, err
	}
	moved = path.Join(path.Dir(folder), TempPrefix+strings.ToLower(rand.Text()[:12]))
	if _, err := w.Run(ctx, "mv", "--no-target-directory", "--", folder, moved); err != nil {
		return "", nil, err
	}
	w.Run(ctx, "find", moved, "-xdev", "-type", "d", "!", "-writable", "-exec", "chmod", "u+w", "--", "{}", "+")
	failed, err = result(w.Run(ctx, "rm", "--recursive", "--force", "--one-file-system", "--", moved))
	return moved, failed, err
}

func (w WSL) check(folder string) error {
	if !path.IsAbs(folder) || path.Clean(folder) != folder || strings.Count(folder, "/") < 2 {
		return fmt.Errorf("non si può agire su %q", folder)
	}
	return guard.CheckAction(w.Distribution, folder)
}

// literal escapes what find would read as a pattern.
func literal(name string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(name)
}

// result finds in the messages of find and rm what was not removed. An error
// that they explain this way is not an error of the whole work.
func result(stderr string, err error) ([]string, error) {
	var failed []string
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		// Its content is already in the list, or had to stay.
		if strings.HasSuffix(line, "Directory not empty") {
			continue
		}
		if _, rest, ok := strings.Cut(line, "cannot delete "); ok {
			failed = append(failed, rest)
		} else if _, rest, ok := strings.Cut(line, "cannot remove "); ok {
			failed = append(failed, rest)
		}
	}
	if len(failed) > 0 {
		return failed, nil
	}
	return nil, err
}

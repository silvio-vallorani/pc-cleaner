// Package cleaner empties the known caches on Windows, with the official command
// of their program when it is there and acts on the right folder.
package cleaner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pc-cleaner/internal/catalog"
	"pc-cleaner/internal/datadir"
	"pc-cleaner/internal/deleter"
	"pc-cleaner/internal/folders"
	"pc-cleaner/internal/guard"
	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/userdata"
)

const (
	locateTimeout  = time.Minute
	commandTimeout = 10 * time.Minute
)

// Cleaner empties caches. Create it with New.
type Cleaner struct {
	engine *deleter.Engine
	reader *folders.Reader
	// programs are the folders where the commands are looked for.
	programs []string
	// workDir is where the commands start: a folder without projects, because
	// their files could change what a command does. pnpm must be able to write in it.
	workDir        string
	commandTimeout time.Duration
}

// New returns the Cleaner for this PC.
func New(engine *deleter.Engine, reader *folders.Reader) (*Cleaner, error) {
	programs, err := userdata.CommandDirs()
	if err != nil {
		return nil, err
	}
	workDir, err := datadir.Path()
	if err != nil {
		return nil, err
	}
	return &Cleaner{engine, reader, programs, workDir, commandTimeout}, nil
}

// Command returns the official command that Clean would run for a cache, for the
// person to see. It is empty if Clean would empty the folder by itself.
func (c *Cleaner) Command(ctx context.Context, item inventory.Item) string {
	if _, _, ok := c.official(ctx, item); !ok {
		return ""
	}
	return item.CleanupCommand
}

// Clean empties a known cache of Windows. With paths to skip it never runs a
// command, which would not know them. If a command fails, Clean says so and does
// not try another way. The caller completes the Outcome with item and action.
func (c *Cleaner) Clean(ctx context.Context, item inventory.Item, skip []string) inventory.Outcome {
	if item.Action() != inventory.ActionClean || item.Distribution != "" {
		return notDone(errors.New("non è una cache che si può pulire"))
	}
	// The same limits as the engine, also for the commands.
	if err := c.engine.Check(item.Path); err != nil {
		return notDone(err)
	}
	if len(skip) > 0 {
		return c.engine.Empty(ctx, item.Path, skip)
	}
	program, cleanup, ok := c.official(ctx, item)
	if ctx.Err() != nil {
		return notDone(errors.New("annullata"))
	}
	if !ok {
		return c.engine.Empty(ctx, item.Path, nil)
	}

	before, err := c.occupied(item.Path)
	if err != nil {
		return notDone(err)
	}
	_, commandErr := c.run(ctx, c.commandTimeout, program, cleanup.Args)
	after, err := c.occupied(item.Path)
	unchanged := err == nil && after == before
	outcome := inventory.Outcome{State: inventory.OutcomeDone, Freed: max(0, before.size-after.size)}
	if err != nil {
		outcome.Freed = 0
		err = fmt.Errorf("lo spazio liberato non è noto: %w", err)
	}
	if commandErr != nil {
		commandErr = fmt.Errorf("il comando %q non è riuscito: %w", item.CleanupCommand, commandErr)
	}
	if err = errors.Join(commandErr, err); err != nil {
		// Even a command that failed can have removed something.
		outcome.State, outcome.Reason = inventory.OutcomePartial, err.Error()
		if unchanged {
			outcome.State = inventory.OutcomeNotDone
		}
	}
	return outcome
}

func notDone(err error) inventory.Outcome {
	return inventory.Outcome{State: inventory.OutcomeNotDone, Reason: "Non è stato toccato nulla: " + err.Error()}
}

// usage tells what a folder holds.
type usage struct {
	size    int64 // The space that emptying it would free.
	entries int   // Everything inside, because a small file can take no space.
}

// occupied measures a folder, zero if it is gone.
func (c *Cleaner) occupied(path string) (usage, error) {
	var found usage
	c.reader.OnProgress = func(p folders.Progress) { found.entries += p.Files + 1 }
	defer func() { c.reader.OnProgress = nil }()
	// Cancelling must not stop the measure that says what a command did.
	m, err := c.reader.Measure(context.Background(), path)
	if errors.Is(err, fs.ErrNotExist) {
		return usage{}, nil // Some commands remove the folder too.
	}
	found.size = m.Exclusive
	return found, err
}

// official finds the program of the official command. The result is false if the
// cache has no command to run, if the program is missing, or if it does not
// confirm that it acts on the folder of the item.
func (c *Cleaner) official(ctx context.Context, item inventory.Item) (string, catalog.Cleanup, bool) {
	cleanup, ok := catalog.CleanupOf(item)
	if !ok {
		return "", cleanup, false
	}
	program := c.find(cleanup.Program)
	if program == "" {
		return "", cleanup, false
	}
	output, err := c.run(ctx, locateTimeout, program, cleanup.Locate)
	if err != nil {
		return "", cleanup, false
	}
	// A program can write a notice before the answer.
	lines := strings.Split(strings.TrimSpace(output), "\n")
	_, folder, found := strings.Cut(lines[len(lines)-1], cleanup.Label)
	if folder = strings.TrimSpace(folder); !found || !filepath.IsAbs(folder) {
		return "", cleanup, false
	}
	return program, cleanup, sameFolder(filepath.Join(folder, cleanup.Inside), item.Path)
}

func sameFolder(a, b string) bool {
	realA, errA := guard.RealPath(a)
	realB, errB := guard.RealPath(b)
	return errA == nil && errB == nil && strings.EqualFold(realA, realB)
}

// find returns the path of a program, or an empty text. It never looks in the
// current folder, on the network or inside a repository.
func (c *Cleaner) find(name string) string {
	for _, dir := range c.programs {
		if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
			continue
		}
		for _, extension := range []string{".exe", ".cmd"} {
			program := filepath.Join(dir, name+extension)
			if extension == ".cmd" && strings.Contains(program, "%") {
				continue // cmd.exe would replace it with a variable.
			}
			info, err := os.Stat(program)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			realPath, err := guard.RealPath(program)
			if err == nil && !inRepository(program) && !inRepository(realPath) {
				return program
			}
		}
	}
	return ""
}

// inRepository also answers true when it cannot tell.
func inRepository(path string) bool {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

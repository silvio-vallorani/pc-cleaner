// Package gitstate decides whether a git repository contains something that
// exists only on this PC. It only reads, never uses the network, and never lets
// the repository run a program. What it cannot verify is never reported clean.
package gitstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const unverifiable = "Stato non verificabile"

// Env must be in the environment of every git command: no network, not even to
// fetch the missing objects of a partial clone, and messages in English.
var Env = []string{
	"GIT_NO_LAZY_FETCH=1",
	"GIT_ALLOW_PROTOCOL=none",
	"GIT_TERMINAL_PROMPT=0",
	"LC_ALL=C",
}

// options come before the command. The configuration given here wins over the
// one of the repository.
var options = []string{
	"--no-optional-locks", "--no-replace-objects", "--no-pager",
	"-c", "core.fsmonitor=false", // It can name a program to run.
	"-c", "core.hooksPath=/dev/null",
	"-c", "core.untrackedCache=false",
	"-c", "core.longpaths=true",
	"-c", "core.safecrlf=false",
	"-c", "sparse.expectFilesOutsideOfPatterns=false",
}

// Inspector reads repositories. Use Local for those on this system.
type Inspector struct {
	// Command prepares git with these arguments and with Env.
	Command func(ctx context.Context, args ...string) *exec.Cmd
	// ReadDir lists a folder, given the path as git writes it. For a missing
	// folder the error must match fs.ErrNotExist.
	ReadDir func(path string) ([]fs.DirEntry, error)
}

// Local returns an Inspector that uses the git installed on this system.
func Local() (Inspector, error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return Inspector{}, err
	}
	// An inherited GIT_DIR, for example, would make git look elsewhere.
	env := slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(strings.ToUpper(v), "GIT_")
	})
	env = append(env, Env...)
	return Inspector{
		Command: func(ctx context.Context, args ...string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, git, args...)
			cmd.Env = env
			HideConsole(cmd)
			return cmd
		},
		ReadDir: os.ReadDir,
	}, nil
}

// Kind tells what a folder is for git.
type Kind int

const (
	Normal Kind = iota
	Bare
	LinkedWorktree
)

// State is what Inspect found.
type State struct {
	Kind Kind
	// BlockReasons is empty only for a clean repository.
	BlockReasons []string
	// Empty is true if there are no commits to compare and no remote.
	Empty bool
	// Ignored lists the files ignored by git, relative to the repository. A
	// folder ends with "/" and stands for everything inside it.
	Ignored []string
	// Submodules lists the submodules present, relative to the repository.
	// State already covers them.
	Submodules []string
}

// Inspect reads the state of the repository in dir, which is the folder that
// contains .git, or a bare repository. It returns an error only if ctx is
// cancelled.
func (g Inspector) Inspect(ctx context.Context, dir string) (State, error) {
	i := inspection{Inspector: g, ctx: ctx, seen: map[string]bool{}}
	i.repository(dir, "")
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	return i.state, nil
}

type inspection struct {
	Inspector
	ctx   context.Context
	state State
	seen  map[string]bool // Git folders already inspected.
}

// block adds a reason. sub is the path of the submodule, empty outside them.
func (i *inspection) block(reason, sub string) {
	if sub != "" {
		reason += " (sottomodulo " + sub + ")"
	}
	if !slices.Contains(i.state.BlockReasons, reason) {
		i.state.BlockReasons = append(i.state.BlockReasons, reason)
	}
}

func (i *inspection) unverified(err error, sub string) {
	text := err.Error()
	if strings.Contains(text, "dubious ownership") {
		text = "la cartella appartiene a un altro utente e git non la apre"
	}
	i.block(unverifiable+": "+text, sub)
}

// git runs a command. Anything on stderr is an error even when git succeeds:
// that is how it reports unreadable folders and damaged branches. The output is
// returned also with an error.
func (i *inspection) git(args ...string) (string, error) {
	cmd := i.Command(i.ctx, append(slices.Clone(options), args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	for line := range strings.Lines(stderr.String()) {
		// wsl.exe adds its own notices, which say nothing about the repository.
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "wsl: ") {
			return stdout.String(), errors.New(severity.ReplaceAllString(line, ""))
		}
	}
	return stdout.String(), err
}

var severity = regexp.MustCompile(`^(fatal|error|warning): `)

// negative reports whether git only answered "no", without any message.
func negative(err error) bool {
	exit, ok := err.(*exec.ExitError)
	return ok && exit.ExitCode() == 1
}

func (i *inspection) repository(dir, sub string) {
	in := []string{"-C", dir}
	out, err := i.git(append(in, "rev-parse", "--is-bare-repository", "--is-inside-work-tree",
		"--show-cdup", "--git-dir", "--git-common-dir", "--absolute-git-dir")...)
	if err != nil {
		i.unverified(err, sub)
		return
	}
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(out, "\r\n", "\n"), "\n"), "\n")
	if lines[0] == "true" && len(lines) > 1 {
		lines = slices.Insert(lines, 2, "") // A bare repository has no --show-cdup.
	}
	if len(lines) < 6 {
		i.unverified(errors.New("risposta di git non prevista"), sub)
		return
	}
	bare, inside, top, paths := lines[0] == "true", lines[1] == "true", lines[2], lines[3:]
	// A path can contain line breaks. The first two are normally short, and
	// otherwise all three are in the same folder, so they have as many.
	each := len(paths) / 3
	if paths[0] == ".git" && paths[1] == ".git" || paths[0] == "." && paths[1] == "." {
		each = 1
	} else if len(paths)%3 != 0 {
		i.unverified(errors.New("risposta di git non prevista"), sub)
		return
	}
	gitDir, commonDir := strings.Join(paths[:each], "\n"), strings.Join(paths[each:2*each], "\n")
	absolute := strings.Join(paths[2*each:], "\n")
	kind := Normal
	switch {
	case bare:
		kind = Bare
	case gitDir != commonDir:
		kind = LinkedWorktree
	}
	if sub == "" {
		i.state.Kind = kind
	}

	// Otherwise git found a repository in a parent folder, or dir is the git
	// folder of a working folder that is elsewhere.
	if bare && gitDir != "." || !bare && (!inside || top != "") {
		i.unverified(errors.New("la cartella non è un repository valido"), sub)
		return
	}
	i.seen[absolute] = true

	if config, ok := i.config(in, sub); ok {
		if !bare {
			i.files(dir, sub, config)
		}
		i.commits(in, sub, kind, config.hasRemote)
	}
	i.modules(path.Join(absolute, "modules"), sub, "")
}

// commits checks what is stored in the git folder: commits and stash.
func (i *inspection) commits(in []string, sub string, kind Kind, hasRemote bool) {
	git := func(args ...string) (string, error) { return i.git(append(slices.Clone(in), args...)...) }

	out, err := git("for-each-ref", "--format=%(refname)")
	if err != nil {
		i.unverified(err, sub)
	}
	refs := strings.Fields(out)

	// Before the first commit HEAD names a branch that does not exist yet: git
	// writes it as zeros. If it is damaged, for-each-ref has just said so.
	worktrees, err := git("worktree", "list", "--porcelain")
	if err != nil {
		i.unverified(err, sub)
	}
	var tips []string
	linked := -1 // The first one is the repository itself.
	for line := range strings.Lines(worktrees) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "worktree ") {
			linked++
		}
		if head, ok := strings.CutPrefix(line, "HEAD "); ok && strings.Trim(head, "0") != "" {
			tips = append(tips, head)
		}
	}
	if kind == LinkedWorktree {
		// The other working folders are not part of this one.
		head, err := git("rev-parse", "--quiet", "--verify", "HEAD")
		if err != nil && !negative(err) {
			i.unverified(err, sub)
		}
		tips = strings.Fields(head)
	} else if linked > 0 {
		i.block(fmt.Sprintf("Ha worktree collegati, che senza il repository non funzionano: %d", linked), sub)
	}

	local := len(tips) > 0 || slices.ContainsFunc(refs, func(ref string) bool {
		return strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/")
	})
	if sub == "" {
		i.state.Empty = !local && !hasRemote
	}
	if local {
		args := append([]string{"rev-list", "--count", "--branches", "--tags"}, tips...)
		if hasRemote {
			args = append(args, "--not", "--remotes")
		}
		count, err := git(append(args, "--")...)
		if err != nil {
			i.unverified(err, sub)
		} else if count = strings.TrimSpace(count); count != "0" {
			i.block("Contiene commit non inviati: "+count, sub)
		}
	}
	if slices.Contains(refs, "refs/stash") {
		i.block("Contiene stash", sub)
	}
}

// files checks the working folder, then its submodules.
func (i *inspection) files(dir, sub string, config repoConfig) {
	if !config.safe {
		return
	}
	in := append([]string{"-C", dir}, config.noFilters...)
	git := func(args ...string) (string, error) { return i.git(append(slices.Clone(in), args...)...) }

	// Submodules are inspected one by one below: here git would run inside them
	// with their own filters. "dirty" only compares their commit.
	out, err := git("status", "--porcelain=v2", "-z", "--untracked-files=normal",
		"--ignored=traditional", "--ignore-submodules=dirty", "--no-renames")
	if err != nil {
		i.unverified(err, sub)
	}
	var ignored bool
	for record := range strings.SplitSeq(out, "\x00") {
		if name, ok := strings.CutPrefix(record, "! "); ok {
			ignored = true
			i.state.Ignored = append(i.state.Ignored, inside(sub, name))
		} else if record != "" {
			i.block("Contiene modifiche", sub)
		}
	}
	if ignored {
		i.block("Contiene file ignorati", sub)
	}

	out, err = git("ls-files", "-v", "--stage", "-z")
	if err != nil {
		i.unverified(err, sub)
	}
	for record := range strings.SplitSeq(out, "\x00") {
		info, name, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		// git status says nothing about files marked assume-unchanged (lower
		// case) or skip-worktree (S), which a sparse checkout uses by itself.
		tag := info[:1]
		if tag != strings.ToUpper(tag) || tag == "S" && !config.sparse {
			i.block(unverifiable+": alcuni file sono esclusi dal controllo delle modifiche", sub)
		}
		if strings.HasPrefix(info[1:], " 160000 ") {
			i.submodule(path.Join(dir, name), inside(sub, name))
		}
	}
}

func (i *inspection) submodule(dir, sub string) {
	entries, err := i.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0:
		return // Not downloaded.
	case err != nil:
		i.unverified(err, sub)
	case !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == ".git" }):
		i.block("Contiene modifiche", sub) // The parent does not see these files.
	case slices.Contains(i.state.Submodules, sub): // An unmerged path is listed more times.
	default:
		i.state.Submodules = append(i.state.Submodules, sub)
		i.repository(dir, sub)
	}
}

// modules checks the git folders of submodules that are no longer in the
// working folder: they can still hold commits. A name can contain slashes.
func (i *inspection) modules(dir, sub, name string) {
	entries, err := i.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		i.unverified(err, sub)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		child, childName := path.Join(dir, entry.Name()), path.Join(name, entry.Name())
		if i.seen[child] {
			continue // Its own submodules were checked with it.
		}
		content, err := i.ReadDir(child)
		if err != nil {
			i.unverified(err, sub)
			continue
		}
		if slices.ContainsFunc(content, func(e fs.DirEntry) bool { return e.Name() == "HEAD" && !e.IsDir() }) {
			i.seen[child] = true
			label := inside(sub, childName)
			in := []string{"--git-dir=" + child}
			if config, ok := i.config(in, label); ok {
				i.commits(in, label, Normal, config.hasRemote)
			}
			i.modules(path.Join(child, "modules"), label, "")
			continue
		}
		i.modules(child, sub, childName)
	}
}

type repoConfig struct {
	safe      bool     // Every filter can be disabled.
	noFilters []string // Options that disable them.
	sparse    bool
	hasRemote bool
}

var filterKey = regexp.MustCompile(`(?s)^filter\.(.+)\.[^.]+$`)

// config reads what the checks need to know. A filter is a program that git
// runs to compare a file. It returns false if the configuration is unreadable.
func (i *inspection) config(in []string, sub string) (repoConfig, bool) {
	out, err := i.git(append(slices.Clone(in), "config", "--null", "--get-regexp",
		`^(filter\..+\.|remote\..*\.url$|core\.sparsecheckout$)`)...)
	if err != nil && !negative(err) {
		i.unverified(err, sub)
		return repoConfig{}, false
	}
	c := repoConfig{safe: true}
	done := map[string]bool{}
	for record := range strings.SplitSeq(out, "\x00") {
		key, value, _ := strings.Cut(record, "\n")
		switch {
		case key == "core.sparsecheckout":
			c.sparse = value == "true"
		case strings.HasPrefix(key, "remote."):
			c.hasRemote = true
		case strings.HasPrefix(key, "filter."):
			match := filterKey.FindStringSubmatch(key)
			if match == nil || strings.Contains(match[1], "=") {
				// The option -c cannot express this name.
				i.unverified(errors.New("un filtro non si può disattivare"), sub)
				c.safe = false
				continue
			}
			if name := match[1]; !done[name] {
				done[name] = true
				c.noFilters = append(c.noFilters, "-c", "filter."+name+".clean=", "-c", "filter."+name+".process=",
					"-c", "filter."+name+".required=false")
			}
		}
	}
	return c, true
}

// inside returns a path of the submodule sub, relative to the repository.
func inside(sub, name string) string {
	if sub == "" {
		return name
	}
	return sub + "/" + name
}

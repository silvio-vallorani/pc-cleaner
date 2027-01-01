// Package catalog lists the known folders, on Windows and in WSL, and holds the
// rule that decides which of them are proposals.
package catalog

import (
	"regexp"
	"slices"
	"strings"

	"pc-cleaner/internal/inventory"
)

// Entry describes a known folder, or several with the same purpose.
type Entry struct {
	Area inventory.Area
	// Paths use "/" and start with a root: "~" is the home folder, "local",
	// "roaming" and "locallow" are the folders in AppData. A part can be a
	// pattern for path.Match.
	Paths   []string
	Purpose string
	Kind    Kind
	// Command is the official cleanup command, only for caches. Add one only
	// after checking it in the documentation of the program.
	Command string
	// Cleanup runs Command. Without it the tool empties the folder by itself.
	Cleanup Cleanup
	// Program is what the data belongs to. Only Data uses it.
	Program Program
}

// Cleanup is an official command that the tool can run without a shell: it asks
// nothing, downloads nothing and removes only what is recreated.
type Cleanup struct {
	Program string // Name of the executable, without extension.
	Args    []string
	// Locate are the arguments that only print the folder where the command
	// acts, after Label. Joined with Inside it is the folder that gets cleaned.
	Locate []string
	Label  string
	Inside string
}

// CleanupOf returns how to run the official command of a cache. The command is
// the one in the catalog: the item, which can come from a file, only chooses it.
// The result is false if the tool must empty the folder by itself.
func CleanupOf(item inventory.Item) (Cleanup, bool) {
	for _, entry := range Entries() {
		if item.KnownCache && entry.Kind == Cache && entry.Purpose == item.Purpose && entry.Command == item.CleanupCommand {
			return entry.Cleanup, entry.Cleanup.Program != ""
		}
	}
	return Cleanup{}, false
}

// Kind tells when a known folder is a proposal.
type Kind int

const (
	// Data is a proposal only if its program is no longer installed.
	Data Kind = iota
	// Cache is always a proposal, because it is recreated.
	Cache
	// Temporary is always a proposal. It is not a cache: people and agents can
	// work in there, so a repository inside it must still block it.
	Temporary
)

// Program tells how to recognize an installed program. Without commands, names
// and extensions its state is unknown, and its data is never a proposal.
type Program struct {
	Name       string
	Commands   []string // Names of executables, without extension.
	Names      []string // Parts of the name registered in the system.
	Extensions []string // VS Code extensions, as "publisher.name" or "publisher.".
}

// Software is what was found installed, with any letter case.
type Software struct {
	Commands   []string
	Names      []string
	Extensions []string // Names of the extension folders, with their version.
	// Listed are the programs in the "App installate" page of Windows. Names has
	// them too, with many others that the page does not show.
	Listed []ListedProgram
	// Incomplete means that a source could not be read: not finding a program
	// then proves nothing.
	Incomplete bool
}

// ListedProgram is a Programma installato.
type ListedProgram struct {
	Name   string // As the page of Windows shows it.
	Folder string // Empty if the program does not declare it.
}

// State is the result of looking for a program.
type State int

const (
	Unknown State = iota
	Installed
	Absent
)

// State looks for a program. When in doubt it does not answer Absent, because
// that would turn the data of a program in use into a proposal.
func (s Software) State(p Program) State {
	for _, command := range p.Commands {
		if slices.ContainsFunc(s.Commands, func(c string) bool { return strings.EqualFold(c, command) }) {
			return Installed
		}
	}
	for _, name := range p.Names {
		if slices.ContainsFunc(s.Names, func(n string) bool {
			return strings.Contains(strings.ToLower(n), strings.ToLower(name))
		}) {
			return Installed
		}
	}
	for _, extension := range p.Extensions {
		if slices.ContainsFunc(s.Extensions, func(e string) bool {
			return strings.HasPrefix(strings.ToLower(e), strings.ToLower(extension))
		}) {
			return Installed
		}
	}
	if s.Incomplete || len(p.Commands)+len(p.Names)+len(p.Extensions) == 0 {
		return Unknown
	}
	return Absent
}

// ListedName returns the name of a program in the "App installate" page. It is
// empty if the page does not show the program, or if more than one could be it:
// the person must not be sent to remove another program. Unlike State it wants
// whole words, or Rust would be found in RustDesk.
func (s Software) ListedName(p Program) string {
	if len(p.Names) == 0 {
		return ""
	}
	for _, name := range append([]string{p.Name}, p.Names...) {
		word := regexp.MustCompile(`(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(name) + `($|[^\pL\pN])`)
		var found []string
		for _, listed := range s.Listed {
			if strings.EqualFold(listed.Name, name) {
				return listed.Name
			}
			if word.MatchString(listed.Name) && !slices.Contains(found, listed.Name) {
				found = append(found, listed.Name)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
		if len(found) > 1 {
			return ""
		}
	}
	return ""
}

// Item returns the item for the entry, without path and measures.
func (e Entry) Item(s Software) inventory.Item {
	item := inventory.Item{Area: e.Area, Purpose: e.Purpose}
	switch e.Kind {
	case Cache:
		item.Reason = "È una cache: si ricrea da sola quando serve."
		item.KnownCache = true
		item.CleanupCommand = e.Command
	case Temporary:
		item.Reason = "Sono file temporanei: servono solo ai programmi aperti."
		item.KeepFolder = true
	case Data:
		if s.State(e.Program) == Absent {
			item.Reason = e.Program.Name + " non risulta più installato."
		} else {
			item.ProgramName = s.ListedName(e.Program)
		}
	}
	return item
}

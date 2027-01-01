// Package inventory holds the types shared by analyses, storage and interface.
// The terms (Voce, Proposta, Proposta bloccata) are defined in GLOSSARY.md.
package inventory

import (
	"encoding/json"
	"time"
)

// Area groups the items in the interface.
type Area string

const (
	AreaAppData      Area = "appdata"
	AreaAgents       Area = "agents"
	AreaPython       Area = "python"
	AreaRepositories Area = "repositories"
	AreaWSL          Area = "wsl"
)

// ReadState tells how much of an item could be read.
type ReadState string

const (
	ReadComplete   ReadState = "complete"
	ReadPartial    ReadState = "partial" // Size covers only what was read.
	ReadUnreadable ReadState = "unreadable"
)

// Item is a Voce: one row of the inventory.
type Item struct {
	Area Area `json:"area"`
	// Distribution is the WSL distribution that contains Path, empty on Windows.
	Distribution string    `json:"distribution"`
	Path         string    `json:"path"`
	Size         int64     `json:"size"`    // Bytes really occupied on disk.
	Purpose      string    `json:"purpose"` // Empty means unknown purpose.
	ModifiedAt   time.Time `json:"modifiedAt"`
	// Reason says why the item could be deleted. Empty means it is not a proposal.
	Reason string `json:"reason"`
	// KnownCache marks a cache that its program recreates by itself.
	KnownCache     bool          `json:"knownCache"`
	BlockReasons   []string      `json:"blockReasons"`
	CleanupCommand string        `json:"cleanupCommand"`
	IgnoredFiles   []IgnoredFile `json:"ignoredFiles"`
	ReadState      ReadState     `json:"readState"`
	// SharedSize is true when part of Size belongs to files that also have a
	// name outside the item, so deleting the item would not free all of it.
	SharedSize bool `json:"sharedSize"`
	// KeepFolder marks a folder that is emptied but never removed, because
	// Windows or the programs expect it. Emptying it is still a deletion.
	KeepFolder bool `json:"keepFolder"`
	// ProgramName is the name, in the "App installate" page of Windows, of the
	// Programma installato that the item belongs to. Empty if there is none.
	ProgramName string `json:"programName"`
}

// MarshalJSON adds the action, so the interface does not repeat its rule. What
// a saved scan says about the action is never read back.
func (i Item) MarshalJSON() ([]byte, error) {
	type fields Item
	return json.Marshal(struct {
		fields
		Action Action `json:"action"`
	}{fields(i), i.Action()})
}

// IgnoredFile is a file, or a whole folder, ignored by git in a repository.
type IgnoredFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// IsProposal reports whether the item is a Proposta. An item with an unknown
// purpose never is, even if an analysis gives it a reason by mistake.
func (i Item) IsProposal() bool { return i.Reason != "" && i.Purpose != "" }

// IsBlocked reports whether something prevents the selection of the item.
func (i Item) IsBlocked() bool { return len(i.BlockReasons) > 0 }

// IsSelectable reports whether the person can select the item.
func (i Item) IsSelectable() bool { return i.IsProposal() && !i.IsBlocked() }

// CurrentFormat is the Format of the scans made now. Increase it when the
// actions need data that older saved scans do not have.
const CurrentFormat = 2

// Scan is a Scansione: the result of one complete analysis.
type Scan struct {
	// Format is zero in the scans saved before the actions existed.
	Format int `json:"format"`
	// Links holds the links that lead into a Proposta from outside it, and those
	// they pass through: see package links.
	Links        []Link        `json:"links"`
	Date         time.Time     `json:"date"`
	Items        []Item        `json:"items"`
	Warnings     []string      `json:"warnings"`
	VirtualDisks []VirtualDisk `json:"virtualDisks"`
}

// CanAct reports whether the scan has all the data that the actions need. If
// not, it can be shown, but only a new scan allows an action.
func (s Scan) CanAct() bool { return s.Format == CurrentFormat }

// MarshalJSON adds the result of CanAct for the interface.
func (s Scan) MarshalJSON() ([]byte, error) {
	type fields Scan
	return json.Marshal(struct {
		fields
		CanAct bool `json:"canAct"`
	}{fields(s), s.CanAct()})
}

// Link is a symbolic link or a junction.
type Link struct {
	Distribution string `json:"distribution"` // The one that contains Path, empty on Windows.
	Path         string `json:"path"`
	Target       string `json:"target"` // As it is written in the link, also relative or missing.
}

// VirtualDisk is the disk file of a WSL distribution. Its size already includes
// the folders of the distribution, so never add the two together.
type VirtualDisk struct {
	Distribution string `json:"distribution"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
}

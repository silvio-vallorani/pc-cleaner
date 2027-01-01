// Package inventory holds the types shared by analyses, storage and interface.
// The terms (Voce, Proposta, Proposta bloccata) are defined in GLOSSARY.md.
package inventory

import "time"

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

// Scan is a Scansione: the result of one complete analysis.
type Scan struct {
	Date         time.Time     `json:"date"`
	Items        []Item        `json:"items"`
	Warnings     []string      `json:"warnings"`
	VirtualDisks []VirtualDisk `json:"virtualDisks"`
}

// VirtualDisk is the disk file of a WSL distribution. Its size already includes
// the folders of the distribution, so never add the two together.
type VirtualDisk struct {
	Distribution string `json:"distribution"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
}

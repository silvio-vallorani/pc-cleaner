package inventory

import "time"

// Action is what the tool can do with an item. Disinstallare is not one of
// them: the tool only opens the page of Windows.
type Action string

const (
	ActionNone   Action = ""
	ActionClean  Action = "clean"  // Pulire.
	ActionDelete Action = "delete" // Eliminare.
)

// Action is the only place with the rule of docs/azioni.md.
func (i Item) Action() Action {
	switch {
	case !i.IsSelectable():
		return ActionNone
	case i.KnownCache:
		return ActionClean
	default:
		return ActionDelete
	}
}

// Confirmation is one step that the person must take before an action.
type Confirmation string

const (
	ConfirmSelection Confirmation = "selection"
	ConfirmSummary   Confirmation = "summary"  // A window that lists what will be cleaned.
	ConfirmContents  Confirmation = "contents" // A window with contents and warnings.
	ConfirmName      Confirmation = "name"     // The name of the folder, written by hand.
)

// Confirmations returns the steps in order. inSensitiveArea means that the real
// path of the item is in the Area delicata: see guard.InSensitiveArea.
func (a Action) Confirmations(inSensitiveArea bool) []Confirmation {
	switch {
	case a == ActionClean:
		return []Confirmation{ConfirmSelection, ConfirmSummary}
	case a == ActionDelete && inSensitiveArea:
		return []Confirmation{ConfirmSelection, ConfirmContents, ConfirmName}
	case a == ActionDelete:
		return []Confirmation{ConfirmSelection, ConfirmContents}
	}
	return nil
}

// ItemID identifies an item of a scan. It is all that the interface sends to
// choose one: action, size and rules always come from the backend.
type ItemID struct {
	Area         Area   `json:"area"`
	Distribution string `json:"distribution"`
	Path         string `json:"path"`
}

// ID returns the identifier of the item.
func (i Item) ID() ItemID { return ItemID{i.Area, i.Distribution, i.Path} }

// Plan is what will happen if the person confirms. Nothing has changed yet.
type Plan struct {
	Code      string     `json:"code"` // Needed to execute the plan, valid once.
	ExpiresAt time.Time  `json:"expiresAt"`
	Items     []PlanItem `json:"items"`
	Refused   []Refusal  `json:"refused"`
}

// PlanItem is an item that passed the checks.
type PlanItem struct {
	ItemID
	Action     Action `json:"action"`
	Purpose    string `json:"purpose"`
	Size       int64  `json:"size"`
	SharedSize bool   `json:"sharedSize"`
	KeepFolder bool   `json:"keepFolder"`
	// Command is the official command that will run, empty if the tool empties
	// the folder itself.
	Command  string    `json:"command"`
	Contents []Content `json:"contents"` // The main folders and files, biggest first.
	Inner    []Content `json:"inner"`    // The other items inside this one.
	Warnings []string  `json:"warnings"`
	Skip     []string  `json:"skip"` // Paths inside the item that stay untouched.

	Confirmations []Confirmation `json:"confirmations"`
	// RequiredName is what the person must write for ConfirmName, else empty.
	RequiredName string `json:"requiredName"`
}

// WrittenName is what the person wrote to confirm an item with ConfirmName.
type WrittenName struct {
	ItemID
	Name string `json:"name"`
}

// Content is a file or a folder inside an item.
type Content struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// Refusal is a chosen item on which the tool does not act.
type Refusal struct {
	ItemID
	Reason string `json:"reason"`
}

// OutcomeState tells how an action on one item ended.
type OutcomeState string

const (
	OutcomeDone    OutcomeState = "done"
	OutcomePartial OutcomeState = "partial"
	OutcomeNotDone OutcomeState = "notDone" // Nothing was touched.
)

// Outcome is the Esito of the action on one item.
type Outcome struct {
	ItemID
	Action Action       `json:"action"`
	State  OutcomeState `json:"state"`
	Freed  int64        `json:"freed"`  // Bytes really freed, measured.
	Reason string       `json:"reason"` // Empty only when State is OutcomeDone.
}

// Result is the outcome of a whole plan.
type Result struct {
	Outcomes []Outcome `json:"outcomes"`
	Freed    int64     `json:"freed"`
	Warnings []string  `json:"warnings"`
}

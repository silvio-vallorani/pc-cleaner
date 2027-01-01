// Package plan decides, on the state of now, what the tool may clean or delete.
// A saved scan can be days old, so every item is checked again when the plan is
// prepared and once more right before acting on it. Nothing acts without a plan.
package plan

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/links"
)

// validity is how long the person has to confirm a plan.
const validity = 10 * time.Minute

// Engine acts on the items. On Windows cleaner.Cleaner and deleter.Engine
// together are one.
type Engine interface {
	// Command returns the official command that Clean would run, or nothing.
	Command(ctx context.Context, item inventory.Item) string
	Clean(ctx context.Context, item inventory.Item, skip []string) inventory.Outcome
	Empty(ctx context.Context, path string, skip []string) inventory.Outcome
	Delete(ctx context.Context, path string, skip []string) inventory.Outcome
}

// System is Windows, or one WSL distribution.
type System interface {
	Engine
	// Recheck reads an item again, without counting what is in skip. The error
	// says why the tool must not act on it.
	Recheck(ctx context.Context, item inventory.Item, skip []string) (Checked, error)
}

// Checked is an item as it is now.
type Checked struct {
	// Item follows the rules of now: nothing in it comes from the saved scan,
	// except what identifies it.
	Item      inventory.Item
	Sensitive bool // In the Area delicata.
	Contents  []inventory.Content
	Warnings  []string
	Skip      []string // Paths inside the item that must stay.
}

// Planner prepares and executes the plans.
type Planner struct {
	// Scan returns the last scan, or nil if there is none.
	Scan func() (*inventory.Scan, error)
	// System returns the one of a distribution, or Windows if it is empty.
	System func(distribution string) (System, error)

	now func() time.Time // Replaced in tests.

	mu      sync.Mutex // Protects current.
	current *prepared
}

type prepared struct {
	plan     inventory.Plan
	scanDate time.Time
	items    []accepted // In the order of plan.Items.
}

// accepted is an item that passed the checks.
type accepted struct {
	item    inventory.Item // As it is in the scan.
	checked Checked
	system  System
	skip    []string // Chosen items inside this one: they are counted on their own.
}

// Report says how many items are finished, and what is going on.
type Report func(step, steps int, message string)

func (p *Planner) time() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// Prepare checks the chosen items and returns what would happen to them. It
// changes nothing. It replaces the previous plan, also when it fails.
func (p *Planner) Prepare(ctx context.Context, ids []inventory.ItemID, report Report) (*inventory.Plan, error) {
	p.take("")
	scan, err := p.lastScan()
	if err != nil {
		return nil, err
	}

	next := prepared{scanDate: scan.Date}
	refuse := func(id inventory.ItemID, reason string) {
		next.plan.Refused = append(next.plan.Refused, inventory.Refusal{ItemID: id, Reason: reason})
	}
	var chosen []inventory.Item
	met := map[inventory.ItemID]bool{}
	for _, id := range ids {
		if met[id] {
			continue
		}
		met[id] = true
		n := slices.IndexFunc(scan.Items, func(item inventory.Item) bool { return item.ID() == id })
		switch {
		case n < 0:
			refuse(id, "Non è nell'ultima scansione.")
		case scan.Items[n].IsProposal() && scan.Items[n].IsBlocked():
			refuse(id, "È bloccata: "+strings.Join(scan.Items[n].BlockReasons, "; ")+".")
		case scan.Items[n].Action() == inventory.ActionNone:
			refuse(id, "Non è una proposta.")
		default:
			chosen = append(chosen, scan.Items[n])
		}
	}
	// The inner items come first, so the outer ones can leave them out of their size.
	slices.SortStableFunc(chosen, func(a, b inventory.Item) int { return cmp.Compare(len(b.Path), len(a.Path)) })

	for n, item := range chosen {
		report(n, len(chosen), "Controllo di "+item.Path)
		a := accepted{item: item}
		for _, other := range next.items {
			if links.Contains(item, other.item) {
				a.skip = append(a.skip, other.item.Path)
			}
		}
		a.system, err = p.System(item.Distribution)
		if err == nil {
			a.checked, err = check(ctx, a, scan)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			refuse(item.ID(), sentence(err))
			continue
		}
		next.items = append(next.items, a)
		next.plan.Items = append(next.plan.Items, describe(ctx, a, scan))
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	next.plan.Code = rand.Text()
	next.plan.ExpiresAt = p.time().Add(validity)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current = &next
	plan := next.plan
	return &plan, nil
}

func (p *Planner) lastScan() (*inventory.Scan, error) {
	scan, err := p.Scan()
	if err != nil {
		return nil, err
	}
	if scan == nil || !scan.CanAct() {
		return nil, errors.New("per pulire o eliminare serve una nuova scansione")
	}
	return scan, nil
}

// check applies to one item the rules that need the scan, and those of its system.
func check(ctx context.Context, a accepted, scan *inventory.Scan) (Checked, error) {
	skip := slices.Clone(a.skip)
	var keep []string
	for _, other := range scan.Items {
		if !links.Contains(a.item, other) {
			continue
		}
		if !other.IsSelectable() {
			return Checked{}, fmt.Errorf("contiene una Voce che non si può selezionare: %s", other.Path)
		}
		// Cleaning a cache never deletes a Proposta that is inside it.
		if a.item.Action() == inventory.ActionClean && !other.KnownCache {
			keep = append(keep, other.Path)
		}
	}
	checked, err := a.system.Recheck(ctx, a.item, append(skip, keep...))
	if err != nil {
		return Checked{}, err
	}
	checked.Skip = append(slices.Clone(checked.Skip), keep...)
	now := []inventory.Item{checked.Item}
	links.Block(now, scan.Links)
	if now[0].IsBlocked() {
		return Checked{}, fmt.Errorf("è bloccata: %s", strings.Join(now[0].BlockReasons, "; "))
	}
	if now[0].ID() != a.item.ID() || now[0].Action() != a.item.Action() || now[0].KeepFolder != a.item.KeepFolder {
		return Checked{}, errors.New("non è più una proposta come nella scansione: il programma può essere stato reinstallato, oppure non si può verificare")
	}
	if now[0].Action() == inventory.ActionDelete && now[0].ReadState != inventory.ReadComplete {
		return Checked{}, errors.New("non si può leggere per intero, quindi non se ne può mostrare il contenuto")
	}
	if len(checked.Skip) > 0 && now[0].Action() == inventory.ActionDelete && !now[0].KeepFolder {
		return Checked{}, fmt.Errorf("contiene qualcosa che non va toccato: %s", checked.Skip[0])
	}
	return checked, nil
}

func describe(ctx context.Context, a accepted, scan *inventory.Scan) inventory.PlanItem {
	item := a.checked.Item
	out := inventory.PlanItem{
		ItemID: item.ID(), Action: item.Action(), Purpose: item.Purpose,
		Size: item.Size, SharedSize: item.SharedSize, KeepFolder: item.KeepFolder,
		Contents: a.checked.Contents, Warnings: a.checked.Warnings, Skip: a.checked.Skip,
		Confirmations: item.Action().Confirmations(a.checked.Sensitive),
	}
	for _, other := range scan.Items {
		if links.Contains(item, other) && !slices.Contains(out.Skip, other.Path) {
			out.Inner = append(out.Inner, inventory.Content{Path: other.Path, Size: other.Size})
		}
	}
	// With something to leave untouched the engine never runs a command.
	if item.Action() == inventory.ActionClean && len(out.Skip) == 0 {
		out.Command = a.system.Command(ctx, item)
	}
	if slices.Contains(out.Confirmations, inventory.ConfirmName) {
		out.RequiredName = baseName(item)
	}
	return out
}

func baseName(item inventory.Item) string {
	if item.Distribution == "" {
		return path.Base(strings.ReplaceAll(item.Path, `\`, "/"))
	}
	return path.Base(item.Path)
}

// take returns the prepared plan with this code and forgets it: a code is valid
// once. An empty code only forgets.
func (p *Planner) take(code string) *prepared {
	p.mu.Lock()
	defer p.mu.Unlock()
	taken := p.current
	if code == "" {
		p.current = nil
		return nil
	}
	if taken == nil || taken.plan.Code != code {
		return nil
	}
	p.current = nil
	return taken
}

// Execute acts on the items of a plan. names holds what the person wrote for the
// items that require their name. It returns an error only if it touched nothing:
// every problem with one item is in its outcome, and does not stop the others.
// Cancelling ctx stops before the next item.
func (p *Planner) Execute(ctx context.Context, code string, names []inventory.WrittenName, report Report) (inventory.Result, error) {
	taken := p.take(code)
	if taken == nil {
		return inventory.Result{}, errors.New("la conferma non è valida o è già stata usata: ripeti la scelta")
	}
	if !p.time().Before(taken.plan.ExpiresAt) {
		return inventory.Result{}, errors.New("la conferma è scaduta: ripeti la scelta")
	}
	for _, item := range taken.plan.Items {
		if item.RequiredName != "" && !slices.Contains(names, inventory.WrittenName{ItemID: item.ItemID, Name: item.RequiredName}) {
			return inventory.Result{}, fmt.Errorf("il nome scritto per %s manca o non è esatto: ripeti la scelta", item.Path)
		}
	}
	scan, err := p.lastScan()
	if err != nil {
		return inventory.Result{}, err
	}
	if !scan.Date.Equal(taken.scanDate) {
		return inventory.Result{}, errors.New("nel frattempo la scansione è cambiata: ripeti la scelta")
	}

	var result inventory.Result
	for n, a := range taken.items {
		report(n, len(taken.items), a.item.Path)
		outcome := act(ctx, a, scan)
		outcome.ItemID, outcome.Action = a.item.ID(), a.item.Action()
		result.Outcomes = append(result.Outcomes, outcome)
		result.Freed += outcome.Freed
	}
	return result, nil
}

// act checks an item for the last time and acts on it.
func act(ctx context.Context, a accepted, scan *inventory.Scan) inventory.Outcome {
	notDone := func(reason string) inventory.Outcome {
		return inventory.Outcome{State: inventory.OutcomeNotDone, Reason: reason}
	}
	const cancelled = "Annullata prima di iniziare."
	if ctx.Err() != nil {
		return notDone(cancelled)
	}
	now, err := check(ctx, a, scan)
	if ctx.Err() != nil {
		return notDone(cancelled)
	}
	if err != nil {
		return notDone(sentence(err))
	}
	before, item := a.checked.Item, now.Item
	if now.Sensitive != a.checked.Sensitive {
		return notDone("Non è più sullo stesso disco: ripeti la scelta.")
	}
	switch {
	case item.Action() == inventory.ActionClean:
		return a.system.Clean(ctx, item, now.Skip)
	case item.KeepFolder: // The programs write in it all the time.
		return a.system.Empty(ctx, item.Path, now.Skip)
	case item.Size != before.Size || !item.ModifiedAt.Equal(before.ModifiedAt):
		return notDone("Il contenuto è cambiato dopo il controllo: ripeti la scelta.")
	default:
		return a.system.Delete(ctx, item.Path, now.Skip)
	}
}

// sentence turns an error into a text for the person.
func sentence(err error) string {
	text := []rune(err.Error())
	return strings.ToUpper(string(text[:1])) + strings.TrimSuffix(string(text[1:]), ".") + "."
}

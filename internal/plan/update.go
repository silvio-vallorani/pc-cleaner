package plan

import (
	"slices"

	"pc-cleaner/internal/inventory"
	"pc-cleaner/internal/links"
)

// Update returns the scan as it is after the actions, without scanning again:
// the deleted items are gone and the sizes are smaller. The date, the reasons of
// the blocks and everything that the actions did not touch stay the same.
func Update(scan inventory.Scan, outcomes []inventory.Outcome) inventory.Scan {
	scan.Items = slices.Clone(scan.Items)
	for _, outcome := range outcomes {
		n := slices.IndexFunc(scan.Items, func(item inventory.Item) bool { return item.ID() == outcome.ItemID })
		if n < 0 || outcome.State == inventory.OutcomeNotDone {
			continue
		}
		acted := scan.Items[n]
		left := max(0, acted.Size-outcome.Freed)
		deleted := outcome.Action == inventory.ActionDelete && outcome.State == inventory.OutcomeDone
		scan.Items = slices.DeleteFunc(scan.Items, func(item inventory.Item) bool {
			if item.ID() == acted.ID() {
				return deleted && !acted.KeepFolder
			}
			return deleted && links.Contains(acted, item)
		})
		for n := range scan.Items {
			item := &scan.Items[n]
			switch {
			case item.ID() == acted.ID():
				item.Size = left
			case links.Contains(*item, acted):
				item.Size = max(0, item.Size-outcome.Freed)
			case links.Contains(acted, *item) && (outcome.Action == inventory.ActionDelete || item.KnownCache):
				// What is left of it is not known, but it cannot be more than
				// its folder. Cleaning leaves the other proposals untouched.
				item.Size = min(item.Size, left)
			}
		}
	}
	return scan
}

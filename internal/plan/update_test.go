package plan

import (
	"maps"
	"testing"
	"time"

	"pc-cleaner/internal/inventory"
)

func TestUpdate(t *testing.T) {
	cache := func(i *inventory.Item) { i.KnownCache = true }
	blocked := func(i *inventory.Item) { i.BlockReasons = []string{"Contiene modifiche"} }
	scan := inventory.Scan{Format: inventory.CurrentFormat, Date: time.Now(), Warnings: []string{"w"}}
	for _, item := range []struct {
		path   string
		size   int64
		change func(*inventory.Item)
	}{
		{`C:\u`, 1000, blocked},
		{`C:\u\a`, 300, nil},
		{`C:\u\a\cache`, 100, cache},
		{`C:\u\ab`, 50, nil},
		{`C:\u\temp`, 200, func(i *inventory.Item) { i.KeepFolder = true }},
		{`C:\u\temp\inner`, 150, nil},
		{`C:\u\cache`, 80, cache},
		{`C:\u\cache\proposal`, 30, nil},
		{`C:\u\cache\cache`, 40, cache},
	} {
		next := testItem(item.path, item.change)
		next.Size = item.size
		scan.Items = append(scan.Items, next)
	}
	inWSL := testItem(`C:\u\a`, nil)
	inWSL.Distribution, inWSL.Size = "Prova", 7
	scan.Items = append(scan.Items, inWSL)

	const done, partial, notDone = inventory.OutcomeDone, inventory.OutcomePartial, inventory.OutcomeNotDone
	for name, tt := range map[string]struct {
		path  string
		state inventory.OutcomeState
		freed int64
		want  map[string]int64 // The sizes that change, -1 for what is gone.
	}{
		"deleted":             {`C:\u\a`, done, 300, map[string]int64{`C:\u`: 700, `C:\u\a`: -1, `C:\u\a\cache`: -1}},
		"deletion partial":    {`C:\u\a`, partial, 250, map[string]int64{`C:\u`: 750, `C:\u\a`: 50, `C:\u\a\cache`: 50}},
		"not done":            {`C:\u\a`, notDone, 0, nil},
		"emptied":             {`C:\u\temp`, done, 190, map[string]int64{`C:\u`: 810, `C:\u\temp`: 10, `C:\u\temp\inner`: -1}},
		"cleaned":             {`C:\u\cache`, done, 50, map[string]int64{`C:\u`: 950, `C:\u\cache`: 30, `C:\u\cache\cache`: 30}},
		"grown after scan":    {`C:\u\cache`, done, 5000, map[string]int64{`C:\u`: 0, `C:\u\cache`: 0, `C:\u\cache\cache`: 0}},
		"inner cache cleaned": {`C:\u\a\cache`, done, 100, map[string]int64{`C:\u`: 900, `C:\u\a`: 200, `C:\u\a\cache`: 0}},
		"not in the scan":     {`C:\x`, done, 10, nil},
	} {
		t.Run(name, func(t *testing.T) {
			sizes := func(items []inventory.Item) map[string]int64 {
				found := map[string]int64{}
				for _, item := range items {
					found[item.Distribution+item.Path] = item.Size
				}
				return found
			}
			want := sizes(scan.Items)
			outcome := inventory.Outcome{ItemID: testItem(tt.path, nil).ID(), State: tt.state, Freed: tt.freed, Action: inventory.ActionDelete}
			for _, item := range scan.Items {
				if item.ID() == outcome.ItemID {
					outcome.Action = item.Action()
				}
			}
			for path, size := range tt.want {
				if want[path] = size; size < 0 {
					delete(want, path)
				}
			}
			before := sizes(scan.Items)
			got := Update(scan, []inventory.Outcome{outcome})
			if !maps.Equal(sizes(got.Items), want) {
				t.Errorf("sizes %v\nwant  %v", sizes(got.Items), want)
			}
			if !got.Date.Equal(scan.Date) || !got.CanAct() || len(got.Warnings) != 1 || !maps.Equal(sizes(scan.Items), before) {
				t.Error("something else changed")
			}
		})
	}
}

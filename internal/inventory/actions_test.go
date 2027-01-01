package inventory

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAction(t *testing.T) {
	cache := Item{Purpose: "cache", Reason: "si ricrea", KnownCache: true}
	repository := Item{Area: AreaRepositories, Purpose: "repository", Reason: "già sul remoto"}
	blocked := func(item Item) Item {
		item.BlockReasons = []string{"motivo"}
		return item
	}
	onD := repository
	onD.Path = `D:\prova`

	clean := []Confirmation{ConfirmSelection, ConfirmSummary}
	twice := []Confirmation{ConfirmSelection, ConfirmContents}
	three := []Confirmation{ConfirmSelection, ConfirmContents, ConfirmName}
	for _, tt := range []struct {
		name      string
		item      Item
		sensitive bool
		action    Action
		confirm   []Confirmation
	}{
		{"cache", cache, false, ActionClean, clean},
		{"cache on D", cache, true, ActionClean, clean},
		{"blocked cache", blocked(cache), false, ActionNone, nil},
		{"residue", Item{Purpose: "residuo", Reason: "assente"}, false, ActionDelete, twice},
		{"Temp", Item{Purpose: "temporanei", Reason: "temporanei", KeepFolder: true}, false, ActionDelete, twice},
		{"clean repository", repository, false, ActionDelete, twice},
		{"blocked repository", blocked(repository), false, ActionNone, nil},
		{"blocked repository on D", blocked(onD), true, ActionNone, nil},
		{"repository on D", onD, true, ActionDelete, three},
		{"unknown purpose", Item{Reason: "grande"}, false, ActionNone, nil},
		{"unknown purpose marked as cache", Item{Reason: "grande", KnownCache: true}, false, ActionNone, nil},
		{"no reason", Item{Purpose: "programma"}, false, ActionNone, nil},
		{"no reason marked as cache", Item{Purpose: "programma", KnownCache: true}, false, ActionNone, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			action := tt.item.Action()
			if got := action.Confirmations(tt.sensitive); action != tt.action || !reflect.DeepEqual(got, tt.confirm) {
				t.Errorf("action %q with %q, want %q with %q", action, got, tt.action, tt.confirm)
			}
			data, err := json.Marshal(tt.item)
			var inJSON struct{ Action *Action }
			if err != nil || json.Unmarshal(data, &inJSON) != nil || inJSON.Action == nil || *inJSON.Action != tt.action {
				t.Errorf("action in the JSON: %s, %v", data, err)
			}
		})
	}
}

// A saved scan is a file that anybody can change: its action does not count.
func TestActionInJSONIsNotReadBack(t *testing.T) {
	var item Item
	if err := json.Unmarshal([]byte(`{"path":"x","purpose":"repository","reason":"r","blockReasons":["modifiche"],"action":"delete"}`), &item); err != nil {
		t.Fatal(err)
	}
	if item.Action() != ActionNone {
		t.Errorf("a blocked item has the action %q", item.Action())
	}
}

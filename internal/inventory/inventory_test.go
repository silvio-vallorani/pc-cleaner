package inventory

import "testing"

func TestIsSelectable(t *testing.T) {
	tests := []struct {
		name string
		item Item
		want bool
	}{
		{"proposal", Item{Purpose: "cache", Reason: "si ricrea"}, true},
		{"proposal blocked by one reason", Item{Purpose: "repository", Reason: "già sul remoto", BlockReasons: []string{"modifiche"}}, false},
		{"proposal blocked by more reasons", Item{Purpose: "repository", Reason: "già sul remoto", BlockReasons: []string{"modifiche", "stash"}}, false},
		{"known purpose without reason", Item{Purpose: "installazione Python"}, false},
		{"unknown purpose", Item{}, false},
		{"unknown purpose with a reason by mistake", Item{Reason: "grande"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.item.IsSelectable(); got != tt.want {
				t.Errorf("IsSelectable() = %v, want %v", got, tt.want)
			}
		})
	}
}

package gitstate

import "pc-cleaner/internal/inventory"

// Item describes the repository as a proposal, blocked unless it is clean. The
// caller adds the path, the sizes and the ignored files.
func (s State) Item() inventory.Item {
	item := inventory.Item{
		Area:         inventory.AreaRepositories,
		Purpose:      "Repository git",
		Reason:       "Il contenuto risulta già sul server remoto, secondo i dati locali di git. La rete non è stata controllata.",
		BlockReasons: s.BlockReasons,
	}
	switch s.Kind {
	case Bare:
		item.Purpose = "Repository git senza cartella di lavoro (bare)"
	case LinkedWorktree:
		item.Purpose = "Worktree collegato a un altro repository git"
	}
	switch {
	case len(s.BlockReasons) > 0:
		item.Reason = "Si potrebbe eliminare se tutto il contenuto fosse già sul server remoto. Il controllo usa solo i dati locali di git."
	case s.Empty:
		item.Reason = "Il repository è vuoto: non contiene commit né file."
	}
	return item
}

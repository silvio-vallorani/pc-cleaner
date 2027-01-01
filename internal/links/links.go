// Package links tells which items somebody else uses through a symbolic link or
// a junction. It works only on the links that the analyses met: it reads nothing.
package links

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"pc-cleaner/internal/inventory"
)

// Block adds a reason to each Proposta that a link outside it leads into, except
// the known caches, which their program recreates. It returns the links that
// lead into one, and those they pass through: with them alone Block gives the
// same answer.
func Block(items []inventory.Item, found []inventory.Link) []inventory.Link {
	r := resolver{}
	for _, link := range found {
		// The folder of a link was reached without following links, so its path
		// is already the real one.
		r[placeOf(link.Distribution, link.Path)] = link
	}
	proposals := map[place][]int{}
	behind := map[int][]place{} // The links in the path of each item.
	for n, item := range items {
		if !item.IsProposal() || item.KnownCache {
			continue
		}
		if at, passed, ok := r.resolve(item.Distribution, item.Path); ok {
			behind[n] = passed
			proposals[at] = append(proposals[at], n)
		}
	}

	users := map[int][]string{}
	needed := map[place]inventory.Link{}
	for from, link := range r {
		target, passed, ok := r.resolve(link.Distribution, link.Path)
		if !ok {
			continue // A loop leads nowhere.
		}
		for at := target; ; at = at.parent() {
			for _, n := range proposals[at] {
				if from.inside(at) {
					continue
				}
				users[n] = append(users[n], describe(link))
				for _, p := range slices.Concat(passed, behind[n]) {
					needed[p] = r[p]
				}
			}
			if at == at.parent() {
				break
			}
		}
	}
	for n, paths := range users {
		slices.Sort(paths)
		reason := "È usata tramite un collegamento da " + paths[0]
		if more := len(paths) - 1; more > 0 {
			reason += fmt.Sprintf(" (altri collegamenti: %d)", more)
		}
		items[n].BlockReasons = append(slices.Clone(items[n].BlockReasons), reason)
	}
	return slices.SortedFunc(maps.Values(needed), func(a, b inventory.Link) int {
		return strings.Compare(describe(a), describe(b))
	})
}

// Contains reports whether inner is a folder below outer, by their paths alone.
func Contains(outer, inner inventory.Item) bool {
	return placeOf(inner.Distribution, inner.Path).inside(placeOf(outer.Distribution, outer.Path))
}

func describe(link inventory.Link) string {
	if link.Distribution != "" {
		return link.Path + " (WSL " + link.Distribution + ")"
	}
	return link.Path
}

// place is a path that can be compared. Windows paths are in lower case and
// without prefixes. The root of a distribution is empty.
type place struct{ distribution, path string }

func (p place) separator() string {
	if p.distribution == "" {
		return `\`
	}
	return "/"
}

// parent returns the folder that contains p, or p itself for a root.
func (p place) parent() place {
	if n := strings.LastIndex(p.path, p.separator()); n >= 0 {
		p.path = p.path[:n]
	}
	return p
}

func (p place) join(name string) place {
	p.path += p.separator() + name
	if p.distribution == "" {
		p.path = strings.ToLower(p.path)
	} else if drive, ok := strings.CutPrefix(p.path, "/mnt/"); ok && isLetter(drive) {
		return place{path: strings.ToLower(drive) + ":"} // The Windows drives, seen from WSL.
	}
	return p
}

func (p place) inside(folder place) bool {
	return p.distribution == folder.distribution && strings.HasPrefix(p.path, folder.path+folder.separator())
}

func isLetter(s string) bool {
	return len(s) == 1 && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z')
}

// split returns where a path starts and the names that follow. A relative path
// starts in from.
func split(from place, path string) (place, []string) {
	if from.distribution != "" {
		if strings.HasPrefix(path, "/") {
			from.path = ""
		}
		return from, strings.Split(path, "/")
	}
	path = strings.ReplaceAll(path, "/", `\`)
	for _, prefix := range []string{`\\?\`, `\??\`} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			path = rest
			if share, ok := strings.CutPrefix(rest, `UNC\`); ok {
				path = `\\` + share
			}
		}
	}
	names := strings.Split(path, `\`)
	switch {
	case strings.HasPrefix(path, `\\`) && len(names) >= 4:
		if server := strings.ToLower(names[2]); server == "wsl$" || server == "wsl.localhost" {
			return place{distribution: strings.ToLower(names[3])}, names[4:]
		}
		return place{path: strings.ToLower(strings.Join(names[:4], `\`))}, names[4:]
	case len(names[0]) == 2 && names[0][1] == ':':
		return place{path: strings.ToLower(names[0])}, names[1:]
	case strings.HasPrefix(path, `\`): // From the root of the same drive.
		from.path, _, _ = strings.Cut(from.path, `\`)
	}
	return from, names
}

// placeOf returns the place of an absolute path, without following links.
func placeOf(distribution, path string) place {
	at, names := split(place{distribution: strings.ToLower(distribution)}, path)
	for _, name := range names {
		if name != "" {
			at = at.join(name)
		}
	}
	return at
}

// resolver follows links using only what was already read. The keys are the
// places of the links.
type resolver map[place]inventory.Link

// resolve returns the real place of an absolute path and the links it passes
// through. It fails if they form a loop.
func (r resolver) resolve(distribution, path string) (place, []place, bool) {
	at, names := split(place{distribution: strings.ToLower(distribution)}, path)
	var passed []place
	for len(names) > 0 {
		name := names[0]
		names = names[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			at = at.parent()
			continue
		}
		next := at.join(name)
		link, ok := r[next]
		if !ok {
			at = next
			continue
		}
		if passed = append(passed, next); len(passed) > 40 { // The limit of Linux.
			return place{}, nil, false
		}
		start, more := split(at, link.Target)
		at, names = start, slices.Concat(more, names)
	}
	return at, passed, true
}

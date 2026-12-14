package domain

import (
	"errors"
	"fmt"
	"strings"
)

// ErrUnknownLibrary means a requested library is not in the caller's scope, whether it exists or not.
var ErrUnknownLibrary = errors.New("unknown library")

// ScopeEntry is one library a scope permits, under the alias the caller uses for it.
type ScopeEntry struct {
	Alias     string
	LibraryID int64
	Language  string
	Version   string // pinned or requested version; "" for the release that fits the request
}

// NarrowEntries restricts entries to the named aliases ("alias" or "alias@version"), in the order named; no names
// keeps them. A name outside the entries fails with ErrUnknownLibrary and the same message as a name that exists
// nowhere. Narrowing can only remove entries, never add one.
func NarrowEntries(entries []ScopeEntry, names []string) ([]ScopeEntry, error) {
	if len(names) == 0 {
		return entries, nil
	}
	picked := make([]ScopeEntry, 0, len(names))
	for _, spec := range names {
		alias, ver, _ := strings.Cut(strings.TrimSpace(spec), "@")
		i := -1
		for j, e := range entries {
			if e.Alias == alias {
				i = j
				break
			}
		}
		if i < 0 {
			return nil, fmt.Errorf("%w '%s'", ErrUnknownLibrary, alias)
		}
		e := entries[i]
		if ver != "" {
			e.Version = ver
		}
		picked = append(picked, e)
	}
	return picked, nil
}

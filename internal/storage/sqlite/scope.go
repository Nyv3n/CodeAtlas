package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Nyv3n/webmcp-kit/sqlitex"

	"codeatlas/internal/domain"
)

// ErrNotFound means the thing does not exist or is not the caller's to see (the two are indistinguishable).
var ErrNotFound = errors.New("not found")

// ErrUnknownLibrary means a requested library is not in the caller's scope, whether it exists or not.
var ErrUnknownLibrary = errors.New("unknown library")

// Store is CodeAtlas's data access. Every retrieval takes a Scope, which only this package constructs.
type Store struct{ db *sqlitex.DB }

// NewStore returns the store over db.
func NewStore(db *sqlitex.DB) *Store { return &Store{db: db} }

// ScopeEntry is one library a scope permits, under the alias the caller uses for it.
type ScopeEntry struct {
	Alias     string
	LibraryID int64
	Language  string
	Version   string // pinned or requested version; "" for the newest ready release
}

// Scope is the effective scope of one request: the project's libraries the member may read, plus the member's own
// working copy, optionally narrowed by the request. The zero Scope permits nothing.
type Scope struct {
	member, project int64
	entries         []ScopeEntry
	lang, langVer   string
}

// MemberID is the member the scope was resolved for.
func (s Scope) MemberID() int64 { return s.member }

// ProjectID is the project the scope was resolved for (0: every readable library).
func (s Scope) ProjectID() int64 { return s.project }

// Language and LanguageVersion are the project's defaults for requests that leave them out.
func (s Scope) Language() string { return s.lang }

// LanguageVersion is the project's language version ("" when unset).
func (s Scope) LanguageVersion() string { return s.langVer }

// Entries returns a copy of the permitted libraries.
func (s Scope) Entries() []ScopeEntry { return append([]ScopeEntry(nil), s.entries...) }

// LibraryIDs returns the permitted library ids.
func (s Scope) LibraryIDs() []int64 {
	out := make([]int64, len(s.entries))
	for i, e := range s.entries {
		out[i] = e.LibraryID
	}
	return out
}

// Narrow restricts the scope to the named aliases ("alias" or "alias@version"); no names keeps it. A name outside
// the scope fails with ErrUnknownLibrary and the same message as a name that exists nowhere.
func (s Scope) Narrow(names []string) (Scope, error) {
	if len(names) == 0 {
		return s, nil
	}
	picked := make([]ScopeEntry, 0, len(names))
	for _, spec := range names {
		alias, ver, _ := strings.Cut(strings.TrimSpace(spec), "@")
		i := -1
		for j, e := range s.entries {
			if e.Alias == alias {
				i = j
				break
			}
		}
		if i < 0 {
			return Scope{}, fmt.Errorf("%w '%s'", ErrUnknownLibrary, alias)
		}
		e := s.entries[i]
		if ver != "" {
			e.Version = ver
		}
		picked = append(picked, e)
	}
	n := s
	n.entries = picked
	return n, nil
}

// readable selects the library ids member :m may read (D-021: no implicit read for administrators).
const readable = `SELECT l.id FROM libraries l WHERE
    (l.kind = 'library' AND (l.owner_id = :m OR l.visibility = 'global'
        OR EXISTS (SELECT 1 FROM grants g WHERE g.library_id = l.id AND g.account_id = :m)))
    OR (l.kind = 'workspace' AND l.owner_id = :m)`

// Member loads an account as a member: active while it is enabled and its email is on the allow-list.
func (st *Store) Member(ctx context.Context, accountID int64) (domain.Member, error) {
	var m domain.Member
	var admin, active bool
	err := st.db.R.QueryRowContext(ctx, `SELECT a.id, a.email, a.name, a.admin,
            a.disabled_at IS NULL AND EXISTS (SELECT 1 FROM allowlist_entry e WHERE e.email = a.email)
        FROM account a WHERE a.id = ?`, accountID).Scan(&m.ID, &m.Email, &m.Name, &admin, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Member{}, ErrNotFound
	}
	if err != nil {
		return domain.Member{}, err
	}
	m.Role, m.Status = domain.RoleMember, domain.StatusRemoved
	if admin {
		m.Role = domain.RoleAdmin
	}
	if active {
		m.Status = domain.StatusActive
	}
	return m, nil
}

// ProjectScope resolves m's scope in a project; ErrNotFound unless m owns the project or it is shared with m.
func (st *Store) ProjectScope(ctx context.Context, m domain.Member, projectID int64) (Scope, error) {
	if !m.Active() {
		return Scope{}, ErrNotFound
	}
	s := Scope{member: m.ID, project: projectID}
	var ver sql.NullString
	err := st.db.R.QueryRowContext(ctx, `SELECT p.language, p.language_version FROM projects p WHERE p.id = :p
        AND (p.owner_id = :m OR EXISTS (SELECT 1 FROM project_members pm WHERE pm.project_id = p.id AND pm.account_id = :m))`,
		sql.Named("p", projectID), sql.Named("m", m.ID)).Scan(&s.lang, &ver)
	if errors.Is(err, sql.ErrNoRows) {
		return Scope{}, ErrNotFound
	}
	if err != nil {
		return Scope{}, err
	}
	s.langVer = ver.String
	rows, err := st.db.R.QueryContext(ctx, `SELECT pl.alias, pl.library_id, l.language, coalesce(pl.pinned_version, '')
        FROM project_libraries pl JOIN libraries l ON l.id = pl.library_id
        WHERE pl.project_id = :p AND l.kind = 'library' AND l.id IN (`+readable+`) ORDER BY pl.alias`,
		sql.Named("p", projectID), sql.Named("m", m.ID))
	if err != nil {
		return Scope{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e ScopeEntry
		if err := rows.Scan(&e.Alias, &e.LibraryID, &e.Language, &e.Version); err != nil {
			return Scope{}, err
		}
		s.entries = append(s.entries, e)
	}
	if err := rows.Err(); err != nil {
		return Scope{}, err
	}
	ws := ScopeEntry{Alias: domain.WorkspaceAlias, Version: domain.WorkspaceVersion}
	err = st.db.R.QueryRowContext(ctx, `SELECT l.id, l.language FROM libraries l WHERE l.kind = 'workspace'
        AND l.owner_id = ? AND l.workspace_project_id = ?
        AND EXISTS (SELECT 1 FROM versions v WHERE v.lib_id = l.id AND v.status = 'ready')`, m.ID, projectID).
		Scan(&ws.LibraryID, &ws.Language)
	switch {
	case err == nil:
		s.entries = append(s.entries, ws)
	case !errors.Is(err, sql.ErrNoRows):
		return Scope{}, err
	}
	return s, nil
}

// ReadableScope is everything m may read, for the web interface without a project. Aliases are the library names;
// where two readable libraries share a name, each becomes "<name>~<owner's email local part>-<id>".
func (st *Store) ReadableScope(ctx context.Context, m domain.Member) (Scope, error) {
	s := Scope{member: m.ID}
	if !m.Active() {
		return s, nil
	}
	rows, err := st.db.R.QueryContext(ctx, `SELECT l.id, l.name, l.language, a.email FROM libraries l
        JOIN account a ON a.id = l.owner_id WHERE l.kind = 'library' AND l.id IN (`+readable+`) ORDER BY l.name, l.id`,
		sql.Named("m", m.ID))
	if err != nil {
		return Scope{}, err
	}
	defer func() { _ = rows.Close() }()
	type row struct {
		id              int64
		name, lang, own string
	}
	var all []row
	seen := map[string]int{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.name, &r.lang, &r.own); err != nil {
			return Scope{}, err
		}
		all = append(all, r)
		seen[r.name]++
	}
	if err := rows.Err(); err != nil {
		return Scope{}, err
	}
	for _, r := range all {
		alias := r.name
		if seen[r.name] > 1 {
			local, _, _ := strings.Cut(r.own, "@")
			alias = r.name + "~" + local + "-" + strconv.FormatInt(r.id, 10)
		}
		s.entries = append(s.entries, ScopeEntry{Alias: alias, LibraryID: r.id, Language: r.lang})
	}
	return s, nil
}

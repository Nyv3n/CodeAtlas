// Package service holds CodeAtlas's business rules. REST, MCP and the web interface are thin adapters over it;
// storage is reached through the interfaces declared here and wired in internal/app.
package service

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nyv3n/webmcp-kit/audit"
	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
)

// CatalogStore is the storage the catalog needs.
type CatalogStore interface {
	Usage(ctx context.Context, since int64) (domain.Usage, error)
	Member(ctx context.Context, account int64) (domain.Member, error)
	InTx(ctx context.Context, f func(*sql.Tx) error) error
	Library(ctx context.Context, id int64) (domain.LibraryInfo, error)
	ReadableLibraries(ctx context.Context, account int64) ([]domain.LibraryInfo, error)
	AllLibraries(ctx context.Context) ([]domain.LibraryInfo, error)
	GrantOf(ctx context.Context, library, account int64) (*domain.GrantLevel, error)
	Releases(ctx context.Context, library int64) ([]domain.Release, error)
	Undocumented(ctx context.Context, library int64) (missing, total int, err error)
	Grants(ctx context.Context, library int64) ([]domain.Grant, error)
	SourceLink(ctx context.Context, library int64) (*domain.SourceLinkInfo, error)
	SearchMembers(ctx context.Context, q string, limit int) ([]domain.Candidate, error)
	CreateLibrary(ctx context.Context, tx *sql.Tx, owner int64, name, language string, now int64) (int64, error)
	RenameLibrary(ctx context.Context, tx *sql.Tx, id int64, name string) error
	LibraryNameInUse(ctx context.Context, owner, except int64, name string) (bool, error)
	DeleteLibrary(ctx context.Context, tx *sql.Tx, id int64) error
	DeleteRelease(ctx context.Context, tx *sql.Tx, library int64, version string) (bool, error)
	SetReleaseLanguageVersion(ctx context.Context, tx *sql.Tx, library int64, version, lv string) error
	SetGrant(ctx context.Context, tx *sql.Tx, library, account int64, level domain.GrantLevel, by, now int64) error
	RemoveGrant(ctx context.Context, tx *sql.Tx, library, account int64) (bool, error)
	SetVisibility(ctx context.Context, tx *sql.Tx, library int64, v domain.Visibility) error
	SetOwner(ctx context.Context, tx *sql.Tx, library, owner int64) error
}

// Auditor records audit entries (the kit's audit log); actor, address and request id come from the context.
type Auditor interface {
	Record(ctx context.Context, tx *sql.Tx, e audit.Entry) error
}

// Catalog is libraries, their releases and grants as members manage them.
type Catalog struct {
	St    CatalogStore
	Audit Auditor
	Now   func() time.Time
}

// Errors. A library the caller may not see gets exactly errNoLibrary, as one that does not exist (FR-011).
var (
	errNoLibrary = &httpx.Error{Code: "not-found", Detail: "No library with this id is visible to you.",
		Suggestion: "list the libraries you can use with GET /api/v1/libraries"}
	errMaintain = &httpx.Error{Code: "forbidden", Rule: "library-maintain", Detail: "You may read this library but not change it.",
		Suggestion: "ask its owner for a maintain grant"}
	errManage = &httpx.Error{Code: "forbidden", Rule: "library-manage", Detail: "Only the library's owner or an administrator may do this.",
		Suggestion: "ask the owner or an administrator"}
	errAdminOnly = &httpx.Error{Code: "forbidden", Rule: "admin-only", Detail: "Only administrators may do this.",
		Suggestion: "ask an administrator"}
	errNoRelease = &httpx.Error{Code: "not-found", Detail: "This library has no release with that version.",
		Suggestion: "list its releases with GET /api/v1/libraries/{id}/releases"}
)

func invalid(field, rule, value, detail, suggestion string) *httpx.Error {
	return &httpx.Error{Code: "invalid-input", Field: field, Rule: rule, Value: value, Detail: detail, Suggestion: suggestion}
}

// Member loads the caller as a member.
func (c *Catalog) Member(ctx context.Context, account int64) (domain.Member, error) {
	return c.St.Member(ctx, account)
}

func (c *Catalog) now() int64 { return c.Now().UnixMilli() }

func target(id int64) string { return strconv.FormatInt(id, 10) }

func (c *Catalog) record(ctx context.Context, tx *sql.Tx, action string, library int64, detail map[string]any) error {
	return c.Audit.Record(ctx, tx, audit.Entry{Action: action, Outcome: audit.OK, TargetType: "library", Target: target(library), Detail: detail})
}

func (c *Catalog) denied(ctx context.Context, library int64, need string) {
	_ = c.Audit.Record(ctx, nil, audit.Entry{Action: "library.denied", Outcome: audit.Denied, TargetType: "library",
		Target: target(library), Detail: map[string]any{"need": need}})
}

// lookup loads a shared library with the caller's grant on it.
func (c *Catalog) lookup(ctx context.Context, m domain.Member, id int64) (domain.LibraryInfo, *domain.GrantLevel, error) {
	li, err := c.St.Library(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return li, nil, errNoLibrary
	}
	if err != nil {
		return li, nil, err
	}
	g, err := c.St.GrantOf(ctx, id, m.ID)
	return li, g, err
}

func (c *Catalog) readable(ctx context.Context, m domain.Member, id int64) (domain.LibraryInfo, *domain.GrantLevel, error) {
	li, g, err := c.lookup(ctx, m, id)
	if err == nil && !domain.CanRead(m, li.Library, g) {
		return li, nil, errNoLibrary
	}
	return li, g, err
}

// visible: readable, or manageable by an administrator (who sees that it exists, not what is in it).
func (c *Catalog) visible(ctx context.Context, m domain.Member, id int64) (domain.LibraryInfo, *domain.GrantLevel, error) {
	li, g, err := c.lookup(ctx, m, id)
	if err == nil && !domain.CanRead(m, li.Library, g) && !domain.CanManage(m, li.Library) {
		return li, nil, errNoLibrary
	}
	return li, g, err
}

func (c *Catalog) needMaintain(ctx context.Context, m domain.Member, id int64) (domain.LibraryInfo, error) {
	li, g, err := c.readable(ctx, m, id)
	if err == nil && !domain.CanMaintain(m, li.Library, g) {
		c.denied(ctx, id, "maintain")
		return li, errMaintain
	}
	return li, err
}

func (c *Catalog) needManage(ctx context.Context, m domain.Member, id int64) (domain.LibraryInfo, error) {
	li, _, err := c.visible(ctx, m, id)
	if err == nil && !domain.CanManage(m, li.Library) {
		c.denied(ctx, id, "manage")
		return li, errManage
	}
	return li, err
}

// LibraryView is a library as the caller sees it.
type LibraryView struct {
	ID          int64                  `json:"id"`
	Name        string                 `json:"name"`
	Language    string                 `json:"language"`
	Visibility  domain.Visibility      `json:"visibility"`
	Owner       domain.Person          `json:"owner"`
	Access      *string                `json:"access"` // owner, maintain, read, global or null (administrators)
	CanMaintain bool                   `json:"can_maintain"`
	CanManage   bool                   `json:"can_manage"`
	CreatedAt   int64                  `json:"created_at"`
	SourceLink  *domain.SourceLinkInfo `json:"source_link"`
	Releases    []domain.Release       `json:"releases"`
	// Docs counts the entries a search by description can and cannot find; on the detail only, for readers.
	Docs *DocCounts `json:"docs,omitempty"`
}

// DocCounts are a library's public and protected methods, constructors and types, and how many of them have no
// description at all (no doc comment and none submitted).
type DocCounts struct {
	Entries      int `json:"entries"`
	Undocumented int `json:"undocumented"`
}

func access(m domain.Member, li domain.LibraryInfo, g *domain.GrantLevel) *string {
	var a string
	switch {
	case !domain.CanRead(m, li.Library, g):
		return nil
	case li.OwnerID == m.ID:
		a = "owner"
	case g != nil:
		a = string(*g)
	default:
		a = "global"
	}
	return &a
}

func (c *Catalog) view(ctx context.Context, m domain.Member, li domain.LibraryInfo, g *domain.GrantLevel) (LibraryView, error) {
	v := LibraryView{ID: li.ID, Name: li.Name, Language: li.Language, Visibility: li.Visibility, Owner: li.Owner,
		Access: access(m, li, g), CanMaintain: domain.CanMaintain(m, li.Library, g), CanManage: domain.CanManage(m, li.Library),
		CreatedAt: li.CreatedAt, Releases: []domain.Release{}}
	if v.Access == nil { // an administrator managing it sees that it exists, not what is in it
		return v, nil
	}
	rel, err := c.St.Releases(ctx, li.ID)
	if err != nil {
		return v, err
	}
	slices.SortStableFunc(rel, func(a, b domain.Release) int { return index.CompareVersions(a.Version, b.Version) })
	if rel != nil {
		v.Releases = rel
	}
	if v.CanMaintain {
		if v.SourceLink, err = c.St.SourceLink(ctx, li.ID); err != nil {
			return v, err
		}
	}
	return v, nil
}

// Libraries lists the libraries m may read, by name.
func (c *Catalog) Libraries(ctx context.Context, m domain.Member) ([]LibraryView, error) {
	if !m.Active() {
		return []LibraryView{}, nil
	}
	libs, err := c.St.ReadableLibraries(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	return c.views(ctx, m, libs)
}

func (c *Catalog) views(ctx context.Context, m domain.Member, libs []domain.LibraryInfo) ([]LibraryView, error) {
	out := make([]LibraryView, 0, len(libs))
	for _, li := range libs {
		g, err := c.St.GrantOf(ctx, li.ID, m.ID)
		if err != nil {
			return nil, err
		}
		v, err := c.view(ctx, m, li, g)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// AdminLibraries lists every shared library for an administrator, without their content.
func (c *Catalog) AdminLibraries(ctx context.Context, m domain.Member) ([]LibraryView, error) {
	if !m.IsAdmin() {
		return nil, errAdminOnly
	}
	libs, err := c.St.AllLibraries(ctx)
	if err != nil {
		return nil, err
	}
	return c.views(ctx, m, libs)
}

// Library is one library m may read.
func (c *Catalog) Library(ctx context.Context, m domain.Member, id int64) (LibraryView, error) {
	li, g, err := c.readable(ctx, m, id)
	if err != nil {
		return LibraryView{}, err
	}
	v, err := c.view(ctx, m, li, g)
	if err != nil || v.Access == nil {
		return v, err
	}
	missing, total, err := c.St.Undocumented(ctx, li.ID)
	if err != nil {
		return v, err
	}
	v.Docs = &DocCounts{Entries: total, Undocumented: missing}
	return v, nil
}

// Releases are the releases of a library m may read, oldest version first.
func (c *Catalog) Releases(ctx context.Context, m domain.Member, id int64) ([]domain.Release, error) {
	v, err := c.Library(ctx, m, id)
	return v.Releases, err
}

func checkName(name string) error {
	if domain.CheckName(name, "name") != nil {
		return invalid("name", "name-format", name, "A name has 1 to 63 characters: letters, digits, '.', '_' or '-', starting with a letter or digit.",
			"for example guava or my-lib.core")
	}
	return nil
}

// Language normalises and checks a language name against the extractors.
func Language(v string) (string, error) {
	lang := index.NormLanguage(v)
	if _, ok := index.ForLanguage(lang); lang == "" || !ok {
		return "", invalid("language", "language-supported", v, "CodeAtlas has no extractor for this language.",
			"use one of: "+strings.Join(index.Languages(), ", "))
	}
	return lang, nil
}

// catalogVersion checks a language version named by a person against the catalog and returns its stored form.
func catalogVersion(lang, v string) (string, error) {
	if _, ok := index.Canonical(lang, v); !ok {
		return "", invalid("language_version", "language-version-format", v,
			"Not a "+index.Display(lang, "")+" language version.", "pick one from GET /api/v1/languages, for example 17")
	}
	canon, ok := index.CatalogVersion(lang, v)
	if !ok {
		return "", invalid("language_version", "language-version-catalog", v,
			index.Display(lang, "")+" versions go from "+index.CatalogRange(lang)+" in CodeAtlas.",
			"pick one from GET /api/v1/languages")
	}
	return canon, nil
}

// Languages is the catalog of supported languages and their versions.
func (c *Catalog) Languages() []index.CatalogLanguage { return index.Catalog() }

func nameTaken(name string) *httpx.Error {
	return &httpx.Error{Code: "conflict", Field: "name", Rule: "name-taken", Value: name,
		Detail: "The owner already has a library with this name.", Suggestion: "pick another name"}
}

// CreateLibrary adds a private library owned by m.
func (c *Catalog) CreateLibrary(ctx context.Context, m domain.Member, name, language string) (LibraryView, error) {
	if err := checkName(name); err != nil {
		return LibraryView{}, err
	}
	lang, err := Language(language)
	if err != nil {
		return LibraryView{}, err
	}
	var id int64
	err = c.St.InTx(ctx, func(tx *sql.Tx) error {
		if id, err = c.St.CreateLibrary(ctx, tx, m.ID, name, lang, c.now()); err != nil {
			return err
		}
		return c.record(ctx, tx, "library.create", id, map[string]any{"name": name})
	})
	if errors.Is(err, domain.ErrConflict) {
		return LibraryView{}, nameTaken(name)
	}
	if err != nil {
		return LibraryView{}, err
	}
	return c.Library(ctx, m, id)
}

// RenameLibrary renames a library (owner or administrator).
func (c *Catalog) RenameLibrary(ctx context.Context, m domain.Member, id int64, name string) (LibraryView, error) {
	li, err := c.needManage(ctx, m, id)
	if err != nil {
		return LibraryView{}, err
	}
	if err := checkName(name); err != nil {
		return LibraryView{}, err
	}
	err = c.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := c.St.RenameLibrary(ctx, tx, id, name); err != nil {
			return err
		}
		return c.record(ctx, tx, "library.rename", id, map[string]any{"name": name, "was": li.Name})
	})
	if errors.Is(err, domain.ErrConflict) {
		return LibraryView{}, nameTaken(name)
	}
	if err != nil {
		return LibraryView{}, err
	}
	li.Name = name
	g, err := c.St.GrantOf(ctx, id, m.ID)
	if err != nil {
		return LibraryView{}, err
	}
	return c.view(ctx, m, li, g)
}

// CheckLibraryName answers what renaming the library to name would answer (not manageable, bad format, taken by
// another library of the owner), without writing anything: the rename dialog's live check.
func (c *Catalog) CheckLibraryName(ctx context.Context, m domain.Member, id int64, name string) error {
	li, err := c.needManage(ctx, m, id)
	if err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return err
	}
	used, err := c.St.LibraryNameInUse(ctx, li.Owner.ID, id, name)
	if err != nil {
		return err
	}
	if used {
		return nameTaken(name)
	}
	return nil
}

// DeleteLibrary removes a library with everything in it (owner or administrator).
func (c *Catalog) DeleteLibrary(ctx context.Context, m domain.Member, id int64) error {
	li, err := c.needManage(ctx, m, id)
	if err != nil {
		return err
	}
	return c.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := c.St.DeleteLibrary(ctx, tx, id); err != nil {
			return err
		}
		return c.record(ctx, tx, "library.delete", id, map[string]any{"name": li.Name})
	})
}

// DeleteRelease removes one release (maintainers).
func (c *Catalog) DeleteRelease(ctx context.Context, m domain.Member, id int64, version string) error {
	if _, err := c.needMaintain(ctx, m, id); err != nil {
		return err
	}
	return c.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := c.St.DeleteRelease(ctx, tx, id, version)
		if err != nil {
			return err
		}
		if !ok {
			return errNoRelease
		}
		return c.record(ctx, tx, "release.delete", id, map[string]any{"version": version})
	})
}

// SetReleaseLanguageVersion declares the language version of one release (maintainers).
func (c *Catalog) SetReleaseLanguageVersion(ctx context.Context, m domain.Member, id int64, version, lv string) (domain.Release, error) {
	li, err := c.needMaintain(ctx, m, id)
	if err != nil {
		return domain.Release{}, err
	}
	canon, err := catalogVersion(li.Language, lv)
	if err != nil {
		return domain.Release{}, err
	}
	err = c.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := c.St.SetReleaseLanguageVersion(ctx, tx, id, version, canon); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return errNoRelease
			}
			return err
		}
		return c.record(ctx, tx, "release.language_version", id, map[string]any{"version": version, "language_version": canon})
	})
	if err != nil {
		return domain.Release{}, err
	}
	rel, err := c.St.Releases(ctx, id)
	if err != nil {
		return domain.Release{}, err
	}
	for _, r := range rel {
		if r.Version == version {
			return r, nil
		}
	}
	return domain.Release{}, errNoRelease
}

// Grants lists a library's grants (owner or administrator).
func (c *Catalog) Grants(ctx context.Context, m domain.Member, id int64) ([]domain.Grant, error) {
	if _, err := c.needManage(ctx, m, id); err != nil {
		return nil, err
	}
	g, err := c.St.Grants(ctx, id)
	if g == nil {
		g = []domain.Grant{}
	}
	return g, err
}

// SetGrant gives a member read or maintain rights on a library (owner or administrator).
func (c *Catalog) SetGrant(ctx context.Context, m domain.Member, id, grantee int64, level string) (domain.Grant, error) {
	li, err := c.needManage(ctx, m, id)
	if err != nil {
		return domain.Grant{}, err
	}
	lv := domain.GrantLevel(level)
	if lv != domain.GrantRead && lv != domain.GrantMaintain {
		return domain.Grant{}, invalid("level", "grant-level", level, "A grant is read or maintain.", `send {"level":"read"} or {"level":"maintain"}`)
	}
	who, err := c.activeMember(ctx, grantee)
	if err != nil {
		return domain.Grant{}, err
	}
	if who.ID == li.OwnerID {
		return domain.Grant{}, invalid("member", "grant-owner", target(grantee), "The owner needs no grant.", "grant another member")
	}
	now := c.now()
	err = c.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := c.St.SetGrant(ctx, tx, id, who.ID, lv, m.ID, now); err != nil {
			return err
		}
		return c.record(ctx, tx, "grant.set", id, map[string]any{"member": who.ID, "level": level})
	})
	return domain.Grant{Person: domain.Person{ID: who.ID, Email: who.Email, Name: who.Name}, Level: lv, GrantedAt: now}, err
}

func (c *Catalog) activeMember(ctx context.Context, id int64) (domain.Member, error) {
	who, err := c.St.Member(ctx, id)
	if errors.Is(err, domain.ErrNotFound) || err == nil && !who.Active() {
		return who, invalid("member", "member-known", target(id), "No active member has this id.",
			"find members with GET /api/v1/members?q=")
	}
	return who, err
}

// RemoveGrant ends a member's grant on a library (owner or administrator).
func (c *Catalog) RemoveGrant(ctx context.Context, m domain.Member, id, grantee int64) error {
	if _, err := c.needManage(ctx, m, id); err != nil {
		return err
	}
	return c.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := c.St.RemoveGrant(ctx, tx, id, grantee)
		if err != nil || !ok {
			return err
		}
		return c.record(ctx, tx, "grant.remove", id, map[string]any{"member": grantee})
	})
}

// SetVisibility makes a library private or global (administrators).
func (c *Catalog) SetVisibility(ctx context.Context, m domain.Member, id int64, v string) error {
	if !m.IsAdmin() {
		return errAdminOnly
	}
	vis := domain.Visibility(v)
	if vis != domain.VisibilityPrivate && vis != domain.VisibilityGlobal {
		return invalid("visibility", "visibility-value", v, "Visibility is private or global.", `send {"visibility":"global"}`)
	}
	li, err := c.St.Library(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return errNoLibrary
	}
	if err != nil {
		return err
	}
	return c.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := c.St.SetVisibility(ctx, tx, id, vis); err != nil {
			return err
		}
		return c.record(ctx, tx, "library.visibility", id, map[string]any{"visibility": v, "was": string(li.Visibility)})
	})
}

// SetOwner hands a library to another active member (administrators).
func (c *Catalog) SetOwner(ctx context.Context, m domain.Member, id, owner int64) error {
	if !m.IsAdmin() {
		return errAdminOnly
	}
	li, err := c.St.Library(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return errNoLibrary
	}
	if err != nil {
		return err
	}
	who, err := c.activeMember(ctx, owner)
	if err != nil {
		return err
	}
	err = c.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := c.St.SetOwner(ctx, tx, id, who.ID); err != nil {
			return err
		}
		return c.record(ctx, tx, "library.owner", id, map[string]any{"owner": who.ID, "was": li.OwnerID})
	})
	if errors.Is(err, domain.ErrConflict) {
		return nameTaken(li.Name)
	}
	return err
}

// SearchMembers finds members and allow-listed people not signed in yet by a case-insensitive substring of the email
// or name, for granting and sharing (at least 2 characters).
func (c *Catalog) SearchMembers(ctx context.Context, m domain.Member, q string) ([]domain.Candidate, error) {
	q = strings.TrimSpace(q)
	if len([]rune(q)) < 2 {
		return nil, invalid("q", "query-length", q, "Search with at least 2 characters.", "for example ?q=bob")
	}
	if !m.Active() {
		return []domain.Candidate{}, nil
	}
	p, err := c.St.SearchMembers(ctx, q, 20)
	if p == nil {
		p = []domain.Candidate{}
	}
	return p, err
}

// Usage counts requests of the last days (1 to 90, default 7) per member and per tool, for administrators. It holds
// no request text, arguments or results: those belong to each member's own history.
func (c *Catalog) Usage(ctx context.Context, m domain.Member, days int) (domain.Usage, error) {
	if !m.IsAdmin() {
		return domain.Usage{}, errAdminOnly
	}
	if days <= 0 {
		days = 7
	}
	days = min(days, 90)
	u, err := c.St.Usage(ctx, c.now()-int64(days)*86_400_000)
	u.Days = days
	return u, err
}

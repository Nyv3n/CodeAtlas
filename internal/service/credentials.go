package service

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Nyv3n/webmcp-kit/audit"
	"github.com/Nyv3n/webmcp-kit/auth/token"
	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
)

// CodeAtlas's credential kinds beyond the kit's (prefixes in internal/app).
const (
	KindConnection token.Kind = "connection" // cac_: an agent or editor hook connected to one project
	KindIndexing   token.Kind = "indexing"   // cai_: a script that indexes libraries
)

// Lifetimes in days: default and maximum per kind.
var lifetimes = map[string][2]int{domain.CredentialConnection: {90, 365}, domain.CredentialIndexing: {30, 90}}

// Issuer mints credentials (the kit's token registry).
type Issuer interface {
	New(k token.Kind) (plain string, hash [32]byte, err error)
}

// Credentials issues, lists and revokes connection credentials and indexing tokens. The secret is shown once, in the
// issue answer; only its hash is stored.
type Credentials struct {
	*Projects
	Tokens    Issuer
	PublicURL string
}

var errNoCredential = &httpx.Error{Code: "not-found", Detail: "You have no credential with this id.",
	Suggestion: "list yours with GET /api/v1/projects/{id}/credentials or GET /api/v1/indexing-tokens"}

// Issued is a new credential with its secret (shown once).
type Issued struct {
	domain.Credential
	Secret string `json:"secret"`
	MCPURL string `json:"mcp_url,omitempty"`
}

// CredentialView is a stored credential with whether it still works.
type CredentialView struct {
	domain.Credential
	Active bool `json:"active"`
}

func days(kind string, d *int) (int, error) {
	lim := lifetimes[kind]
	if d == nil {
		return lim[0], nil
	}
	if *d < 1 || *d > lim[1] {
		return 0, invalid("days", "credential-days", strconv.Itoa(*d),
			"A "+strings.ReplaceAll(kind, "_", " ")+" credential lives 1 to "+strconv.Itoa(lim[1])+" days.",
			"leave days out for "+strconv.Itoa(lim[0])+" days")
	}
	return *d, nil
}

func label(l string) (string, error) {
	l = strings.TrimSpace(l)
	if len([]rune(l)) > 100 {
		return "", invalid("label", "label-length", "", "A label has at most 100 characters.", "shorten the label")
	}
	return l, nil
}

func (c *Credentials) issue(ctx context.Context, m domain.Member, cr domain.Credential, kind token.Kind, d int) (Issued, error) {
	plain, hash, err := c.Tokens.New(kind)
	if err != nil {
		return Issued{}, err
	}
	now := c.Now()
	cr.AccountID, cr.Hint, cr.CreatedAt = m.ID, token.Hint(plain), now.UnixMilli()
	cr.ExpiresAt = now.Add(time.Duration(d) * 24 * time.Hour).UnixMilli()
	if cr.Via == "" {
		cr.Via = "web"
	}
	err = c.St.InTx(ctx, func(tx *sql.Tx) error {
		if cr.ID, err = c.St.CreateCredential(ctx, tx, cr, hash); err != nil {
			return err
		}
		return c.Audit.Record(ctx, tx, audit.Entry{Action: audit.CredentialIssue, Outcome: audit.OK, TargetType: "credential",
			Target: target(cr.ID), Detail: map[string]any{"kind": cr.Kind, "label": cr.Label, "hint": cr.Hint}})
	})
	return Issued{Credential: cr, Secret: plain}, err
}

// IssueConnection gives m a connection credential for a project m may see.
func (c *Credentials) IssueConnection(ctx context.Context, m domain.Member, project int64, lbl string, d *int) (Issued, error) {
	pr, err := c.visibleProject(ctx, m, project)
	if err != nil {
		return Issued{}, err
	}
	n, err := days(domain.CredentialConnection, d)
	if err != nil {
		return Issued{}, err
	}
	if lbl, err = label(lbl); err != nil {
		return Issued{}, err
	}
	is, err := c.issue(ctx, m, domain.Credential{Kind: domain.CredentialConnection, ProjectID: &pr.ID, Label: lbl}, KindConnection, n)
	is.MCPURL = c.PublicURL + "/p/" + pr.Slug + "/mcp"
	return is, err
}

// IssueIndexing gives m an indexing token, optionally limited to one library m maintains.
func (c *Credentials) IssueIndexing(ctx context.Context, m domain.Member, library *int64, lbl string, d *int) (Issued, error) {
	cr := domain.Credential{Kind: domain.CredentialIndexing}
	if library != nil {
		li, err := c.needMaintain(ctx, m, *library)
		if err != nil {
			return Issued{}, err
		}
		cr.LibraryID, cr.Library = &li.ID, &li.Name
	}
	n, err := days(domain.CredentialIndexing, d)
	if err != nil {
		return Issued{}, err
	}
	if cr.Label, err = label(lbl); err != nil {
		return Issued{}, err
	}
	return c.issue(ctx, m, cr, KindIndexing, n)
}

func (c *Credentials) views(list []domain.Credential) []CredentialView {
	now := c.Now().UnixMilli()
	out := make([]CredentialView, 0, len(list))
	for _, cr := range list {
		out = append(out, CredentialView{Credential: cr, Active: cr.RevokedAt == nil && cr.ExpiresAt > now})
	}
	return out
}

// ConnectionCredentials are m's own connection credentials for a project m may see.
func (c *Credentials) ConnectionCredentials(ctx context.Context, m domain.Member, project int64) ([]CredentialView, error) {
	if _, err := c.visibleProject(ctx, m, project); err != nil {
		return nil, err
	}
	list, err := c.St.Credentials(ctx, m.ID, domain.CredentialConnection, project)
	return c.views(list), err
}

// IndexingTokens are m's own indexing tokens.
func (c *Credentials) IndexingTokens(ctx context.Context, m domain.Member) ([]CredentialView, error) {
	list, err := c.St.Credentials(ctx, m.ID, domain.CredentialIndexing, 0)
	return c.views(list), err
}

// Revoke ends one of m's own credentials at once.
func (c *Credentials) Revoke(ctx context.Context, m domain.Member, id int64) error {
	cr, err := c.St.Credential(ctx, id)
	if errors.Is(err, domain.ErrNotFound) || err == nil && cr.AccountID != m.ID {
		return errNoCredential
	}
	if err != nil {
		return err
	}
	return c.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := c.St.RevokeCredential(ctx, tx, id, c.Now().UnixMilli())
		if err != nil || !ok {
			return err
		}
		return c.Audit.Record(ctx, tx, audit.Entry{Action: audit.CredentialRevoke, Outcome: audit.OK, TargetType: "credential",
			Target: target(id), Detail: map[string]any{"kind": cr.Kind}})
	})
}

// errBearer is the one answer for every refused app credential: malformed, unknown, revoked, expired, its person
// gone, or used on another surface. It equals the kit's answer for a malformed credential.
var errBearer = &httpx.Error{Code: "unauthorized", Rule: "token-format",
	Detail: "The credential is malformed or of a kind this endpoint does not accept.", Suggestion: "send Authorization: Bearer <credential>"}

// surfaces are the path prefixes each credential kind works on; a connection credential also works on its own
// project's MCP endpoint (/p/{slug}/mcp).
var surfaces = map[token.Kind][]string{KindIndexing: {"/api/v1/index/"}, KindConnection: {"/api/v1/hook/", "/p/"}}

func onSurface(kind token.Kind, path string) bool {
	for _, p := range surfaces[kind] {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// Authenticate admits an app credential on its own surface (the kit's AppBearer). The principal acts for the person
// who issued it; App holds the stored credential.
func (c *Credentials) Authenticate(ctx context.Context, path string, kind token.Kind, hash [32]byte) (httpx.Principal, error) {
	if !onSurface(kind, path) {
		return nil, errBearer
	}
	cr, err := c.St.CredentialByHash(ctx, hash)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, errBearer
	}
	if err != nil {
		return nil, err
	}
	now := c.Now().UnixMilli()
	if string(kind) != cr.Kind || cr.RevokedAt != nil || cr.ExpiresAt <= now {
		return nil, errBearer
	}
	m, err := c.St.Member(ctx, cr.AccountID)
	if errors.Is(err, domain.ErrNotFound) || err == nil && !m.Active() {
		return nil, errBearer
	}
	if err != nil {
		return nil, err
	}
	if rest, ok := strings.CutPrefix(path, "/p/"); ok {
		slug, _, _ := strings.Cut(rest, "/")
		pr, err := c.St.ProjectBySlug(ctx, slug)
		if errors.Is(err, domain.ErrNotFound) || err == nil && (cr.ProjectID == nil || *cr.ProjectID != pr.ID) {
			return nil, errBearer
		}
		if err != nil {
			return nil, err
		}
	}
	if err := c.St.TouchCredential(ctx, cr.ID, now); err != nil {
		return nil, err
	}
	return &httpx.Caller{Kind: httpx.KindApp, AccountID: m.ID, Email: m.Email, Name: m.Name, Admin: m.IsAdmin(), App: cr}, nil
}

// IndexableLibraries are the libraries an indexing token may index: its one library, or every library its person
// maintains; rights are read at each call.
func (c *Credentials) IndexableLibraries(ctx context.Context, m domain.Member, cr domain.Credential) ([]LibraryView, error) {
	libs, err := c.St.ReadableLibraries(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	out := make([]LibraryView, 0, len(libs))
	for _, li := range libs {
		if cr.LibraryID != nil && *cr.LibraryID != li.ID {
			continue
		}
		g, err := c.St.GrantOf(ctx, li.ID, m.ID)
		if err != nil {
			return nil, err
		}
		if !domain.CanMaintain(m, li.Library, g) {
			continue
		}
		v, err := c.Catalog.view(ctx, m, li, g)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

var (
	errScriptLibrary = &httpx.Error{Code: "not-found", Detail: "No library of this name may be indexed with this token.",
		Suggestion: "list the libraries it may index with GET /api/v1/index/libraries"}
	errAmbiguousLibrary = &httpx.Error{Code: "conflict", Rule: "library-name-ambiguous",
		Detail: "Several libraries you may index have this name.", Suggestion: "use a token bound to one library"}
	errDeviceLibrary = &httpx.Error{Code: "forbidden", Rule: "library-maintain",
		Detail: "You may not index a library of this name.", Suggestion: "approve without a library, or ask its owner for the maintain right"}
)

// libraryToIndex resolves a library name among those cr may index for m, m's own first.
func (c *Credentials) libraryToIndex(ctx context.Context, m domain.Member, cr domain.Credential, name string) (LibraryView, error) {
	libs, err := c.IndexableLibraries(ctx, m, cr)
	if err != nil {
		return LibraryView{}, err
	}
	var hits []LibraryView
	for _, l := range libs {
		if l.Name == name {
			if l.Owner.ID == m.ID {
				return l, nil
			}
			hits = append(hits, l)
		}
	}
	switch len(hits) {
	case 0:
		return LibraryView{}, errScriptLibrary
	case 1:
		return hits[0], nil
	}
	return LibraryView{}, errAmbiguousLibrary
}

// DeviceLibrary is the library a script's sign-in request names: what the approver entered, else the script's hint.
func DeviceLibrary(hints, form map[string]any) string {
	if s, ok := form["library"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	s, _ := hints["library"].(string)
	return strings.TrimSpace(s)
}

// ApproveDevice lets a person approve a script's sign-in only for a library they maintain (or for none: then the
// token indexes whatever they maintain).
func (c *Credentials) ApproveDevice(ctx context.Context, account int64, library string) error {
	m, err := c.Member(ctx, account)
	if err != nil {
		return err
	}
	if library == "" {
		return nil
	}
	if _, err := c.libraryToIndex(ctx, m, domain.Credential{}, library); err != nil {
		return errDeviceLibrary
	}
	return nil
}

// IssueDevice mints the indexing token of an approved script sign-in inside the kit's transaction; rights are read
// again, so a library the approver no longer maintains is refused.
func (c *Credentials) IssueDevice(ctx context.Context, tx *sql.Tx, account int64, library, lbl string) (string, time.Duration, error) {
	m, err := c.Member(ctx, account)
	if err != nil {
		return "", 0, err
	}
	cr := domain.Credential{Kind: domain.CredentialIndexing, Via: "device"}
	if library != "" {
		li, err := c.libraryToIndex(ctx, m, domain.Credential{}, library)
		if err != nil {
			return "", 0, errDeviceLibrary
		}
		cr.LibraryID, cr.Library = &li.ID, &li.Name
	}
	if cr.Label, err = label(lbl); err != nil {
		return "", 0, err
	}
	if cr.Label == "" {
		cr.Label = "script sign-in"
	}
	n, _ := days(domain.CredentialIndexing, nil)
	plain, hash, err := c.Tokens.New(KindIndexing)
	if err != nil {
		return "", 0, err
	}
	now := c.Now()
	ttl := time.Duration(n) * 24 * time.Hour
	cr.AccountID, cr.Hint, cr.CreatedAt, cr.ExpiresAt = m.ID, token.Hint(plain), now.UnixMilli(), now.Add(ttl).UnixMilli()
	if _, err := c.St.CreateCredential(ctx, tx, cr, hash); err != nil {
		return "", 0, err
	}
	return plain, ttl, nil
}

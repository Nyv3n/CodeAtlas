package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
	"codeatlas/internal/search"
	"codeatlas/internal/settings"
)

// Limits of hints and descriptions an agent sends.
const (
	MaxNote                = 2000
	MaxDescription         = 600
	MaxDescriptionsPerCall = 100
)

// NothingSimilar is the note on a search whose best result is a weak match.
const NothingSimilar = "nothing similar in the scoped libraries: even the best result is a weak match. Unless its source " +
	"shows it does what you need, write the code yourself (with a one-line doc comment)."

// ErrNoScope means the member may not (or no longer) use the project.
var ErrNoScope = errors.New("no access to this project")

// RetrievalStore is what retrieval reads and writes besides the index.
type RetrievalStore interface {
	Member(ctx context.Context, account int64) (domain.Member, error)
	Project(ctx context.Context, id int64) (domain.ProjectInfo, error)
	ProjectBySlug(ctx context.Context, slug string) (domain.ProjectInfo, error)
	Library(ctx context.Context, id int64) (domain.LibraryInfo, error)
	LibraryLanguage(ctx context.Context, id int64) (string, error)
	GrantOf(ctx context.Context, library, account int64) (*domain.GrantLevel, error)
	Workspace(ctx context.Context, project, account int64) (int64, error)
	HookSeen(ctx context.Context, project, account int64) (bool, error)
	CreateWorkspace(ctx context.Context, tx *sql.Tx, account, project int64, language string, now int64) (int64, error)
	InTx(ctx context.Context, f func(*sql.Tx) error) error
	LogRequest(ctx context.Context, r domain.Request) (int64, error)
	RecentSearches(ctx context.Context, account, project, since int64, limit int) ([]domain.Request, error)
	Reads(ctx context.Context, account, project, since int64) ([]domain.Read, error)
	SaveOutcome(ctx context.Context, o domain.Outcome) (bool, error)
	AddNote(ctx context.Context, n domain.Note) (int64, error)
}

// Retrieval answers lookups for one member working in one project: every call resolves the effective scope
// afresh, runs inside it, is logged to the member's request history and answers input errors as {"error": ...}.
type Retrieval struct {
	St     RetrievalStore
	Engine *search.Engine
	Index  index.DB
	// Vectors are the vector kinds made for indexed entries.
	Vectors index.Vectors
	Limits  settings.Limits
	// Scope resolves a member's scope in a project (ErrNotFound when it is not theirs to use); project 0 is
	// everything the member may read.
	Scope func(ctx context.Context, m domain.Member, project int64) (search.Scope, error)
	Now   func() time.Time
}

// Caller is who asks: a member, in a project (0: everything they may read), over a channel (mcp, web, hook).
type Caller struct {
	AccountID int64
	ProjectID int64
	Channel   string
}

func (r *Retrieval) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Retrieval) member(ctx context.Context, c Caller) (domain.Member, error) {
	m, err := r.St.Member(ctx, c.AccountID)
	if errors.Is(err, domain.ErrNotFound) || err == nil && !m.Active() {
		return m, ErrNoScope
	}
	return m, err
}

func (r *Retrieval) scope(ctx context.Context, c Caller) (domain.Member, search.Scope, error) {
	m, err := r.member(ctx, c)
	if err != nil {
		return m, nil, err
	}
	sc, err := r.Scope(ctx, m, c.ProjectID)
	if errors.Is(err, domain.ErrNotFound) {
		return m, nil, ErrNoScope
	}
	return m, sc, err
}

// errObj turns a request problem into the tool answer {"error": message}; other errors pass.
func errObj(err error) (any, error) {
	var in search.InputError
	if errors.As(err, &in) {
		return search.Obj{"error": in.Error()}, nil
	}
	return nil, err
}

type logged struct {
	tool, query string
	args        search.Obj
	libraries   []string
	info        search.Obj
}

// run runs a lookup and logs it; logging never changes an answer and never fails a request.
func (r *Retrieval) run(ctx context.Context, c Caller, l logged, call func(sc search.Scope, m domain.Member) (any, error)) (any, error) {
	start := r.now()
	m, sc, err := r.scope(ctx, c)
	if err != nil {
		return nil, err
	}
	out, err := call(sc, m)
	if err != nil {
		if o, e2 := errObj(err); e2 == nil {
			out, err = o, nil
		}
	}
	ms := float64(r.now().Sub(start).Microseconds()) / 1000
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	r.log(ctx, c, l, out, ms, msg)
	return out, err
}

func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// log stores one request of the member's history. It never fails the request.
func (r *Retrieval) log(ctx context.Context, c Caller, l logged, out any, ms float64, errMsg string) int64 {
	req := domain.Request{At: r.now().UnixMilli(), AccountID: c.AccountID, Channel: c.Channel, Tool: l.tool,
		Query: cutRunes(l.query, 2000), Args: cutRunes(jsonText(l.args), 8000), Scope: jsonText(l.libraries),
		Ms: math.Round(ms*10) / 10, Results: "[]"}
	if l.args == nil {
		req.Args = "{}"
	}
	if c.ProjectID != 0 {
		p := c.ProjectID
		req.ProjectID = &p
	}
	if o, ok := out.(search.Obj); ok && errMsg == "" {
		if e, ok := o["error"].(string); ok {
			errMsg = e
		}
	}
	if errMsg != "" {
		e := cutRunes(errMsg, 500)
		req.Error = &e
	}
	var verdict string
	if l.tool == "search" {
		var top []search.Obj
		verdict, req.BestSimilarity, top = searchOutcome(out, l.info)
		req.NResults, req.Results = len(top), jsonText(top)
	} else {
		verdict = outcome(l.tool, out)
		// a read: which entry the agent opened. The outcome of a later edit tells from it whether a result was
		// looked at before it was used or passed over.
		if o, ok := out.(search.Obj); ok && l.tool == "get_symbol" && errMsg == "" {
			if fqn, _ := o["fqn"].(string); fqn != "" {
				req.NResults, req.Results = 1, jsonText([]search.Obj{{"fqn": fqn}})
			}
		}
	}
	if verdict != "" {
		req.Verdict = &verdict
	}
	id, err := r.St.LogRequest(context.WithoutCancel(ctx), req)
	if err != nil {
		return 0
	}
	return id
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// resultRanks is the key under which a search hands its per-result channel ranks to the log; maxLoggedResults is
// how many results of a search are logged: all a search can return, so that "was in the returned list" can be
// answered later.
const (
	resultRanks      = "result_ranks"
	maxLoggedResults = 30
)

// searchOutcome is the verdict, best similarity and compact results of a search answer.
func searchOutcome(out any, info search.Obj) (string, *float64, []search.Obj) {
	var res []search.Obj
	note := false
	switch o := out.(type) {
	case search.Obj:
		res, _ = o["results"].([]search.Obj)
		_, note = o["note"]
	case []search.Obj:
		res = o
	}
	ranks, _ := info[resultRanks].([]search.Obj)
	top := []search.Obj{}
	var best *float64
	for i, x := range res {
		if s, ok := x["similarity"].(float64); ok && (best == nil || s > *best) {
			v := s
			best = &v
		}
		if i >= maxLoggedResults {
			continue
		}
		t := search.Obj{}
		for _, k := range []string{"fqn", "kind", "library", "similarity", "match", "channels", "score"} {
			if v, ok := x[k]; ok && v != nil {
				t[k] = v
			}
		}
		if i < len(ranks) && len(ranks[i]) > 0 {
			t["ranks"] = ranks[i] // how it was found: its rank in every channel
		}
		top = append(top, t)
	}
	verdict, _ := info["best_match"].(string)
	if verdict == "" && note {
		verdict = "weak"
	}
	return verdict, best, top
}

func outcome(tool string, out any) string {
	switch o := out.(type) {
	case search.Obj:
		if e, ok := o["error"]; ok && e != nil && e != "" {
			return "error"
		}
		if tool == "check_code" {
			if p, _ := o["problems"].([]search.Obj); len(p) > 0 {
				return "problems"
			}
			return "ok"
		}
		return "found"
	case []search.Obj:
		if len(o) > 0 {
			return "found"
		}
		return "empty"
	}
	return ""
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }

// ListLibraries lists the project's libraries with their indexed versions and entry counts.
func (r *Retrieval) ListLibraries(ctx context.Context, c Caller) (any, error) {
	return r.run(ctx, c, logged{tool: "list_libraries"}, func(sc search.Scope, _ domain.Member) (any, error) {
		return r.Engine.Libraries(ctx, sc)
	})
}

// SearchArgs are the arguments of a search.
type SearchArgs struct {
	Query, Signature, Kind, Package, Code string
	StaticOnly                            bool
	Limit                                 int
	Libraries                             []string
	Language, LanguageVersion             string
	Explain                               bool
}

// Search runs a hybrid search. A search whose best result is weak answers {"note": NothingSimilar, "results"}.
func (r *Retrieval) Search(ctx context.Context, c Caller, a SearchArgs) (any, search.Result, error) {
	args := search.Obj{}
	for k, v := range map[string]any{"signature": a.Signature, "kind": a.Kind, "package": a.Package, "code": a.Code,
		"language": a.Language, "language_version": a.LanguageVersion} {
		if v != "" {
			args[k] = v
		}
	}
	if a.StaticOnly {
		args["static_only"] = true
	}
	info := search.Obj{}
	var res search.Result
	out, err := r.run(ctx, c, logged{tool: "search", query: a.Query, args: args, libraries: a.Libraries, info: info},
		func(sc search.Scope, _ domain.Member) (any, error) {
			var err error
			res, err = r.Engine.Search(ctx, sc, search.Query{Query: a.Query, Signature: a.Signature, Kind: a.Kind,
				StaticOnly: a.StaticOnly, Package: a.Package, Limit: clamp(a.Limit, 1, 30), Libraries: a.Libraries,
				Code: a.Code, Language: a.Language, LanguageVersion: a.LanguageVersion, Explain: a.Explain})
			if err != nil {
				return nil, err
			}
			for k, v := range res.Info {
				info[k] = v
			}
			info[resultRanks] = res.Ranks
			if len(res.Results) > 0 && res.BestMatch() == "weak" {
				return search.Obj{"note": NothingSimilar, "results": res.Results}, nil
			}
			return res.Results, nil
		})
	return out, res, err
}

// LookupArgs narrow a lookup.
type LookupArgs = search.Lookup

// GetSymbol is the full detail of a method or field, or a type's outline.
func (r *Retrieval) GetSymbol(ctx context.Context, c Caller, fqn string, includeSource bool, l LookupArgs) (any, error) {
	return r.run(ctx, c, logged{tool: "get_symbol", query: fqn, libraries: l.Libraries}, func(sc search.Scope, _ domain.Member) (any, error) {
		return r.Engine.Symbol(ctx, sc, fqn, includeSource, l)
	})
}

// GetType is a type's outline.
func (r *Retrieval) GetType(ctx context.Context, c Caller, fqn string, includePrivate bool, l LookupArgs) (any, error) {
	return r.run(ctx, c, logged{tool: "get_type", query: fqn, libraries: l.Libraries}, func(sc search.Scope, _ domain.Member) (any, error) {
		return r.Engine.TypeOutline(ctx, sc, fqn, includePrivate, l)
	})
}

// FindUsages are real call sites of a method or of the members of a type.
func (r *Retrieval) FindUsages(ctx context.Context, c Caller, fqn string, limit int, l LookupArgs) (any, error) {
	return r.run(ctx, c, logged{tool: "find_usages", query: fqn, libraries: l.Libraries}, func(sc search.Scope, _ domain.Member) (any, error) {
		return r.Engine.Usages(ctx, sc, fqn, clamp(limit, 1, 50), l)
	})
}

// CheckCode checks source against the project's libraries without indexing it.
func (r *Retrieval) CheckCode(ctx context.Context, c Caller, code string, l LookupArgs) (any, error) {
	return r.run(ctx, c, logged{tool: "check_code", args: search.Obj{"code_chars": utf8.RuneCountInString(code)}, libraries: l.Libraries},
		func(sc search.Scope, _ domain.Member) (any, error) { return r.Engine.CheckCode(ctx, sc, code, l) })
}

// SymbolHistory lists every indexed variant of a name with the versions it exists in.
func (r *Retrieval) SymbolHistory(ctx context.Context, c Caller, fqn string, libraries []string) (any, error) {
	return r.run(ctx, c, logged{tool: "symbol_history", query: fqn, libraries: libraries}, func(sc search.Scope, _ domain.Member) (any, error) {
		return r.Engine.History(ctx, sc, fqn, libraries)
	})
}

// DiffVersions lists the public API changes between two versions of one of the project's libraries.
func (r *Retrieval) DiffVersions(ctx context.Context, c Caller, library, from, to string) (any, error) {
	return r.run(ctx, c, logged{tool: "diff_versions", query: library + " " + from + ".." + to, libraries: []string{library}},
		func(sc search.Scope, _ domain.Member) (any, error) { return r.Engine.Diff(ctx, sc, library, from, to) })
}

func entryByAlias(sc search.Scope, alias string) (domain.ScopeEntry, bool) {
	for _, e := range sc.Entries() {
		if e.Alias == alias {
			return e, true
		}
	}
	return domain.ScopeEntry{}, false
}

// libraryOf is the scope entry a hint or an indexing call is meant for: the named library, else the one library
// of the scope that has the name fqn.
func (r *Retrieval) libraryOf(ctx context.Context, sc search.Scope, library, fqn string) (domain.ScopeEntry, error) {
	if library != "" {
		alias, _, _ := strings.Cut(library, "@")
		if e, ok := entryByAlias(sc, alias); ok {
			return e, nil
		}
		return domain.ScopeEntry{}, search.InputError(fmt.Sprintf("%s '%s'", domain.ErrUnknownLibrary, library))
	}
	var ids []int64
	for _, e := range sc.Entries() {
		ids = append(ids, e.LibraryID)
	}
	libs, err := r.Engine.LibrariesWith(ctx, ids, fqn)
	if err != nil {
		return domain.ScopeEntry{}, err
	}
	switch len(libs) {
	case 0:
		return domain.ScopeEntry{}, search.InputError(fmt.Sprintf("no indexed symbol %s: notes attach to an exact name as search returns it", fqn))
	case 1:
	default:
		var names []string
		for _, e := range sc.Entries() {
			if slices.Contains(libs, e.LibraryID) {
				names = append(names, e.Alias)
			}
		}
		slices.Sort(names)
		return domain.ScopeEntry{}, search.InputError(fmt.Sprintf("%s exists in several libraries (%s): pass `library`", fqn, strings.Join(names, ", ")))
	}
	for _, e := range sc.Entries() {
		if e.LibraryID == libs[0] {
			return e, nil
		}
	}
	return domain.ScopeEntry{}, search.InputError("unknown library")
}

// AddNote attaches a note to an entry name, stored apart from facts under the member's name.
func (r *Retrieval) AddNote(ctx context.Context, c Caller, fqn, text, versions, library string) (any, error) {
	var libs []string
	if library != "" {
		libs = []string{library}
	}
	return r.run(ctx, c, logged{tool: "add_note", query: fqn, libraries: libs}, func(sc search.Scope, m domain.Member) (any, error) {
		if strings.TrimSpace(text) == "" {
			return nil, search.InputError("text is required")
		}
		if utf8.RuneCountInString(text) > MaxNote {
			return nil, search.InputError(fmt.Sprintf("a note has at most %d characters", MaxNote))
		}
		e, err := r.libraryOf(ctx, sc, library, fqn)
		if err != nil {
			return nil, err
		}
		libsWith, err := r.Engine.LibrariesWith(ctx, []int64{e.LibraryID}, fqn)
		if err != nil {
			return nil, err
		}
		if len(libsWith) == 0 {
			return nil, search.InputError(fmt.Sprintf("no indexed symbol %s in %s", fqn, e.Alias))
		}
		if versions == "" {
			versions = "*"
		}
		author := m.Name
		if author == "" {
			author = m.Email
		}
		n := domain.Note{LibraryID: e.LibraryID, FQN: fqn, Versions: cutRunes(versions, 60), Text: strings.TrimSpace(text),
			Author: author, AuthorAccountID: &m.ID, Kind: "note", CreatedAt: r.now().UnixMilli()}
		if c.ProjectID != 0 {
			n.ProjectID = &c.ProjectID
		}
		id, err := r.St.AddNote(ctx, n)
		if err != nil {
			return nil, err
		}
		return search.Obj{"id": id, "library": e.Alias}, nil
	})
}

// canMaintain reports whether m may index into and describe a library.
func (r *Retrieval) canMaintain(ctx context.Context, m domain.Member, lib int64) (bool, error) {
	li, err := r.St.Library(ctx, lib)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	g, err := r.St.GrantOf(ctx, lib, m.ID)
	if err != nil {
		return false, err
	}
	return domain.CanMaintain(m, li.Library, g), nil
}

func (r *Retrieval) maintainable(ctx context.Context, sc search.Scope, m domain.Member, library string) (domain.ScopeEntry, error) {
	if library == "" {
		return domain.ScopeEntry{}, search.InputError("library is required")
	}
	e, err := r.libraryOf(ctx, sc, library, "")
	if err != nil {
		return e, err
	}
	if e.Alias == domain.WorkspaceAlias {
		return e, nil // the member's own working copy of the project: theirs to describe, as it is theirs to index
	}
	ok, err := r.canMaintain(ctx, m, e.LibraryID)
	if err != nil {
		return e, err
	}
	if !ok {
		return e, search.InputError(fmt.Sprintf("you may read %s but not change it", e.Alias))
	}
	return e, nil
}

// ListUndescribed lists entries of a library without a description (needs the maintain right).
func (r *Retrieval) ListUndescribed(ctx context.Context, c Caller, library string, limit int, cursor int64) (any, error) {
	return r.run(ctx, c, logged{tool: "list_undescribed", libraries: []string{library}}, func(sc search.Scope, m domain.Member) (any, error) {
		e, err := r.maintainable(ctx, sc, m, library)
		if err != nil {
			return nil, err
		}
		rows, err := index.UndescribedEntries(ctx, r.Engine.DB, e.LibraryID, clamp(limit, 1, 50), cursor)
		if err != nil {
			return nil, err
		}
		remaining, err := index.CountUndescribed(ctx, r.Engine.DB, e.LibraryID)
		if err != nil {
			return nil, err
		}
		items := []search.Obj{}
		for _, u := range rows {
			items = append(items, search.Obj{"key": u.Key, "content_hash": u.ContentHash, "fqn": u.FQN, "kind": u.Kind,
				"signature": u.Signature, "doc": u.Doc, "source": cutRunes(u.Source, 3000)})
		}
		var next any
		if len(rows) > 0 {
			next = rows[len(rows)-1].ID
		}
		return search.Obj{"library": e.Alias, "items": items, "cursor": next, "remaining": remaining}, nil
	})
}

// DescriptionItem is one description an agent sends.
type DescriptionItem struct {
	Key, ContentHash, Text string
}

// SubmitDescriptions stores descriptions written for entries from ListUndescribed. items holds the raw items as
// sent; each needs key, content_hash and text.
func (r *Retrieval) SubmitDescriptions(ctx context.Context, c Caller, library string, items []map[string]any, model string) (any, error) {
	return r.run(ctx, c, logged{tool: "submit_descriptions", args: search.Obj{"items": len(items)}, libraries: []string{library}},
		func(sc search.Scope, m domain.Member) (any, error) {
			e, err := r.maintainable(ctx, sc, m, library)
			if err != nil {
				return nil, err
			}
			if len(items) == 0 {
				return nil, search.InputError("items must be a non-empty list of {key, content_hash, text}")
			}
			if len(items) > MaxDescriptionsPerCall {
				return nil, search.InputError(fmt.Sprintf("at most %d items per call", MaxDescriptionsPerCall))
			}
			var rows []index.Description
			for _, it := range items {
				var d index.Description
				var ok1, ok2, ok3 bool
				d.Key, ok1 = it["key"].(string)
				d.ContentHash, ok2 = it["content_hash"].(string)
				d.Text, ok3 = it["text"].(string)
				if !ok1 || !ok2 || !ok3 || d.Key == "" || d.ContentHash == "" || d.Text == "" {
					return nil, search.InputError("every item needs key, content_hash and text")
				}
				if utf8.RuneCountInString(d.Text) > MaxDescription {
					return nil, search.InputError(fmt.Sprintf("a description has at most %d characters", MaxDescription))
				}
				d.Text = strings.TrimSpace(d.Text)
				rows = append(rows, d)
			}
			n, err := index.SetSummaries(ctx, r.Index, r.Vectors, e.LibraryID, rows, &m.ID, cutRunes(model, 80), r.now())
			if err != nil {
				return nil, err
			}
			remaining, err := index.CountUndescribed(ctx, r.Engine.DB, e.LibraryID)
			if err != nil {
				return nil, err
			}
			return search.Obj{"stored": n, "ignored": len(rows) - n, "remaining": remaining}, nil
		})
}

// CheckPath reads a source path as scripts and agents send it: relative, forward slashes, no way out of the tree.
func CheckPath(path any) (string, error) {
	s, ok := path.(string)
	if !ok || s == "" || utf8.RuneCountInString(s) > 400 {
		return "", search.InputError("path must be a relative path of at most 400 characters")
	}
	p := strings.ReplaceAll(s, `\`, "/")
	bad := strings.HasPrefix(p, "/") || (len(p) > 1 && p[1] == ':')
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			bad = true
		}
	}
	for _, r := range p {
		if r < 32 {
			bad = true
		}
	}
	if bad {
		return "", search.InputError("path must be relative, without '..' or empty parts: " + pyRepr(s))
	}
	return p, nil
}

func pyRepr(s string) string {
	q := "'"
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		q = `"`
	}
	r := strings.NewReplacer(`\`, `\\`, q, `\`+q, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return q + r.Replace(s) + q
}

var linkWord = regexp.MustCompile(`[a-z0-9]+`)

// ConnLibrary is one library of a connection: its alias and the release lookups use by default.
type ConnLibrary struct {
	Alias, Version string // Version "" when nothing is indexed yet
	Pinned         bool
}

// Connection is what an agent is told about its project when it connects.
type Connection struct {
	Project, Language, LanguageVersion string
	Libraries                          []ConnLibrary
	HasWorkspace                       bool
	HookSeen                           bool // a file has arrived through the editor hook
}

// Missing is the setup state: what the project still lacks, each as a question the agent puts to the user. Empty
// when nothing is missing; the agent then asks nothing.
func (c Connection) Missing() []string {
	var out []string
	if len(c.Libraries) == 0 {
		out = append(out, "no libraries attached (which should it see?)")
	}
	if c.LanguageVersion == "" {
		out = append(out, "no language version set")
	}
	if !c.HasWorkspace {
		out = append(out, "own code not indexed (index it? if yes, which methods?)")
	}
	if !c.HookSeen {
		out = append(out, "editor hook never used (set it up?)")
	}
	return out
}

// ProjectOf resolves a project slug for a caller; ErrNoScope when the member may not use it, whether it exists or not.
func (r *Retrieval) ProjectOf(ctx context.Context, account int64, slug string) (int64, error) {
	p, err := r.St.ProjectBySlug(ctx, slug)
	if errors.Is(err, domain.ErrNotFound) {
		return 0, ErrNoScope
	}
	if err != nil {
		return 0, err
	}
	if _, _, err := r.scope(ctx, Caller{AccountID: account, ProjectID: p.ID}); err != nil {
		return 0, err
	}
	return p.ID, nil
}

// Connection describes the caller's project: its language and the releases its libraries resolve to.
func (r *Retrieval) Connection(ctx context.Context, c Caller) (Connection, error) {
	_, sc, err := r.scope(ctx, c)
	if err != nil {
		return Connection{}, err
	}
	p, err := r.St.Project(ctx, c.ProjectID)
	if err != nil {
		return Connection{}, err
	}
	out := Connection{Project: p.Name, Language: p.Language}
	if p.LanguageVersion != nil {
		out.LanguageVersion = *p.LanguageVersion
	}
	for _, e := range sc.Entries() {
		if e.Alias == domain.WorkspaceAlias {
			out.HasWorkspace = true
			continue
		}
		l := ConnLibrary{Alias: e.Alias, Version: e.Version, Pinned: e.Version != ""}
		if !l.Pinned {
			rel, err := r.Engine.PickRelease(ctx, e.LibraryID, e.Language, sc.LanguageVersion())
			if err != nil {
				return Connection{}, err
			}
			if rel != nil {
				l.Version = rel.Version
			}
		}
		out.Libraries = append(out.Libraries, l)
	}
	if out.HookSeen, err = r.St.HookSeen(ctx, c.ProjectID, c.AccountID); err != nil {
		return Connection{}, err
	}
	return out, nil
}

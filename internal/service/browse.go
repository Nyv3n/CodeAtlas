package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"codeatlas/internal/domain"
	"codeatlas/internal/search"
)

// The web interface's view of the index. It runs in the same scope as an agent's: with a project exactly what an
// agent connected to it gets for this member, without one everything the member may read.

// BrowseStore is what the web views read and change besides RetrievalStore.
type BrowseStore interface {
	Notes(ctx context.Context, lib int64, fqn string) ([]domain.Note, error)
	Note(ctx context.Context, id int64) (domain.Note, error)
	DeleteNote(ctx context.Context, id int64) error
	Requests(ctx context.Context, account int64, limit int, before int64) ([]domain.Request, error)
}

// ErrNotAuthor refuses deleting someone else's note in a library the member may only read.
var ErrNotAuthor = errors.New("only the note's author or whoever manages the library may delete it")

// ScopeView names the scope: its project (nil for everything), language, language version and libraries.
func (r *Retrieval) ScopeView(ctx context.Context, c Caller) (search.Obj, error) {
	_, sc, err := r.scope(ctx, c)
	if err != nil {
		return nil, err
	}
	libs, err := r.Engine.Libraries(ctx, sc)
	if err != nil {
		return nil, err
	}
	var project any
	if c.ProjectID != 0 {
		project = c.ProjectID
	}
	return search.Obj{"project": project, "language": sc.Language(), "language_version": sc.LanguageVersion(),
		"libraries": libs}, nil
}

// Tree lists packages and their top-level types for one library of the scope ("" for all).
func (r *Retrieval) Tree(ctx context.Context, c Caller, library string) ([]search.Obj, error) {
	_, sc, err := r.scope(ctx, c)
	if err != nil {
		return nil, err
	}
	return r.Engine.Tree(ctx, sc, library)
}

// File reads one source file of a release in scope (search.ErrNoFile when it is not there).
func (r *Retrieval) File(ctx context.Context, c Caller, release, path string) (search.Obj, error) {
	_, sc, err := r.scope(ctx, c)
	if err != nil {
		return nil, err
	}
	return r.Engine.File(ctx, sc, release, path)
}

// Entry is a type's outline or a member's detail; a name that is no type is looked up as a member.
func (r *Retrieval) Entry(ctx context.Context, c Caller, fqn string, includePrivate bool, l LookupArgs) (any, error) {
	if !strings.Contains(fqn, "#") {
		out, err := r.GetType(ctx, c, fqn, includePrivate, l)
		if o, ok := out.(search.Obj); err != nil || !ok || o["error"] == nil {
			return out, err
		}
	}
	return r.GetSymbol(ctx, c, fqn, true, l)
}

// Notes lists the notes on an entry name, marking the member's own.
func (r *Retrieval) Notes(ctx context.Context, c Caller, st BrowseStore, fqn, library string) (any, error) {
	m, sc, err := r.scope(ctx, c)
	if err != nil {
		return nil, err
	}
	e, err := r.libraryOf(ctx, sc, library, fqn)
	if err != nil {
		return errObj(err)
	}
	ns, err := st.Notes(ctx, e.LibraryID, fqn)
	if err != nil {
		return nil, err
	}
	out := make([]search.Obj, 0, len(ns))
	for _, n := range ns {
		out = append(out, search.Obj{"id": n.ID, "text": n.Text, "author": n.Author, "kind": n.Kind, "versions": n.Versions,
			"created_at": n.CreatedAt, "library": e.Alias, "mine": n.AuthorAccountID != nil && *n.AuthorAccountID == m.ID})
	}
	return out, nil
}

// DeleteNote removes a note: its author or whoever manages the library may. A note in a library the member may not
// read does not exist for them.
func (r *Retrieval) DeleteNote(ctx context.Context, account int64, st BrowseStore, id int64) error {
	m, err := r.member(ctx, Caller{AccountID: account})
	if err != nil {
		return domain.ErrNotFound
	}
	n, err := st.Note(ctx, id)
	if err != nil {
		return err
	}
	li, err := r.St.Library(ctx, n.LibraryID)
	if err != nil {
		return err
	}
	g, err := r.St.GrantOf(ctx, n.LibraryID, m.ID)
	if err != nil {
		return err
	}
	if !domain.CanRead(m, li.Library, g) {
		return domain.ErrNotFound
	}
	if (n.AuthorAccountID == nil || *n.AuthorAccountID != m.ID) && !domain.CanManage(m, li.Library) {
		return ErrNotAuthor
	}
	return st.DeleteNote(ctx, id)
}

// MaxRequestsPage is the most requests one page of the history holds.
const MaxRequestsPage = 500

// Requests is a page of the member's own request history, newest first; next is the cursor of the following page
// (0 for none).
func Requests(ctx context.Context, st BrowseStore, account int64, limit int, before int64) ([]search.Obj, int64, error) {
	limit = clamp(limit, 1, MaxRequestsPage)
	rs, err := st.Requests(ctx, account, limit+1, before)
	if err != nil {
		return nil, 0, err
	}
	var next int64
	if len(rs) > limit {
		rs = rs[:limit]
		next = rs[limit-1].ID
	}
	out := make([]search.Obj, 0, len(rs))
	for _, q := range rs {
		var project any
		if q.ProjectName != "" {
			project = q.ProjectName
		}
		out = append(out, search.Obj{"id": q.ID, "at": q.At, "project": project, "channel": q.Channel, "tool": q.Tool,
			"query": q.Query, "args": rawJSON(q.Args, "{}"), "scope": rawJSON(q.Scope, "null"), "verdict": q.Verdict,
			"best_similarity": q.BestSimilarity, "n_results": q.NResults, "results": rawJSON(q.Results, "[]"), "ms": q.Ms,
			"error": q.Error})
	}
	return out, next, nil
}

func rawJSON(s, empty string) json.RawMessage {
	if s == "" || !json.Valid([]byte(s)) {
		s = empty
	}
	return json.RawMessage(s)
}

// InputError is a request the scope cannot answer as asked (an unknown library, a bad language version).
type InputError = search.InputError

// ErrNoFile is a file that is not in a release of the scope.
var ErrNoFile = search.ErrNoFile

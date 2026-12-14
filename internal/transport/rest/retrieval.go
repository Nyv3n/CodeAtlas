package rest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/service"
)

// Retrieval serves the web interface's view of the index and the member's own request history. Every view takes an
// optional project: with it the scope is exactly what an agent connected to that project gets for this member,
// without it everything the member may read. Answers of the agent tools keep the tools' shape, {"error": ...}
// included.
type Retrieval struct {
	R  *service.Retrieval
	St service.BrowseStore
	M  MemberLoader
}

// Register mounts the routes.
func (h Retrieval) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "GET /api/v1/scope", handle(h.scope))
	httpx.HandleFunc(mux, "GET /api/v1/tree", handle(h.tree))
	httpx.HandleFunc(mux, "GET /api/v1/entry", handle(h.entry))
	httpx.HandleFunc(mux, "GET /api/v1/file", handle(h.file))
	httpx.HandleFunc(mux, "POST /api/v1/search", handle(h.search))
	httpx.HandleFunc(mux, "POST /api/v1/check", handleLimit(0, h.check)) // capped by the chain at a file's size
	httpx.HandleFunc(mux, "GET /api/v1/diff", handle(h.diff))
	httpx.HandleFunc(mux, "GET /api/v1/history", handle(h.history))
	httpx.HandleFunc(mux, "GET /api/v1/notes", handle(h.notes))
	httpx.HandleFunc(mux, "POST /api/v1/notes", handle(h.addNote))
	httpx.HandleFunc(mux, "DELETE /api/v1/notes/{id}", handle(h.deleteNote))
	httpx.HandleFunc(mux, "GET /api/v1/requests", handle(h.requests))
}

var (
	errNoFile = &httpx.Error{Code: "not-found", Detail: "There is no such file in a release of this scope.",
		Suggestion: "take library (alias@version) and path from an entry's location"}
	errNoNote = &httpx.Error{Code: "not-found", Detail: "No note with this id is visible to you.",
		Suggestion: "list an entry's notes with GET /api/v1/notes?fqn="}
	errNotAuthor = &httpx.Error{Code: "forbidden", Rule: "note-author", Detail: "Only the note's author or whoever manages the library may delete it.",
		Suggestion: "ask the library's owner"}
	errNoCode = &httpx.Error{Code: "bad-request", Field: "code", Rule: "required", Detail: "code is required.",
		Suggestion: `send {"code": "<source to check>"}`}
)

// person is the caller for a project given as text ("", "all": everything they may read).
func (h Retrieval) person(r *http.Request, project string) (service.Caller, error) {
	m, err := caller(h.M, r)
	if err != nil {
		return service.Caller{}, err
	}
	c := service.Caller{AccountID: m.ID, Channel: "web"}
	if project != "" && project != "all" {
		id, err := strconv.ParseInt(project, 10, 64)
		if err != nil || id <= 0 {
			return c, errNoProject
		}
		c.ProjectID = id
	}
	return c, nil
}

// answer writes a view's answer or maps its error to a problem.
func answer(w http.ResponseWriter, status int, v any, err error) error {
	var in service.InputError
	switch {
	case errors.Is(err, service.ErrNoScope):
		return errNoProject
	case errors.As(err, &in):
		return &httpx.Error{Code: "bad-request", Detail: in.Error(), Suggestion: "see GET /api/v1/scope for the libraries of this scope"}
	case errors.Is(err, service.ErrNoFile):
		return errNoFile
	case err != nil:
		return err
	}
	httpx.WriteJSON(w, status, v)
	return nil
}

func libraries(v string) []string {
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func (h Retrieval) get(r *http.Request) (service.Caller, error) {
	return h.person(r, r.URL.Query().Get("project"))
}

func (h Retrieval) scope(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	v, err := h.R.ScopeView(r.Context(), c)
	return answer(w, http.StatusOK, v, err)
}

func (h Retrieval) tree(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	v, err := h.R.Tree(r.Context(), c, r.URL.Query().Get("library"))
	return answer(w, http.StatusOK, map[string]any{"packages": v}, err)
}

func (h Retrieval) entry(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	v, err := h.R.Entry(r.Context(), c, q.Get("fqn"), q.Get("private") == "1",
		service.LookupArgs{Libraries: libraries(q.Get("libraries")), Language: q.Get("language"), LanguageVersion: q.Get("language_version")})
	return answer(w, http.StatusOK, v, err)
}

func (h Retrieval) file(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	v, err := h.R.File(r.Context(), c, q.Get("library"), q.Get("path"))
	return answer(w, http.StatusOK, v, err)
}

// projectField reads "project" from a JSON body as a number or a string.
type projectField string

func (p *projectField) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*p = projectField(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*p = projectField(n.String())
	return nil
}

type searchBody struct {
	Project         projectField `json:"project"`
	Query           string       `json:"query"`
	Signature       string       `json:"signature"`
	Kind            string       `json:"kind"`
	StaticOnly      bool         `json:"static_only"`
	Package         string       `json:"package"`
	Limit           int          `json:"limit"`
	Libraries       []string     `json:"libraries"`
	Code            string       `json:"code"`
	Language        string       `json:"language"`
	LanguageVersion string       `json:"language_version"`
}

// search answers the results with each one's ranking explained; internal entry ids stay inside, the explanation is
// matched to results by position.
func (h Retrieval) search(w http.ResponseWriter, r *http.Request) error {
	var b searchBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	c, err := h.person(r, string(b.Project))
	if err != nil {
		return err
	}
	if b.Limit == 0 {
		b.Limit = 20
	}
	out, res, err := h.R.Search(r.Context(), c, service.SearchArgs{Query: b.Query, Signature: b.Signature, Kind: b.Kind,
		StaticOnly: b.StaticOnly, Package: b.Package, Limit: b.Limit, Libraries: b.Libraries, Code: b.Code,
		Language: b.Language, LanguageVersion: b.LanguageVersion, Explain: true})
	if err != nil {
		return answer(w, 0, nil, err)
	}
	if o, ok := out.(map[string]any); ok && o["error"] != nil {
		return answer(w, http.StatusOK, o, nil)
	}
	explain := make([]map[string]any, 0, len(res.Explain))
	var best any
	for i, e := range res.Explain {
		if i >= len(res.Results) {
			break
		}
		x := map[string]any{"fqn": res.Results[i]["fqn"]}
		for k, v := range e {
			if k != "id" {
				x[k] = v
			}
		}
		explain = append(explain, x)
	}
	for _, x := range res.Results {
		if s, ok := x["similarity"].(float64); ok && (best == nil || s > best.(float64)) {
			best = s
		}
	}
	results := res.Results
	if results == nil {
		results = []map[string]any{}
	}
	return answer(w, http.StatusOK, map[string]any{"results": results, "explain": explain, "best_similarity": best,
		"nothing_similar": len(results) > 0 && res.BestMatch() == "weak"}, nil)
}

type checkBody struct {
	Project         projectField `json:"project"`
	Code            string       `json:"code"`
	Libraries       []string     `json:"libraries"`
	Language        string       `json:"language"`
	LanguageVersion string       `json:"language_version"`
}

func (h Retrieval) check(w http.ResponseWriter, r *http.Request) error {
	var b checkBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	c, err := h.person(r, string(b.Project))
	if err != nil {
		return err
	}
	if strings.TrimSpace(b.Code) == "" {
		return errNoCode
	}
	if len(b.Code) > h.R.Limits.FileMB<<20 {
		return &httpx.Error{Code: "payload-too-large", Field: "code", Rule: "file-size",
			Detail: fmt.Sprintf("code may be at most %d MiB.", h.R.Limits.FileMB), Suggestion: "check one file at a time"}
	}
	v, err := h.R.CheckCode(r.Context(), c, b.Code, service.LookupArgs{Libraries: b.Libraries, Language: b.Language,
		LanguageVersion: b.LanguageVersion})
	return answer(w, http.StatusOK, v, err)
}

func (h Retrieval) diff(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	v, err := h.R.DiffVersions(r.Context(), c, q.Get("library"), q.Get("from"), q.Get("to"))
	return answer(w, http.StatusOK, v, err)
}

func (h Retrieval) history(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	v, err := h.R.SymbolHistory(r.Context(), c, q.Get("fqn"), libraries(q.Get("libraries")))
	if _, ok := v.(map[string]any); !ok && err == nil {
		v = map[string]any{"history": v}
	}
	return answer(w, http.StatusOK, v, err)
}

func (h Retrieval) notes(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	v, err := h.R.Notes(r.Context(), c, h.St, q.Get("fqn"), q.Get("library"))
	if err != nil {
		return answer(w, 0, nil, err)
	}
	if items, ok := v.([]map[string]any); ok {
		list(w, items, "")
		return nil
	}
	return answer(w, http.StatusOK, v, nil)
}

type noteBody struct {
	Project  projectField `json:"project"`
	FQN      string       `json:"fqn"`
	Text     string       `json:"text"`
	Versions string       `json:"versions"`
	Library  string       `json:"library"`
}

func (h Retrieval) addNote(w http.ResponseWriter, r *http.Request) error {
	var b noteBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	c, err := h.person(r, string(b.Project))
	if err != nil {
		return err
	}
	v, err := h.R.AddNote(r.Context(), c, b.FQN, b.Text, b.Versions, b.Library)
	status := http.StatusCreated
	if o, ok := v.(map[string]any); ok && o["error"] != nil {
		status = http.StatusOK
	}
	return answer(w, status, v, err)
}

func (h Retrieval) deleteNote(w http.ResponseWriter, r *http.Request) error {
	c, err := h.get(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoNote)
	if err != nil {
		return err
	}
	switch err := h.R.DeleteNote(r.Context(), c.AccountID, h.St, id); {
	case errors.Is(err, domain.ErrNotFound):
		return errNoNote
	case errors.Is(err, service.ErrNotAuthor):
		return errNotAuthor
	case err != nil:
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// requests is a page of the member's own request history, newest first; cursor continues from next_cursor.
func (h Retrieval) requests(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.M, r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	before, err := strconv.ParseInt(q.Get("cursor"), 10, 64)
	if q.Get("cursor") != "" && (err != nil || before <= 0) {
		return &httpx.Error{Code: "bad-request", Field: "cursor", Rule: "cursor", Detail: "cursor is not one this endpoint gave.",
			Suggestion: "pass next_cursor from the previous page"}
	}
	items, next, err := service.Requests(r.Context(), h.St, m.ID, limit, before)
	if err != nil {
		return err
	}
	cursor := ""
	if next != 0 {
		cursor = strconv.FormatInt(next, 10)
	}
	list(w, items, cursor)
	return nil
}

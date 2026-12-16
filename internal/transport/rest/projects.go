package rest

import (
	"encoding/json"
	"net/http"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/service"
)

var errNoProject = &httpx.Error{Code: "not-found", Detail: "No project with this id is visible to you.",
	Suggestion: "list your projects with GET /api/v1/projects"}

var errNoCredential = &httpx.Error{Code: "not-found", Detail: "You have no credential with this id.",
	Suggestion: "list yours with GET /api/v1/projects/{id}/credentials or GET /api/v1/indexing-tokens"}

// Projects serves the project, project library, sharing and credential routes.
type Projects struct{ C *service.Credentials }

// Register mounts the routes.
func (h Projects) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "GET /api/v1/projects", handle(h.list))
	httpx.HandleFunc(mux, "POST /api/v1/projects", handle(h.create))
	httpx.HandleFunc(mux, "GET /api/v1/projects/{id}", handle(h.get))
	httpx.HandleFunc(mux, "PATCH /api/v1/projects/{id}", handle(h.update))
	httpx.HandleFunc(mux, "DELETE /api/v1/projects/{id}", handle(h.delete))
	httpx.HandleFunc(mux, "PUT /api/v1/projects/{id}/libraries/{library}", handle(h.putLibrary))
	httpx.HandleFunc(mux, "DELETE /api/v1/projects/{id}/libraries/{library}", handle(h.removeLibrary))
	httpx.HandleFunc(mux, "PUT /api/v1/projects/{id}/members/{member}", handle(h.share))
	httpx.HandleFunc(mux, "DELETE /api/v1/projects/{id}/members/{member}", handle(h.unshare))
	httpx.HandleFunc(mux, "GET /api/v1/projects/{id}/credentials", handle(h.connections))
	httpx.HandleFunc(mux, "POST /api/v1/projects/{id}/credentials", handle(h.issueConnection))
	httpx.HandleFunc(mux, "GET /api/v1/projects/{id}/outcomes", handle(h.outcomes))
	httpx.HandleFunc(mux, "GET /api/v1/indexing-tokens", handle(h.indexingTokens))
	httpx.HandleFunc(mux, "POST /api/v1/indexing-tokens", handle(h.issueIndexing))
	httpx.HandleFunc(mux, "DELETE /api/v1/credentials/{id}", handle(h.revoke))
}

// decodeOptional decodes a JSON body when there is one; an empty body leaves v unchanged.
func decodeOptional(r *http.Request, v any) error {
	if r.ContentLength == 0 {
		return nil
	}
	return httpx.DecodeJSON(r, v)
}

func (h Projects) list(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	ps, err := h.C.List(r.Context(), m)
	if err != nil {
		return err
	}
	list(w, ps, "")
	return nil
}

func (h Projects) create(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	var in struct {
		Name, Language  string
		LanguageVersion *string `json:"language_version"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	v, err := h.C.Create(r.Context(), m, in.Name, in.Language, in.LanguageVersion)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, v)
	return nil
}

func (h Projects) get(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	v, err := h.C.Get(r.Context(), m, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (h Projects) update(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	var in struct {
		Name, Language  *string
		LanguageVersion json.RawMessage `json:"language_version"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	v, err := h.C.Update(r.Context(), m, id, service.Update{Name: in.Name, Language: in.Language, LanguageVersion: in.LanguageVersion})
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (h Projects) delete(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	if err := h.C.Delete(r.Context(), m, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h Projects) putLibrary(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	lib, err := pathID(r, "library", errNoLibrary)
	if err != nil {
		return err
	}
	var in struct {
		Alias         string
		PinnedVersion string `json:"pinned_version"`
	}
	if err := decodeOptional(r, &in); err != nil {
		return err
	}
	v, err := h.C.PutLibrary(r.Context(), m, id, lib, in.Alias, in.PinnedVersion)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (h Projects) removeLibrary(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	lib, err := pathID(r, "library", errNoLibrary)
	if err != nil {
		return err
	}
	if err := h.C.RemoveLibrary(r.Context(), m, id, lib); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h Projects) share(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	who, err := pathID(r, "member", errNoMember)
	if err != nil {
		return err
	}
	v, err := h.C.Share(r.Context(), m, id, who)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (h Projects) unshare(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	who, err := pathID(r, "member", errNoMember)
	if err != nil {
		return err
	}
	if err := h.C.Unshare(r.Context(), m, id, who); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h Projects) connections(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	cs, err := h.C.ConnectionCredentials(r.Context(), m, id)
	if err != nil {
		return err
	}
	list(w, cs, "")
	return nil
}

// outcomes answers the caller's own searches with a known outcome in a project: the numbers and the rejections.
func (h Projects) outcomes(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	v, err := h.C.Outcomes(r.Context(), m, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

type issueInput struct {
	Label   string
	Days    *int
	Library *int64
}

func (h Projects) issueConnection(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoProject)
	if err != nil {
		return err
	}
	var in struct {
		Label string
		Days  *int
	}
	if err := decodeOptional(r, &in); err != nil {
		return err
	}
	is, err := h.C.IssueConnection(r.Context(), m, id, in.Label, in.Days)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusCreated, is)
	return nil
}

func (h Projects) indexingTokens(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	cs, err := h.C.IndexingTokens(r.Context(), m)
	if err != nil {
		return err
	}
	list(w, cs, "")
	return nil
}

func (h Projects) issueIndexing(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	var in issueInput
	if err := decodeOptional(r, &in); err != nil {
		return err
	}
	is, err := h.C.IssueIndexing(r.Context(), m, in.Library, in.Label, in.Days)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusCreated, is)
	return nil
}

func (h Projects) revoke(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoCredential)
	if err != nil {
		return err
	}
	if err := h.C.Revoke(r.Context(), m, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

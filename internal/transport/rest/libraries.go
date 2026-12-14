package rest

import (
	"net/http"
	"strconv"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/service"
)

var errNoLibrary = &httpx.Error{Code: "not-found", Detail: "No library with this id is visible to you.",
	Suggestion: "list the libraries you can use with GET /api/v1/libraries"}

// Libraries serves the library, grant, member-search and library administration routes.
type Libraries struct{ C *service.Catalog }

// Register mounts the routes.
func (h Libraries) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "GET /api/v1/libraries", handle(h.list))
	httpx.HandleFunc(mux, "POST /api/v1/libraries", handle(h.create))
	httpx.HandleFunc(mux, "GET /api/v1/libraries/{id}", handle(h.get))
	httpx.HandleFunc(mux, "PATCH /api/v1/libraries/{id}", handle(h.rename))
	httpx.HandleFunc(mux, "GET /api/v1/libraries/{id}/name-check", handle(h.nameCheck))
	httpx.HandleFunc(mux, "DELETE /api/v1/libraries/{id}", handle(h.delete))
	httpx.HandleFunc(mux, "GET /api/v1/libraries/{id}/releases", handle(h.releases))
	httpx.HandleFunc(mux, "PATCH /api/v1/libraries/{id}/releases/{version}", handle(h.patchRelease))
	httpx.HandleFunc(mux, "DELETE /api/v1/libraries/{id}/releases/{version}", handle(h.deleteRelease))
	httpx.HandleFunc(mux, "GET /api/v1/libraries/{id}/grants", handle(h.grants))
	httpx.HandleFunc(mux, "PUT /api/v1/libraries/{id}/grants/{member}", handle(h.setGrant))
	httpx.HandleFunc(mux, "DELETE /api/v1/libraries/{id}/grants/{member}", handle(h.removeGrant))
	httpx.HandleFunc(mux, "GET /api/v1/members", handle(h.members))
	httpx.HandleFunc(mux, "GET /api/v1/languages", handle(h.languages))
	httpx.HandleFunc(mux, "GET /api/v1/admin/libraries", handle(h.adminList))
	httpx.HandleFunc(mux, "GET /api/v1/admin/usage", handle(h.usage))
	httpx.HandleFunc(mux, "POST /api/v1/admin/libraries/{id}/visibility", handle(h.visibility))
	httpx.HandleFunc(mux, "POST /api/v1/admin/libraries/{id}/owner", handle(h.owner))
}

func (h Libraries) list(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	libs, err := h.C.Libraries(r.Context(), m)
	if err != nil {
		return err
	}
	list(w, libs, "")
	return nil
}

func (h Libraries) create(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	var in struct{ Name, Language string }
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	v, err := h.C.CreateLibrary(r.Context(), m, in.Name, in.Language)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, v)
	return nil
}

func (h Libraries) get(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	v, err := h.C.Library(r.Context(), m, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

func (h Libraries) rename(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	var in struct{ Name string }
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	v, err := h.C.RenameLibrary(r.Context(), m, id, in.Name)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, v)
	return nil
}

// nameCheck answers 200 {"name", "available": true} when a rename to ?name= would pass, else the rename's problem.
func (h Libraries) nameCheck(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	name := r.URL.Query().Get("name")
	if err := h.C.CheckLibraryName(r.Context(), m, id, name); err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"name": name, "available": true})
	return nil
}

func (h Libraries) delete(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	if err := h.C.DeleteLibrary(r.Context(), m, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h Libraries) releases(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	rel, err := h.C.Releases(r.Context(), m, id)
	if err != nil {
		return err
	}
	list(w, rel, "")
	return nil
}

func (h Libraries) patchRelease(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	var in struct {
		LanguageVersion string `json:"language_version"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	rel, err := h.C.SetReleaseLanguageVersion(r.Context(), m, id, r.PathValue("version"), in.LanguageVersion)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, rel)
	return nil
}

func (h Libraries) deleteRelease(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	if err := h.C.DeleteRelease(r.Context(), m, id, r.PathValue("version")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h Libraries) grants(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	g, err := h.C.Grants(r.Context(), m, id)
	if err != nil {
		return err
	}
	list(w, g, "")
	return nil
}

var errNoMember = &httpx.Error{Code: "invalid-input", Field: "member", Rule: "member-known", Detail: "No active member has this id.",
	Suggestion: "find members with GET /api/v1/members?q="}

func (h Libraries) setGrant(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	who, err := pathID(r, "member", errNoMember)
	if err != nil {
		return err
	}
	var in struct{ Level string }
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	g, err := h.C.SetGrant(r.Context(), m, id, who, in.Level)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, g)
	return nil
}

func (h Libraries) removeGrant(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	who, err := pathID(r, "member", errNoMember)
	if err != nil {
		return err
	}
	if err := h.C.RemoveGrant(r.Context(), m, id, who); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h Libraries) members(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	p, err := h.C.SearchMembers(r.Context(), m, r.URL.Query().Get("q"))
	if err != nil {
		return err
	}
	list(w, p, "")
	return nil
}

// languages lists the supported languages and their versions (signed-in callers).
func (h Libraries) languages(w http.ResponseWriter, r *http.Request) error {
	if _, err := caller(h.C, r); err != nil {
		return err
	}
	list(w, h.C.Languages(), "")
	return nil
}

func (h Libraries) adminList(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	libs, err := h.C.AdminLibraries(r.Context(), m)
	if err != nil {
		return err
	}
	list(w, libs, "")
	return nil
}

func (h Libraries) visibility(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	var in struct{ Visibility string }
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	if err := h.C.SetVisibility(r.Context(), m, id, in.Visibility); err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"visibility": in.Visibility})
	return nil
}

func (h Libraries) owner(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	var in struct{ Member int64 }
	if err := httpx.DecodeJSON(r, &in); err != nil {
		return err
	}
	if err := h.C.SetOwner(r.Context(), m, id, in.Member); err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]int64{"owner": in.Member})
	return nil
}

func (h Libraries) usage(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	u, err := h.C.Usage(r.Context(), m, days)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, u)
	return nil
}

package rest

import (
	"net/http"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/service"
)

// Sources serves linked repositories, fetching from them, and the administrators' permitted Git hosts.
type Sources struct {
	C *service.Credentials
	F *service.Forge
}

// Register mounts the routes.
func (h Sources) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "PUT /api/v1/libraries/{id}/source-link", handle(h.link))
	httpx.HandleFunc(mux, "DELETE /api/v1/libraries/{id}/source-link", handle(h.unlink))
	httpx.HandleFunc(mux, "POST /api/v1/libraries/{id}/fetch", handle(h.fetch))
	httpx.HandleFunc(mux, "GET /api/v1/admin/source-hosts", handle(h.hosts))
	httpx.HandleFunc(mux, "POST /api/v1/admin/source-hosts", handle(h.addHost))
	httpx.HandleFunc(mux, "DELETE /api/v1/admin/source-hosts/{host}", handle(h.removeHost))
}

type linkBody struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

func (h Sources) link(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	var b linkBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	out, err := h.F.SetLink(r.Context(), m, id, b.URL, b.Token)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (h Sources) unlink(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	if err := h.F.RemoveLink(r.Context(), m, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type fetchBody struct {
	Ref             string `json:"ref"`
	Version         string `json:"version"`
	LanguageVersion string `json:"language_version"`
}

func (h Sources) fetch(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	var b fetchBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	job, err := h.F.StartFetch(r.Context(), m, id, b.Ref, b.Version, b.LanguageVersion)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"job": job})
	return nil
}

func (h Sources) hosts(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	hs, err := h.F.Hosts(r.Context(), m)
	if err != nil {
		return err
	}
	list(w, hs, "")
	return nil
}

type hostBody struct {
	Host     string `json:"host"`
	Platform string `json:"platform"`
	Internal bool   `json:"internal"`
}

func (h Sources) addHost(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	var b hostBody
	if err := decodeOptional(r, &b); err != nil {
		return err
	}
	out, err := h.F.AddHost(r.Context(), m, b.Host, b.Platform, b.Internal)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
	return nil
}

func (h Sources) removeHost(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	if err := h.F.RemoveHost(r.Context(), m, r.PathValue("host")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

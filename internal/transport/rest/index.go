package rest

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/service"
	"codeatlas/internal/settings"
)

// Index serves the script interface under /api/v1/index (indexing tokens only).
type Index struct {
	C      *service.Credentials
	Ix     *service.Indexing
	Limits settings.Limits
}

// Register mounts the routes.
func (h Index) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "GET /api/v1/index/libraries", handle(h.libraries))
	httpx.HandleFunc(mux, "POST /api/v1/index/libraries/{name}/releases/{version}/archive", handleLimit(0, h.archive))
	httpx.HandleFunc(mux, "POST /api/v1/index/libraries/{name}/releases/{version}/files",
		handleLimit(int64(h.Limits.BatchMB+1)<<20, h.files))
	httpx.HandleFunc(mux, "DELETE /api/v1/index/libraries/{name}/releases/{version}", handle(h.deleteRelease))
	httpx.HandleFunc(mux, "GET /api/v1/index/jobs/{id}", handle(h.job))
	httpx.HandleFunc(mux, "GET /api/v1/index/libraries/{name}/undescribed", handle(h.undescribed))
	httpx.HandleFunc(mux, "POST /api/v1/index/libraries/{name}/descriptions", handleLimit(DescriptionsLimit, h.descriptions))
}

var errIndexing = &httpx.Error{Code: "unauthorized", Rule: "token-format",
	Detail: "The credential is malformed or of a kind this endpoint does not accept.", Suggestion: "send Authorization: Bearer <credential>"}

// script is the person and the indexing token behind a script request.
func (h Index) script(r *http.Request) (domain.Member, domain.Credential, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok || p == nil || p.Kind != httpx.KindApp {
		return domain.Member{}, domain.Credential{}, errIndexing
	}
	cr, ok := p.App.(domain.Credential)
	if !ok || cr.Kind != domain.CredentialIndexing {
		return domain.Member{}, domain.Credential{}, errIndexing
	}
	m, err := h.C.Member(r.Context(), p.AccountID)
	return m, cr, err
}

func (h Index) libraries(w http.ResponseWriter, r *http.Request) error {
	m, cr, err := h.script(r)
	if err != nil {
		return err
	}
	libs, err := h.C.IndexableLibraries(r.Context(), m, cr)
	if err != nil {
		return err
	}
	list(w, libs, "")
	return nil
}

// library resolves the {name} of a script route.
func (h Index) library(r *http.Request) (domain.Member, domain.Credential, service.LibraryView, error) {
	m, cr, err := h.script(r)
	if err != nil {
		return m, cr, service.LibraryView{}, err
	}
	lib, err := h.Ix.ScriptLibrary(r.Context(), m, cr, r.PathValue("name"))
	return m, cr, lib, err
}

// readBody reads a raw body the chain has already capped.
func readBody(r *http.Request) ([]byte, error) {
	data, err := io.ReadAll(r.Body)
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return nil, &httpx.Error{Code: "payload-too-large", Detail: "The body is larger than allowed.",
			Suggestion: "see the limits in the indexing guide"}
	}
	return data, err
}

func (h Index) archive(w http.ResponseWriter, r *http.Request) error {
	m, _, lib, err := h.library(r)
	if err != nil {
		return err
	}
	data, err := readBody(r)
	if err != nil {
		return err
	}
	id, err := h.Ix.SubmitArchive(r.Context(), m, lib.ID, r.PathValue("version"), data, "api", r.URL.Query().Get("language_version"))
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"job": id})
	return nil
}

type filesBody struct {
	Files   []service.SentFile `json:"files"`
	Deleted []string           `json:"deleted"`
}

func (h Index) files(w http.ResponseWriter, r *http.Request) error {
	m, _, lib, err := h.library(r)
	if err != nil {
		return err
	}
	var b filesBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	out, err := h.Ix.Files(r.Context(), m, lib, r.PathValue("version"), b.Files, b.Deleted, "api", h.Limits.BatchMB, h.Limits.FileMB)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (h Index) deleteRelease(w http.ResponseWriter, r *http.Request) error {
	m, _, lib, err := h.library(r)
	if err != nil {
		return err
	}
	if err := h.Ix.DeleteRelease(r.Context(), m, lib, r.PathValue("version")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// DescriptionsLimit caps one call of descriptions (500 of at most 600 characters, with keys and hashes).
const DescriptionsLimit = 2 << 20

// BodyLimits are the chain's per-path body limits above the kit's JSON default: archives and file batches, a
// search's code sketch, and a whole file to check.
func BodyLimits(l settings.Limits) map[string]int64 {
	archive := int64(l.ArchiveMB+1) << 20
	return map[string]int64{"/api/v1/index/": max(archive, int64(l.BatchMB+1)<<20), "/api/v1/libraries/": archive,
		"/api/v1/search": JSONLimit, "/api/v1/check": int64(l.FileMB+1) << 20, "/api/v1/hook/": int64(l.FileMB+2) << 20}
}

var errNoJob = &httpx.Error{Code: "not-found", Detail: "No job with this id is visible to you.",
	Suggestion: "use the id the upload answered"}

func (h Index) job(w http.ResponseWriter, r *http.Request) error {
	m, cr, err := h.script(r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoJob)
	if err != nil {
		return err
	}
	out, err := h.Ix.ScriptJob(r.Context(), m, cr, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (h Index) undescribed(w http.ResponseWriter, r *http.Request) error {
	_, _, lib, err := h.library(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	after, _ := strconv.ParseInt(q.Get("cursor"), 10, 64)
	out, err := h.Ix.Undescribed(r.Context(), lib, limit, max(after, 0))
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, out)
	return nil
}

type describeBody struct {
	Items []struct {
		Key         string `json:"key"`
		ContentHash string `json:"content_hash"`
		Text        string `json:"text"`
	} `json:"items"`
	Model string `json:"model"`
}

func (h Index) descriptions(w http.ResponseWriter, r *http.Request) error {
	m, _, lib, err := h.library(r)
	if err != nil {
		return err
	}
	var b describeBody
	if err := httpx.DecodeJSON(r, &b); err != nil {
		return err
	}
	items := make([]service.Description, 0, len(b.Items))
	for _, it := range b.Items {
		items = append(items, service.Description{Key: it.Key, ContentHash: it.ContentHash, Text: it.Text})
	}
	n, err := h.Ix.Describe(r.Context(), m, lib, items, b.Model)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"stored": n})
	return nil
}

package rest

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/service"
)

// Uploads serves the website's archive upload and job status.
type Uploads struct {
	C  *service.Credentials
	Ix *service.Indexing
}

// Register mounts the routes.
func (h Uploads) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "POST /api/v1/libraries/{id}/releases/{version}/archive", handleLimit(0, h.upload))
	httpx.HandleFunc(mux, "GET /api/v1/jobs/{id}", handle(h.job))
}

var errNoFormFile = &httpx.Error{Code: "bad-request", Field: "file", Rule: "required", Detail: "The form contains no file.",
	Suggestion: "send the archive as the form's file field"}

// archiveBytes is the archive of a request: the body as sent, or the single file of a multipart form.
func archiveBytes(r *http.Request) ([]byte, error) {
	body, err := readBody(r)
	if err != nil {
		return nil, err
	}
	mt, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" {
		return body, nil
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			return nil, errNoFormFile
		}
		if p.FileName() != "" {
			return io.ReadAll(p)
		}
	}
}

func (h Uploads) upload(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoLibrary)
	if err != nil {
		return err
	}
	data, err := archiveBytes(r)
	if err != nil {
		return err
	}
	job, err := h.Ix.SubmitArchive(r.Context(), m, id, r.PathValue("version"), data, "upload",
		strings.TrimSpace(r.URL.Query().Get("language_version")))
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{"job": job})
	return nil
}

func (h Uploads) job(w http.ResponseWriter, r *http.Request) error {
	m, err := caller(h.C, r)
	if err != nil {
		return err
	}
	id, err := pathID(r, "id", errNoJob)
	if err != nil {
		return err
	}
	j, err := h.Ix.Job(r.Context(), m, id)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, http.StatusOK, j)
	return nil
}

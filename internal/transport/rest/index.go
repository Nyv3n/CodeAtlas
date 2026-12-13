package rest

import (
	"net/http"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/service"
)

// Index serves the script interface under /api/v1/index (indexing tokens only).
type Index struct{ C *service.Credentials }

// Register mounts the routes.
func (h Index) Register(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "GET /api/v1/index/libraries", handle(h.libraries))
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

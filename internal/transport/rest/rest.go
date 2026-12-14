// Package rest is CodeAtlas's /api/v1 interface: thin handlers over internal/service. Problems are RFC 9457 through
// the kit's httpx; lists answer {"items": [...], "next_cursor": ...}.
package rest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
)

// MemberLoader loads the calling person as a member.
type MemberLoader interface {
	Member(ctx context.Context, account int64) (domain.Member, error)
}

var errPerson = &httpx.Error{Code: "forbidden", Rule: "person-required",
	Detail: "This endpoint acts for a signed-in person.", Suggestion: "sign in to the web interface"}

// caller is the signed-in person behind the request as a member.
func caller(ml MemberLoader, r *http.Request) (domain.Member, error) {
	p, ok := httpx.PrincipalFrom(r.Context())
	if !ok || p == nil || p.Kind != httpx.KindPerson {
		return domain.Member{}, errPerson
	}
	m, err := ml.Member(r.Context(), p.AccountID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Member{}, errPerson
	}
	return m, err
}

// list writes a list answer; next is the cursor of the following page ("" for none).
func list[T any](w http.ResponseWriter, items []T, next string) {
	if items == nil {
		items = []T{}
	}
	var cursor any
	if next != "" {
		cursor = next
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": cursor})
}

// pathID reads an id path value; anything else is notFound.
func pathID(r *http.Request, name string, notFound error) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, notFound
	}
	return id, nil
}

// JSONLimit caps a JSON body in a handler (the chain's kit default, 256 KiB, applies first except where BodyLimits
// raises it); routes that take archives, file batches or code set their own.
const JSONLimit = 1 << 20

// handle adapts a handler that returns an error to http.HandlerFunc, writing the error as a problem; its body is
// capped at JSONLimit.
func handle(f func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
	return handleLimit(JSONLimit, f)
}

// handleLimit is handle with its own body limit (0: only the chain's limit for the path).
func handleLimit(limit int64, f func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if limit > 0 && r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		if err := f(w, r); err != nil {
			httpx.WriteProblem(w, r, err)
		}
	}
}

var errNoRoute = &httpx.Error{Code: "not-found", Detail: "There is no endpoint at this path.",
	Suggestion: "see GET /api/v1/openapi.json for the endpoints"}

// RegisterFallback answers every other /api/v1 path with a not-found problem and serves the OpenAPI document.
func RegisterFallback(mux *http.ServeMux) {
	httpx.HandleFunc(mux, "GET /api/v1/openapi.json", OpenAPI(mux))
	httpx.HandleFunc(mux, "/api/v1/", func(w http.ResponseWriter, r *http.Request) { httpx.WriteProblem(w, r, errNoRoute) })
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

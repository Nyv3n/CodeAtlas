package app

import (
	"context"
	"database/sql"
	"time"

	"github.com/Nyv3n/webmcp-kit/auth/oauthas"
	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/service"
	"codeatlas/internal/settings"
	"codeatlas/internal/transport/rest"
)

// ScriptClient is the static OAuth client of local indexing scripts: it signs in with the device grant (RFC 8628)
// and gets an indexing token, never access to retrieval.
var ScriptClient = oauthas.StaticClient{ID: "codeatlas-script", Name: "CodeAtlas indexing script", Scopes: []string{"index"}}

// DevicePendingCap bounds the script sign-in requests waiting at once.
const DevicePendingCap = 500

// deviceOptions: a script may name a library; the approver may name or change it and may approve only a library
// they maintain; approval mints an indexing token (bound to that library, if any) on the script's next poll.
func deviceOptions(creds *service.Credentials) *oauthas.DeviceOptions {
	return &oauthas.DeviceOptions{
		PendingCap: DevicePendingCap,
		Hints:      oauthas.Schema{{Name: "library", Label: "Library", Type: "string", Max: 63}},
		Form: oauthas.Schema{
			{Name: "library", Label: "Library", Type: "string", Max: 63},
			{Name: "label", Label: "Token label", Type: "string", Max: 100},
		},
		Approve: func(ctx context.Context, c oauthas.Caller, req oauthas.DeviceRequest, form map[string]any) error {
			if !c.Person {
				return errPersonOnly
			}
			return creds.ApproveDevice(ctx, c.AccountID, service.DeviceLibrary(req.Hints, form))
		},
		Issue: func(ctx context.Context, tx *sql.Tx, req oauthas.DeviceRequest) (string, time.Duration, map[string]any, error) {
			if req.ApprovedBy == nil {
				return "", 0, nil, errPersonOnly
			}
			lbl, _ := req.Decision["label"].(string)
			lib := service.DeviceLibrary(req.Hints, req.Decision)
			plain, ttl, err := creds.IssueDevice(ctx, tx, *req.ApprovedBy, lib, lbl)
			if err != nil {
				return "", 0, nil, err
			}
			extra := map[string]any{}
			if lib != "" {
				extra["library"] = lib
			}
			return plain, ttl, extra, nil
		},
	}
}

var errPersonOnly = &httpx.Error{Code: "forbidden", Rule: "person-required", Detail: "Only a signed-in person may approve a script.",
	Suggestion: "open the link in a browser and sign in"}

// bodyLimits are the chain's per-path body limits: archives and file batches, and MCP requests.
func bodyLimits(l settings.Limits) map[string]int64 {
	out := rest.BodyLimits(l)
	out["/p/"] = 4 << 20
	return out
}

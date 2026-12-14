// Package mcp is CodeAtlas's MCP endpoint: one OAuth-protected resource per project at /p/{slug}/mcp, served
// statelessly through the kit's mcpx. Tools act with exactly the caller's rights in that project's scope.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Nyv3n/webmcp-kit/auth/oauthas"
	"github.com/Nyv3n/webmcp-kit/httpx"
	"github.com/Nyv3n/webmcp-kit/mcpx"

	"codeatlas/internal/service"
	"codeatlas/internal/settings"
)

// Pattern is the mux pattern of the endpoint.
const Pattern = "/p/{slug}/mcp"

// Scope is the OAuth scope agents ask for.
const Scope = "atlas"

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ResourceFor answers the protected resource at exactly /p/{slug}/mcp for every well-formed slug, whether the
// project exists or not, so the metadata tells nobody which projects exist; the project is checked when a tool
// runs.
func ResourceFor(path string) (oauthas.Resource, bool) {
	rest, ok := strings.CutPrefix(path, "/p/")
	if !ok {
		return oauthas.Resource{}, false
	}
	slug, ok := strings.CutSuffix(rest, "/mcp")
	if !ok || !slugRe.MatchString(slug) {
		return oauthas.Resource{}, false
	}
	return oauthas.Resource{Path: path, Name: "CodeAtlas project " + slug, Scopes: []string{Scope}}, true
}

// Server is the MCP endpoint of every project.
type Server struct {
	R         *service.Retrieval
	PublicURL string
	Limits    settings.Limits
	// Display names a language and version for people ("Java 17").
	Display func(lang, version string) string
	// Verify turns the request's bearer into the chain's principal (the kit's handlers.MCPVerify).
	Verify func(ctx context.Context, bearer string) (any, error)
}

// generic is what a connection without a usable project is told.
const generic = "CodeAtlas: connect to a project's address (/p/<project>/mcp) to use it."

// Handler serves /p/{slug}/mcp; the kit chain has already authenticated the caller for this project's resource.
func (s *Server) Handler() http.Handler {
	return mcpx.Handler(s.newServer, mcpx.Options{ResourcePath: Pattern,
		ResourceMetadataURL: s.PublicURL + "/.well-known/oauth-protected-resource", Verify: s.Verify})
}

// session is one request's caller and the tools acting for it.
type session struct {
	r         *service.Retrieval
	caller    service.Caller
	ok        bool
	publicURL string
	limits    settings.Limits
}

func (s *Server) newServer(r *http.Request, principal any) *sdk.Server {
	ss := &session{r: s.R, publicURL: s.PublicURL, limits: s.Limits}
	instructions := generic
	if p, ok := principal.(httpx.Principal); ok && p != nil && (p.Kind == httpx.KindAgent || p.Kind == httpx.KindApp) {
		if project, err := s.R.ProjectOf(r.Context(), p.AccountID, r.PathValue("slug")); err == nil {
			ss.caller, ss.ok = service.Caller{AccountID: p.AccountID, ProjectID: project, Channel: "mcp"}, true
			if conn, err := s.R.Connection(r.Context(), ss.caller); err == nil {
				instructions = ConnectionText(conn, s.Display)
			}
		}
	}
	srv := sdk.NewServer(&sdk.Implementation{Name: "codeatlas"}, &sdk.ServerOptions{Instructions: instructions,
		Capabilities: &sdk.ServerCapabilities{}, // tools and prompts only; no logging
		// every answer depends on who asks: shared caches must not keep it
		SetCacheable: func(_ context.Context, _ sdk.Request, c *sdk.Cacheable) { c.CacheScope = "private" }})
	tools := ss.tools()
	for _, d := range toolDefs {
		t := &sdk.Tool{Name: d.name, Description: d.description, InputSchema: json.RawMessage(d.input)}
		if d.output != "" {
			t.OutputSchema = json.RawMessage(d.output)
		}
		h, structured := tools[d.name], d.output != ""
		srv.AddTool(t, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			if !ss.ok {
				return toolError(service.ErrNoScope), nil
			}
			a := parseArgs(req.Params.Arguments)
			var v any
			err := a.err
			if err == nil {
				v, err = h(ctx, &a)
			}
			var bad *argError
			switch {
			case err == nil:
				return result(v, structured)
			case errors.Is(err, service.ErrNoScope), errors.As(err, &bad):
				// a project the member may no longer use and argument problems are tool errors the agent reads
				return toolError(err), nil
			}
			return nil, err
		})
	}
	prompt := &sdk.Prompt{Name: "index-library", Description: "Write a local script that indexes a library into CodeAtlas",
		Arguments: []*sdk.PromptArgument{}}
	srv.AddPrompt(prompt, func(context.Context, *sdk.GetPromptRequest) (*sdk.GetPromptResult, error) {
		return &sdk.GetPromptResult{Description: prompt.Description, Messages: []*sdk.PromptMessage{
			{Role: "user", Content: &sdk.TextContent{Text: IndexingGuide(s.PublicURL, s.Limits)}}}}, nil
	})
	return srv
}

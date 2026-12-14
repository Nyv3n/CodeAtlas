// Package mcp is CodeAtlas's MCP endpoint: one OAuth-protected resource per project at /p/{slug}/mcp, served
// statelessly through the kit's mcpx. Tools act with exactly the caller's rights in that project's scope.
package mcp

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Nyv3n/webmcp-kit/auth/oauthas"
	"github.com/Nyv3n/webmcp-kit/mcpx"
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

// Builder builds the MCP server of one request.
type Builder func(r *http.Request, principal any) *sdk.Server

// Handler is the endpoint; the kit chain has already authenticated the caller for this project's resource.
func Handler(publicURL string, build Builder, verify func(ctx context.Context, bearer string) (any, error)) http.Handler {
	return mcpx.Handler(build, mcpx.Options{ResourcePath: Pattern,
		ResourceMetadataURL: publicURL + "/.well-known/oauth-protected-resource", Verify: verify})
}

// NewServer builds the MCP server for one request: CodeAtlas's instructions and its tools for the project in the
// path, acting for principal.
func NewServer(r *http.Request, principal any) *sdk.Server {
	_ = r
	_ = principal
	return sdk.NewServer(&sdk.Implementation{Name: "codeatlas", Version: "2"}, &sdk.ServerOptions{
		Instructions: mcpx.Instructions("CodeAtlas: search the source of your team's libraries before writing code.",
			"Search before you write code that uses a library of this project."),
	})
}

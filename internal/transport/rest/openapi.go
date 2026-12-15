package rest

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Nyv3n/webmcp-kit/httpx"
)

// Access levels of an operation (x-access). Library and project levels are decided per resource from stored rights;
// an operation on something the caller may not see answers 404 as if it did not exist.
const (
	accessPublic     = "public"                // no credentials
	accessSignedIn   = "signed-in"             // any signed-in person (session cookie, CSRF on changes)
	accessReader     = "library-reader"        // who may read the library
	accessMaintainer = "library-maintainer"    // who may index into and describe the library
	accessManager    = "library-manager"       // the library's owner and administrators
	accessMember     = "project-member"        // the project's owner and the members it is shared with
	accessOwner      = "project-owner"         // the project's owner
	accessAdmin      = "admin"                 // administrators
	accessIndexing   = "indexing-token"        // an indexing token (scripts)
	accessConnection = "connection-credential" // a connection credential of the project in the path (editor hook)
)

type routeDoc struct{ summary, access string }

// routeDocs documents every /api/v1 route. The document is generated from the registered routes plus this table:
// a route served without an entry appears without summary, which the contract test rejects. Routes of a mounted
// subtree (the kit's allow-list handler) are listed here and described under that subtree.
var routeDocs = map[string]routeDoc{
	"GET /api/v1/healthz":      {"Liveness", accessPublic},
	"GET /api/v1/readyz":       {"Readiness: database reachable and model loaded", accessPublic},
	"GET /api/v1/openapi.json": {"This OpenAPI document", accessSignedIn},
	"GET /api/v1/me":           {"The signed-in person and the CSRF token for changes", accessSignedIn},

	"GET /api/v1/allowlist":                                          {"Allow-list entries", accessAdmin},
	"POST /api/v1/allowlist":                                         {"Allow an email address to sign in", accessAdmin},
	"GET /api/v1/allowlist/{email}/impact":                           {"What removing an address ends: sessions, agents, credentials", accessAdmin},
	"DELETE /api/v1/allowlist/{email}":                               {"Remove an address; ends its sessions and agent access at once", accessAdmin},
	"POST /api/v1/allowlist/{email}/binding-reset":                   {"Let an address sign in with a new provider account", accessAdmin},
	"PATCH /api/v1/accounts/{id}":                                    {"Change an account's role", accessAdmin},
	"GET /api/v1/audit":                                              {"Audit entries, newest first (cursor, filters)", accessAdmin},
	"GET /api/v1/members":                                            {"Members by name or email (?q=), to grant or share with", accessSignedIn},
	"GET /api/v1/languages":                                          {"Supported languages and their versions (new languages come with a parser in a new build)", accessSignedIn},
	"GET /api/v1/admin/libraries":                                    {"Every library with owner and visibility", accessAdmin},
	"GET /api/v1/admin/usage":                                        {"Request counts per member and per tool for the last days (?days=1..90, default 7); no request content", accessAdmin},
	"POST /api/v1/admin/libraries/{id}/visibility":                   {"Make a library private or global", accessAdmin},
	"POST /api/v1/admin/libraries/{id}/owner":                        {"Hand a library to another member", accessAdmin},
	"GET /api/v1/libraries":                                          {"Libraries you may read", accessSignedIn},
	"POST /api/v1/libraries":                                         {"Create a library; you become its owner", accessSignedIn},
	"GET /api/v1/libraries/{id}":                                     {"Library detail with your rights", accessReader},
	"PATCH /api/v1/libraries/{id}":                                   {"Rename a library", accessManager},
	"GET /api/v1/libraries/{id}/name-check":                          {"Check a new name before renaming (what the rename would answer; writes nothing)", accessManager},
	"DELETE /api/v1/libraries/{id}":                                  {"Delete a library with its releases, notes and descriptions", accessManager},
	"GET /api/v1/libraries/{id}/releases":                            {"Indexed releases, oldest first", accessReader},
	"PATCH /api/v1/libraries/{id}/releases/{version}":                {"Set a release's language version", accessMaintainer},
	"DELETE /api/v1/libraries/{id}/releases/{version}":               {"Delete a release", accessMaintainer},
	"GET /api/v1/libraries/{id}/grants":                              {"Who may read or maintain a library", accessManager},
	"PUT /api/v1/libraries/{id}/grants/{member}":                     {"Grant a member read or maintain", accessManager},
	"DELETE /api/v1/libraries/{id}/grants/{member}":                  {"Take a member's grant away", accessManager},
	"GET /api/v1/projects":                                           {"Your projects and those shared with you", accessSignedIn},
	"POST /api/v1/projects":                                          {"Create a project; you become its owner", accessSignedIn},
	"GET /api/v1/projects/{id}":                                      {"Project detail with its libraries and members", accessMember},
	"PATCH /api/v1/projects/{id}":                                    {"Rename a project or change its language and version", accessOwner},
	"DELETE /api/v1/projects/{id}":                                   {"Delete a project and its connection credentials", accessOwner},
	"PUT /api/v1/projects/{id}/libraries/{library}":                  {"Add a library you may read under an alias, optionally pinned", accessOwner},
	"DELETE /api/v1/projects/{id}/libraries/{library}":               {"Remove a library from a project", accessOwner},
	"PUT /api/v1/projects/{id}/members/{member}":                     {"Share a project with a member", accessOwner},
	"DELETE /api/v1/projects/{id}/members/{member}":                  {"Stop sharing (the owner), or leave (the member)", accessMember},
	"GET /api/v1/projects/{id}/credentials":                          {"Your connection credentials for a project", accessMember},
	"POST /api/v1/projects/{id}/credentials":                         {"Issue a connection credential (secret shown once)", accessMember},
	"GET /api/v1/projects/{id}/outcomes":                             {"What came of your searches in a project: reuse rate, strong results used, rejections", accessMember},
	"GET /api/v1/indexing-tokens":                                    {"Your indexing tokens", accessSignedIn},
	"POST /api/v1/indexing-tokens":                                   {"Issue an indexing token for libraries you maintain (secret shown once)", accessSignedIn},
	"DELETE /api/v1/credentials/{id}":                                {"Revoke one of your credentials", accessSignedIn},
	"GET /api/v1/oauth/request":                                      {"Validate an agent's authorization request (consent page)", accessSignedIn},
	"POST /api/v1/oauth/approve":                                     {"Approve an agent's authorization request", accessSignedIn},
	"POST /api/v1/oauth/deny":                                        {"Deny an agent's authorization request", accessSignedIn},
	"GET /api/v1/agents":                                             {"Your approved agents", accessSignedIn},
	"DELETE /api/v1/agents/{id}":                                     {"Revoke an agent", accessSignedIn},
	"GET /api/v1/index/libraries":                                    {"Libraries this indexing token may index", accessIndexing},
	"POST /api/v1/index/libraries/{name}/releases/{version}/archive": {"Index a release from a zip or tar.gz (202 with a job; replaces the release)", accessIndexing},
	"POST /api/v1/index/libraries/{name}/releases/{version}/files":   {"Add, change or delete single files of a release", accessIndexing},
	"DELETE /api/v1/index/libraries/{name}/releases/{version}":       {"Delete a release", accessIndexing},
	"GET /api/v1/index/jobs/{id}":                                    {"Status of a job this token started", accessIndexing},
	"GET /api/v1/index/libraries/{name}/undescribed":                 {"Entries without a description (limit, cursor)", accessIndexing},
	"POST /api/v1/index/libraries/{name}/descriptions":               {"Store descriptions by entry key and content hash", accessIndexing},
	"POST /api/v1/libraries/{id}/releases/{version}/archive":         {"Upload a release as a zip or tar.gz (202 with a job)", accessMaintainer},
	"POST /api/v1/hook/p/{slug}/file":                                {"Editor hook: index and check a written file in your working copy (Claude Code hook output)", accessConnection},
	"PUT /api/v1/libraries/{id}/source-link":                         {"Link a repository on a permitted Git host with an access token (never shown again)", accessManager},
	"DELETE /api/v1/libraries/{id}/source-link":                      {"Unlink the repository", accessManager},
	"POST /api/v1/libraries/{id}/fetch":                              {"Fetch a ref of the linked repository as a release (202 with a job)", accessMaintainer},
	"GET /api/v1/admin/source-hosts":                                 {"Permitted Git hosts", accessAdmin},
	"POST /api/v1/admin/source-hosts":                                {"Permit a Git host (GitHub, GitLab, Gitea/Forgejo), optionally internal", accessAdmin},
	"DELETE /api/v1/admin/source-hosts/{host}":                       {"Withdraw a Git host", accessAdmin},
	"GET /api/v1/jobs/{id}":                                          {"An indexing job: yours, or of a library you maintain", accessSignedIn},
	"GET /api/v1/device/{code}":                                      {"A script's pending sign-in: what it asks for", accessSignedIn},
	"POST /api/v1/device/{code}/approve":                             {"Approve a script's sign-in (an indexing token for a library you maintain)", accessSignedIn},
	"POST /api/v1/device/{code}/deny":                                {"Deny a script's sign-in", accessSignedIn},
	"GET /api/v1/scope":                                              {"The scope (?project=): its libraries with their releases", accessSignedIn},
	"GET /api/v1/tree":                                               {"Packages and top-level types of the scope (?project=&library=)", accessSignedIn},
	"GET /api/v1/entry":                                              {"A type's outline or a member's detail (?project=&fqn=)", accessSignedIn},
	"GET /api/v1/file":                                               {"One source file of a release in scope (?project=&library=alias@version&path=)", accessSignedIn},
	"POST /api/v1/search":                                            {"Search the scope with each result's ranking explained", accessSignedIn},
	"POST /api/v1/check":                                             {"Check code against the scope", accessSignedIn},
	"GET /api/v1/diff":                                               {"API changes of a library between two releases", accessSignedIn},
	"GET /api/v1/history":                                            {"An entry's history across releases", accessSignedIn},
	"GET /api/v1/notes":                                              {"Notes on an entry", accessSignedIn},
	"POST /api/v1/notes":                                             {"Add a note to an entry of a library you may read", accessSignedIn},
	"DELETE /api/v1/notes/{id}":                                      {"Delete a note (its author or the library's manager)", accessReader},
	"GET /api/v1/requests":                                           {"Your own request history, newest first (cursor)", accessSignedIn},
}

var pathParam = regexp.MustCompile(`\{([^}.]+)(\.\.\.)?\}`)

// OpenAPI serves the document for the routes registered on mux (built at the first request, after registration).
func OpenAPI(mux *http.ServeMux) http.HandlerFunc {
	var once sync.Once
	var doc map[string]any
	return func(w http.ResponseWriter, _ *http.Request) {
		once.Do(func() { doc = buildOpenAPI(httpx.Routes(mux)) })
		httpx.WriteJSON(w, http.StatusOK, doc)
	}
}

func buildOpenAPI(routes []httpx.Route) map[string]any {
	ops := map[string]string{} // "METHOD path" → path
	for _, r := range routes {
		if !strings.HasPrefix(r.Pattern, "/api/v1/") || r.Pattern == "/api/v1/" {
			continue
		}
		if r.Method != "" {
			ops[r.Method+" "+r.Pattern] = r.Pattern
			continue
		}
		for key := range routeDocs { // a mounted subtree: the documented operations inside it
			_, path, _ := strings.Cut(key, " ")
			if path == r.Pattern || strings.HasSuffix(r.Pattern, "/") && strings.HasPrefix(path, r.Pattern) {
				ops[key] = path
			}
		}
	}
	keys := make([]string, 0, len(ops))
	for k := range ops {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	paths := map[string]any{}
	for _, key := range keys {
		method, path, _ := strings.Cut(key, " ")
		d := routeDocs[key]
		op := map[string]any{"summary": d.summary, "x-access": d.access, "responses": map[string]any{
			"default": map[string]any{"description": "JSON answer, or an RFC 9457 problem (application/problem+json)"}}}
		if d.access != accessPublic {
			op["security"] = []any{map[string]any{securityOf(d.access): []any{}}}
		}
		found := pathParam.FindAllStringSubmatch(path, -1)
		params := make([]any, 0, len(found))
		for _, m := range found {
			params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		item, _ := paths[path].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[path] = item
		}
		item[strings.ToLower(method)] = op
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "CodeAtlas", "version": "v1",
			"description": "The web interface's API. Lists answer {\"items\": [...], \"next_cursor\": ...}; errors are RFC 9457 problems."},
		"paths": paths,
		"components": map[string]any{"securitySchemes": map[string]any{
			"session":    map[string]any{"type": "apiKey", "in": "cookie", "name": "__Host-atlas_session", "description": "Signed-in person; changes need Origin and X-CSRF-Token from GET /api/v1/me"},
			"indexing":   map[string]any{"type": "http", "scheme": "bearer", "description": "Indexing token (cai_...)"},
			"connection": map[string]any{"type": "http", "scheme": "bearer", "description": "Connection credential of the project (cac_...)"},
		}},
	}
}

func securityOf(access string) string {
	switch access {
	case accessIndexing:
		return "indexing"
	case accessConnection:
		return "connection"
	}
	return "session"
}

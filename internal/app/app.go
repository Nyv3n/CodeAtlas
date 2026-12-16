// Package app wires CodeAtlas together: settings, credentials, logging, keys, the database, the kit's sign-in,
// allow-list, sessions and audit, the HTTP chain and CodeAtlas's own routes. cmd/codeatlas and the integration
// tests build the same App.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Nyv3n/webmcp-kit/audit"
	"github.com/Nyv3n/webmcp-kit/auth/allowlist"
	"github.com/Nyv3n/webmcp-kit/auth/breakglass"
	"github.com/Nyv3n/webmcp-kit/auth/handlers"
	"github.com/Nyv3n/webmcp-kit/auth/oauthas"
	"github.com/Nyv3n/webmcp-kit/auth/oidc"
	"github.com/Nyv3n/webmcp-kit/auth/secretbox"
	"github.com/Nyv3n/webmcp-kit/auth/session"
	"github.com/Nyv3n/webmcp-kit/auth/token"
	"github.com/Nyv3n/webmcp-kit/httpx"
	"github.com/Nyv3n/webmcp-kit/logx"
	"github.com/Nyv3n/webmcp-kit/sqlitex"
	"github.com/Nyv3n/webmcp-kit/sqlitex/store"
	"github.com/Nyv3n/webmcp-kit/templates"
	"github.com/Nyv3n/webmcp-kit/webassets"

	"codeatlas/internal/domain"
	"codeatlas/internal/embed"
	"codeatlas/internal/index"
	"codeatlas/internal/search"
	"codeatlas/internal/service"
	"codeatlas/internal/settings"
	"codeatlas/internal/storage/sqlite"
	atlasmcp "codeatlas/internal/transport/mcp"
	"codeatlas/internal/transport/rest"
	"codeatlas/internal/transport/web"
)

// CodeAtlas's credential kinds beyond the kit's.
const (
	KindConnection = service.KindConnection
	KindIndexing   = service.KindIndexing
)

// Prefixes are the credential prefixes of every kind (shown once, stored as hashes, redacted in logs).
var Prefixes = map[token.Kind]string{
	token.KindSession: "cas_", token.KindOAuthAccess: "caa_", token.KindOAuthRefresh: "car_",
	token.KindOAuthCode: "cao_", token.KindDeviceCode: "cad_", KindConnection: "cac_", KindIndexing: "cai_",
}

// Brand is CodeAtlas's name, logo and lead for the server-rendered pages (the web interface draws the same).
var Brand = templates.Brand{
	Name: "CodeAtlas",
	Logo: webassets.Icon{Shapes: []webassets.Shape{
		{Tag: "circle", Attrs: map[string]string{"cx": "12", "cy": "12", "r": "9"}},
		{Tag: "path", Attrs: map[string]string{"d": "M3 12h18"}},
		{Tag: "path", Attrs: map[string]string{"d": "M12 3a14 14 0 0 1 0 18a14 14 0 0 1 0-18"}},
	}},
	Lead: "Search the source of your team’s libraries before writing code, for you and your agents.",
}

// Options are what differs between the service and its tests.
type Options struct {
	// Log receives the JSON log (default io.Discard).
	Log io.Writer
	// Web is the built web interface (nil: the fallback page).
	Web fs.FS
	// Ready are extra readiness probes (e.g. the embedding model); the database is always probed.
	Ready []func(context.Context) error
	// Now is the clock (default time.Now).
	Now func() time.Time
	// Embedder is the text model, for descriptions and plain-language requests; CodeEmbedder the code model, for
	// method bodies, code sketches and requests against bodies. Without one, its channels are left out.
	Embedder, CodeEmbedder embed.Embedder
	// ForgeClient replaces the egress-guarded client for Git hosts (tests only; nil in the service).
	ForgeClient *http.Client
}

// App is the wired service.
type App struct {
	Handler http.Handler    // the complete handler: the kit chain around Mux
	Mux     *http.ServeMux  // every route, for the public-route check
	DB      *sqlitex.DB     //
	Tokens  *token.Registry //
	Allow   *allowlist.Service
	Audit   *audit.Log
	Log     *slog.Logger
	Jobs    *service.Jobs
	// Config is the effective configuration the service was built with.
	Config settings.Config
	now    func() time.Time
	creds  *service.Credentials
	house  *service.Housekeeping
	stop   context.CancelFunc
	done   chan struct{}
}

// HousekeepingInterval is how often data past its retention is deleted.
const HousekeepingInterval = time.Hour

// Housekeep deletes everything past its retention once (it also runs at start and every HousekeepingInterval).
func (a *App) Housekeep(ctx context.Context) error { return a.house.Run(ctx) }

// Close stops the indexing workers and closes the database.
func (a *App) Close() error {
	if a.stop != nil {
		a.stop()
		<-a.done
		a.stop = nil
	}
	if a.Jobs != nil {
		a.Jobs.Close()
	}
	return a.DB.Close()
}

// Public are CodeAtlas's own routes that answer without credentials, on top of the kit's fixed list (which has the
// shell and the kit's files): the shell's built assets and the editor hook's two scripts (no data).
var Public = []httpx.Route{{Method: "GET", Pattern: "/assets/"}, {Method: "GET", Pattern: "/hook/"}}

// Build wires the service and starts its indexing workers. The caller calls App.Close.
func Build(ctx context.Context, c settings.Config, o Options) (*App, error) {
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	k := c.Kit
	reg, err := token.NewRegistry(Prefixes)
	if err != nil {
		return nil, err
	}
	log := logx.New(o.Log, k.LogLevel, logx.NewRedactor(reg.RedactPattern(), []string{k.OIDC.ClientSecret, k.AdminToken}, !k.LogEmails))
	box, err := secretbox.OpenKeyFile(k.SecretKeyFile, true)
	if err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(k.DataDir, sqlite.DBFile))
	if err != nil {
		return nil, err
	}
	a := &App{DB: db, Tokens: reg, Log: log, Config: c, now: o.Now}
	if err := a.wire(c, o, box); err != nil {
		_ = db.Close()
		return nil, err
	}
	return a, nil
}

func (a *App) wire(c settings.Config, o Options, box *secretbox.Box) error {
	k := c.Kit
	base := k.PublicURL.String()
	st := store.New(a.DB)
	a.Audit = audit.New(st.Audit, a.Log)
	sessions := session.NewManager(st.Sessions, session.Options{CookieName: "atlas", Secure: k.PublicURL.Scheme == "https",
		Idle: k.SessionIdle, Max: k.SessionMax, Tokens: a.Tokens, Now: o.Now})
	pages, err := templates.New(Brand)
	if err != nil {
		return err
	}
	favicon, err := webassets.FaviconHandler(Brand.Logo)
	if err != nil {
		return err
	}
	atlas := sqlite.NewStore(a.DB)
	catalog := &service.Catalog{St: atlas, Audit: a.Audit, Now: o.Now}
	creds := &service.Credentials{Projects: &service.Projects{Catalog: catalog, St: atlas, OutcomeDays: c.OutcomeRetentionDays}, Tokens: a.Tokens, PublicURL: base}
	a.creds = creds
	oauth, err := oauthas.New(st.OAuth, oauthas.Options{Issuer: base, ResourceFor: atlasmcp.ResourceFor,
		Scopes: []string{atlasmcp.Scope}, StaticClients: []oauthas.StaticClient{ScriptClient},
		Device: deviceOptions(creds), Tokens: a.Tokens, Box: box, Audit: a.Audit, Now: o.Now})
	if err != nil {
		return err
	}
	hooks := append([]allowlist.RevokeHook{sessions.RevokeHook()}, oauth.RevokeHooks()...)
	hooks = append(hooks, atlas.RevokeHooks(o.Now)...)
	a.Allow = allowlist.New(st.AllowList, allowlist.Options{AdminEmails: k.AdminEmails, Audit: a.Audit, Now: o.Now}, hooks...)
	bg, err := breakglass.New(k.AdminToken, k.AdminTokenDisabled)
	if err != nil {
		return err
	}
	guard := handlers.CSRFGuard(base, box)
	d := handlers.Deps{
		RP: oidc.New(oidc.Config{Issuer: k.OIDC.Issuer, ClientID: k.OIDC.ClientID, ClientSecret: k.OIDC.ClientSecret,
			RedirectURL: base + "/auth/callback", SwitchPrompt: k.OIDC.SwitchPrompt}),
		Box: box, Sessions: sessions, Allow: a.Allow, CSRF: guard, Audit: a.Audit, Pages: pages,
		Brand: Brand, PublicURL: base, Log: a.Log,
	}

	mux := http.NewServeMux()
	a.Mux = mux
	health := httpx.Health(append([]func(context.Context) error{a.DB.Ping}, o.Ready...)...)
	httpx.Handle(mux, "GET /api/v1/healthz", health)
	httpx.Handle(mux, "GET /api/v1/readyz", health)
	httpx.Handle(mux, "/auth/", handlers.SignIn(d))
	httpx.Handle(mux, "GET /api/v1/me", handlers.Me(d, func(*http.Request, allowlist.Account) map[string]any {
		return map[string]any{"public_url": base}
	}))
	al := handlers.AllowList(d)
	httpx.Handle(mux, "/api/v1/allowlist", al)
	httpx.Handle(mux, "/api/v1/allowlist/", al)
	httpx.Handle(mux, "/api/v1/accounts/", al)
	httpx.Handle(mux, "GET /api/v1/audit", audit.Handler(a.Audit))
	rest.Libraries{C: catalog}.Register(mux)
	rest.Projects{C: creds}.Register(mux)
	ix := index.DB{Tx: a.DB, R: a.DB.R}
	vectors := index.NewVectors(o.Embedder, o.CodeEmbedder)
	a.Jobs = &service.Jobs{St: atlas, Index: ix, Vectors: vectors, Limits: c.Limits, Dir: filepath.Join(k.DataDir, "jobs"),
		Log: a.Log, Now: o.Now}
	forge := &service.Forge{St: atlas, Catalog: catalog, Jobs: a.Jobs, Box: box, Client: o.ForgeClient}
	a.Jobs.Fetch = forge
	indexing := &service.Indexing{Cred: creds, Jobs: a.Jobs, Index: ix, Vectors: vectors, Now: o.Now}
	rest.Sources{C: creds, F: forge}.Register(mux)
	if err := a.Jobs.Start(context.Background(), c.IndexJobs); err != nil {
		return err
	}
	a.house = &service.Housekeeping{St: atlas, RequestDays: c.RequestRetentionDays, OutcomeDays: c.OutcomeRetentionDays, Log: a.Log, Now: o.Now,
		Kit: []func(context.Context) error{
			func(ctx context.Context) error {
				return a.Audit.Sweep(ctx, time.Duration(k.AuditRetentionDays)*24*time.Hour)
			},
			sessions.Sweep,
			func(ctx context.Context) error { return st.OAuth.DeleteExpired(ctx, o.Now()) },
		}}
	hctx, stop := context.WithCancel(context.Background())
	a.stop, a.done = stop, make(chan struct{})
	go func() {
		defer close(a.done)
		// vectors an older version made, or that a stopped job left out, are made in the background
		var stale sync.WaitGroup
		stale.Go(func() {
			index.EmbedStale(hctx, ix, vectors, func(lib int64, n int, err error) {
				if err != nil {
					a.Log.Error("making missing vectors failed", "library", lib, "error", err.Error())
					return
				}
				a.Log.Info("made missing vectors", "library", lib, "entries", n)
			})
		})
		a.house.Every(hctx, HousekeepingInterval)
		stale.Wait()
	}()
	rest.Index{C: creds, Ix: indexing, Limits: c.Limits}.Register(mux)
	rest.Uploads{C: creds, Ix: indexing}.Register(mux)
	rest.RegisterFallback(mux)
	oauth.Routes(mux)
	oauth.API(mux, handlers.OAuthCaller)
	engine := search.New(a.DB.R, vectors)
	engine.CommonWordShare = float64(c.Search.CommonWordPercent) / 100
	engine.SketchTokens = c.Search.SketchTokens
	engine.SetRequestCache(c.Search.VectorCacheMB << 20)
	retrieval := &service.Retrieval{St: atlas, Engine: engine,
		Index: index.DB{Tx: a.DB, R: a.DB.R}, Vectors: vectors, Limits: c.Limits, Now: o.Now,
		Scope: func(ctx context.Context, m domain.Member, project int64) (search.Scope, error) {
			if project == 0 {
				return atlas.ReadableScope(ctx, m)
			}
			return atlas.ProjectScope(ctx, m, project)
		}}
	rest.Retrieval{R: retrieval, St: atlas, M: creds}.Register(mux)
	rest.Hook{R: retrieval, FileMB: c.Limits.FileMB}.Register(mux)
	mcpSrv := &atlasmcp.Server{R: retrieval, PublicURL: base, Limits: c.Limits, Display: index.Display, Verify: handlers.MCPVerify}
	httpx.Handle(mux, atlasmcp.Pattern, mcpSrv.Handler())
	shell := web.Handler(o.Web)
	httpx.Handle(mux, "GET /{$}", shell)
	httpx.Handle(mux, "GET /assets/", shell)
	httpx.Handle(mux, "GET /hook/", web.HookScripts())
	httpx.Handle(mux, "GET /_kit/", webassets.Handler())
	httpx.Handle(mux, "GET "+webassets.FaviconPath, favicon)
	httpx.Handle(mux, "GET "+webassets.FaviconICOPath, favicon)

	a.Handler = httpx.Chain(httpx.Options{
		Log: a.Log, PublicURL: k.PublicURL, Hosted: k.Hosted, TrustedProxies: k.TrustedProxies,
		Limits: httpx.Limits{PerRoute: bodyLimits(c.Limits)},
		Rate:   httpx.RateOptions{PerSecond: k.RateLimit, Burst: k.RateBurst, StrictPerMinute: k.RateStrict},
		Auth: handlers.NewAuthenticator(handlers.AuthOptions{Sessions: sessions, Allow: a.Allow, Tokens: a.Tokens,
			BreakGlass: bg, OAuth: oauth, Audit: a.Audit,
			AppBearer: func(r *http.Request, kind token.Kind, hash [32]byte) (httpx.Principal, error) {
				return creds.Authenticate(r.Context(), r.URL.Path, kind, hash)
			},
			AppBearerAt: func(r *http.Request, kind token.Kind) bool {
				return kind == KindConnection && strings.HasPrefix(r.URL.Path, "/p/")
			}}),
		BearerChallenge: oauth.Challenge,
		CSRF:            guard,
		Audit:           a.Audit,
		Public:          Public,
		SignInRedirect:  []httpx.Route{{Method: "GET", Pattern: "/device"}}, // the link a script prints: sign in, then approve
		CacheShell:      func(r *http.Request) bool { return r.URL.Path == "/" },
		CacheAssets:     func(r *http.Request) bool { return len(r.URL.Path) > 8 && r.URL.Path[:8] == "/assets/" },
		Now:             o.Now,
	}, mux)
	return nil
}

// Seeder creates what the conformance suite cannot create through the API.
type Seeder struct{ A *App }

// AllowList puts email on the allow-list; with admin, its account becomes an admin if it exists.
func (s Seeder) AllowList(email string, admin bool) error {
	ctx := context.Background()
	if _, err := s.A.Allow.Add(ctx, allowlist.Actor{Label: "seed"}, email, "", ""); err != nil && !errors.Is(err, allowlist.ErrAlreadyListed) {
		return err
	}
	if !admin {
		return nil
	}
	var id int64
	err := s.A.DB.R.QueryRowContext(ctx, "SELECT id FROM account WHERE email = ?", email).Scan(&id)
	if err != nil {
		return nil //nolint:nilerr // no account yet: admins in ATLAS_ADMIN_EMAILS are promoted at first sign-in
	}
	return s.A.Allow.SetAdmin(ctx, allowlist.Actor{Label: "seed"}, id, true)
}

// member is the active member with email.
func (s Seeder) member(ctx context.Context, email string) (domain.Member, error) {
	var id int64
	if err := s.A.DB.R.QueryRowContext(ctx, "SELECT id FROM account WHERE email = ?", email).Scan(&id); err != nil {
		return domain.Member{}, fmt.Errorf("app: no account for %s: %w", email, err)
	}
	return s.A.creds.Member(ctx, id)
}

// AppCredential issues an indexing token (for every library the person may index) to the account with email.
func (s Seeder) AppCredential(kind token.Kind, email string) (string, error) {
	if kind != KindIndexing {
		return "", fmt.Errorf("app: the seeder issues %s credentials only", KindIndexing)
	}
	ctx := context.Background()
	m, err := s.member(ctx, email)
	if err != nil {
		return "", err
	}
	is, err := s.A.creds.IssueIndexing(ctx, m, nil, "conformance", nil)
	return is.Secret, err
}

// Resource creates a project owned by the person with email and returns its agent address (/p/{slug}/mcp), the
// protected resource the person's agents may use.
func (s Seeder) Resource(email string) (string, error) {
	ctx := context.Background()
	m, err := s.member(ctx, email)
	if err != nil {
		return "", err
	}
	pr, err := s.A.creds.Create(ctx, m, "conformance", "java", nil)
	if err != nil {
		return "", err
	}
	return "/p/" + pr.Slug + "/mcp", nil
}

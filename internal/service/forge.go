package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Nyv3n/webmcp-kit/audit"
	"github.com/Nyv3n/webmcp-kit/auth/secretbox"
	"github.com/Nyv3n/webmcp-kit/egress"
	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
)

// Fetching a repository from a Git host through its archive interface. The service holds no Git implementation: a
// linked repository is downloaded as an archive over HTTPS from GitHub, GitLab or Gitea/Forgejo (cloud or
// self-hosted) with the access token the library's manager entered, then read like an uploaded archive. Requests go
// through the kit's egress guard: only administrator-permitted hosts (and their companions), private addresses only
// for hosts marked internal, redirects followed by hand and checked again, the token sent only to the host the
// request started at.

// ForgeStore persists permitted hosts and source links.
type ForgeStore interface {
	InTx(ctx context.Context, f func(*sql.Tx) error) error
	SourceHosts(ctx context.Context) ([]domain.SourceHost, error)
	SourceHost(ctx context.Context, host string) (domain.SourceHost, error)
	PutSourceHost(ctx context.Context, tx *sql.Tx, h domain.SourceHost, by int64) error
	DeleteSourceHost(ctx context.Context, tx *sql.Tx, host string) (bool, error)
	PutSourceLink(ctx context.Context, tx *sql.Tx, library int64, url string, sealed []byte, account, at int64) error
	DeleteSourceLink(ctx context.Context, tx *sql.Tx, library int64) (bool, error)
	SourceLinkSecret(ctx context.Context, library int64) (domain.SourceLink, error)
	RecordFetch(ctx context.Context, library int64, status string, at int64) error
}

// Forge links libraries to repositories and fetches them.
type Forge struct {
	St      ForgeStore
	Catalog *Catalog
	Jobs    *Jobs
	Box     *secretbox.Box
	Client  *http.Client // nil: the kit's egress client with Policy
}

// companionOf are hosts a permitted host hands archive requests to.
var companionOf = map[string]string{"api.github.com": "github.com", "codeload.github.com": "github.com"}

const (
	sealContext  = "codeatlas/source-link"
	maxRedirects = 3
)

var (
	refPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+-]{0,199}$`)
	partPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	hostPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// Policy is the egress policy: permitted hosts and their companions; internal hosts may use private addresses.
func (f *Forge) Policy() egress.Policy {
	return egress.Policy{Timeout: 10 * time.Minute, Allow: func(host string) (bool, bool) {
		host = strings.ToLower(host)
		if owner, ok := companionOf[host]; ok {
			host = owner
		}
		h, err := f.St.SourceHost(context.Background(), host)
		if err != nil {
			return false, false
		}
		return true, h.Internal
	}}
}

func (f *Forge) client() *http.Client {
	if f.Client != nil {
		return f.Client
	}
	return egress.Client(f.Policy())
}

// Repo is a repository on a permitted host.
type Repo struct {
	Host, Platform string
	Path           string // owner/repo (GitLab: may have sub-groups)
}

// URL is the repository's address.
func (r Repo) URL() string { return "https://" + r.Host + "/" + r.Path }

func linkInvalid(field, detail, suggestion string) *httpx.Error {
	return &httpx.Error{Code: "bad-request", Field: field, Rule: "source-link", Detail: detail, Suggestion: suggestion}
}

// ParseRepoURL reads a repository address on a permitted host, e.g. https://github.com/acme/tools(.git).
func (f *Forge) ParseRepoURL(ctx context.Context, raw string) (Repo, error) {
	shape := linkInvalid("url", "The repository address must look like https://host/owner/repository (no credentials in it).",
		"copy the address from the repository's page")
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
		return Repo{}, shape
	}
	host := strings.ToLower(u.Hostname())
	h, err := f.St.SourceHost(ctx, host)
	if _, companion := companionOf[host]; errors.Is(err, domain.ErrNotFound) || companion {
		return Repo{}, linkInvalid("url", host+" is not a permitted source host.", "an administrator can add it")
	}
	if err != nil {
		return Repo{}, err
	}
	p := strings.TrimSuffix(strings.TrimSuffix(u.EscapedPath(), "/"), ".git")
	var parts []string
	for _, x := range strings.Split(p, "/") {
		if x != "" {
			parts = append(parts, x)
		}
	}
	if len(parts) < 2 || h.Platform != "gitlab" && len(parts) != 2 || len(parts) > 8 ||
		slices.ContainsFunc(parts, func(x string) bool { return !partPattern.MatchString(x) || strings.Contains(x, "..") }) {
		return Repo{}, shape
	}
	return Repo{Host: h.Host, Platform: h.Platform, Path: strings.Join(parts, "/")}, nil
}

// CheckRef validates a branch, tag or commit id.
func CheckRef(ref string) error {
	if !refPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.HasSuffix(ref, "/") {
		return linkInvalid("ref", "ref must be a branch, tag or commit id.", "e.g. main or v1.2.0")
	}
	return nil
}

// ArchiveRequest is the URL and headers of the archive download of a ref for one platform.
func ArchiveRequest(repo Repo, ref, token string) (string, http.Header, error) {
	if err := CheckRef(ref); err != nil {
		return "", nil, err
	}
	h := http.Header{"User-Agent": {"codeatlas"}}
	switch repo.Platform {
	case "github":
		api := "https://" + repo.Host + "/api/v3"
		if repo.Host == "github.com" {
			api = "https://api.github.com"
		}
		h.Set("Authorization", "Bearer "+token)
		h.Set("Accept", "application/vnd.github+json")
		h.Set("X-GitHub-Api-Version", "2022-11-28")
		return api + "/repos/" + repo.Path + "/zipball/" + url.PathEscape(ref), h, nil
	case "gitlab":
		h.Set("PRIVATE-TOKEN", token)
		return "https://" + repo.Host + "/api/v4/projects/" + url.PathEscape(repo.Path) + "/repository/archive.zip?sha=" +
			url.QueryEscape(ref), h, nil
	case "gitea":
		h.Set("Authorization", "token "+token)
		return "https://" + repo.Host + "/api/v1/repos/" + repo.Path + "/archive/" + strings.ReplaceAll(url.PathEscape(ref), "%2F", "/") + ".zip", h, nil
	}
	return "", nil, failure("unknown platform " + repo.Platform)
}

// FetchArchive downloads the archive of a ref. Redirects are followed by hand, each checked against the permitted
// hosts again; only the first host gets the token. Messages never contain the token.
func (f *Forge) FetchArchive(ctx context.Context, repo Repo, ref, token string, maxBytes int64) ([]byte, error) {
	target, headers, err := ArchiveRequest(repo, ref, token)
	if err != nil {
		return nil, err
	}
	first, _ := url.Parse(target)
	c := f.client()
	for range maxRedirects + 1 {
		u, err := url.Parse(target)
		if err != nil {
			return nil, failure("a redirect named an address that cannot be read")
		}
		if allowed, _ := f.Policy().Allow(u.Hostname()); !allowed {
			return nil, failure("host not permitted: " + u.Hostname())
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, failure("a redirect named an address that cannot be read")
		}
		if strings.EqualFold(u.Hostname(), first.Hostname()) {
			req.Header = headers.Clone()
		} else { // a redirect target gets no credentials
			req.Header.Set("User-Agent", "codeatlas")
		}
		resp, err := c.Do(req)
		if err != nil {
			if errors.Is(err, egress.ErrRefused) {
				return nil, failure(strings.TrimPrefix(err.Error(), "egress: refused: "))
			}
			return nil, failure(repo.Host + " cannot be reached")
		}
		data, done, err := func() ([]byte, bool, error) {
			defer func() { _ = resp.Body.Close() }()
			return f.answer(resp, repo, maxBytes)
		}()
		if done || err != nil {
			return data, err
		}
		next, perr := u.Parse(resp.Header.Get("Location"))
		if perr != nil {
			return nil, failure("a redirect named an address that cannot be read")
		}
		target = next.String()
	}
	return nil, failure("too many redirects")
}

// answer reads one response: the archive, an error, or (done false) a redirect to follow.
func (f *Forge) answer(resp *http.Response, repo Repo, maxBytes int64) ([]byte, bool, error) {
	switch resp.StatusCode {
	case http.StatusOK:
		data, err := io.ReadAll(egress.Limit(resp, maxBytes))
		if errors.Is(err, egress.ErrTooLarge) {
			return nil, true, failure(fmt.Sprintf("the archive is larger than %d MB", maxBytes>>20))
		}
		if err != nil {
			return nil, true, failure(repo.Host + " broke off the download")
		}
		return data, true, nil
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if resp.Header.Get("Location") != "" {
			return nil, false, nil
		}
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, true, failure(fmt.Sprintf("%s refused the access token (HTTP %d)", repo.Host, resp.StatusCode))
	case http.StatusNotFound:
		return nil, true, failure(repo.Host + " has no such repository or ref for this token (HTTP 404)")
	}
	return nil, true, failure(fmt.Sprintf("%s answered HTTP %d", repo.Host, resp.StatusCode))
}

// Fetch downloads a library's linked repository at a ref (the git_fetch job) and records the outcome on the link.
func (f *Forge) Fetch(ctx context.Context, library int64, ref string, maxBytes int64) ([]byte, error) {
	link, err := f.St.SourceLinkSecret(ctx, library)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, failure("the library has no linked repository")
	}
	if err != nil {
		return nil, err
	}
	data, err := f.fetch(ctx, link, ref, maxBytes)
	status := "ok"
	if err != nil {
		status = err.Error()
		if len(status) > 200 {
			status = status[:200]
		}
	}
	if rerr := f.St.RecordFetch(context.WithoutCancel(ctx), library, status, f.Catalog.now()); rerr != nil && err == nil {
		err = rerr
	}
	return data, err
}

func (f *Forge) fetch(ctx context.Context, link domain.SourceLink, ref string, maxBytes int64) ([]byte, error) {
	if link.TokenSealed == nil {
		return nil, failure("the access token is gone (the person who entered it lost access): enter it again")
	}
	repo, err := f.ParseRepoURL(ctx, link.URL)
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return nil, failure(he.Detail)
		}
		return nil, err
	}
	token, err := f.Box.Open(link.TokenSealed, sealContext)
	if err != nil {
		return nil, failure("the access token cannot be read: enter it again")
	}
	return f.FetchArchive(ctx, repo, ref, string(token), maxBytes)
}

// SetLink links a library (its manager) to a repository on a permitted host with an access token, sealed at rest.
func (f *Forge) SetLink(ctx context.Context, m domain.Member, library int64, raw, token string) (map[string]any, error) {
	if _, err := f.Catalog.needManage(ctx, m, library); err != nil {
		return nil, err
	}
	repo, err := f.ParseRepoURL(ctx, raw)
	if err != nil {
		return nil, err
	}
	if len(token) < 8 || len(token) > 500 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' }) {
		return nil, linkInvalid("token", "An access token is required (8 to 500 characters, no spaces).",
			"create a read-only token on the Git host")
	}
	sealed, err := f.Box.Seal([]byte(token), sealContext)
	if err != nil {
		return nil, err
	}
	err = f.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := f.St.PutSourceLink(ctx, tx, library, repo.URL(), sealed, m.ID, f.Catalog.now()); err != nil {
			return err
		}
		return f.Catalog.record(ctx, tx, "source_link.set", library, map[string]any{"url": repo.URL()})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": repo.URL(), "platform": repo.Platform}, nil
}

// RemoveLink unlinks a library (its manager); unlinking a library without a link changes nothing.
func (f *Forge) RemoveLink(ctx context.Context, m domain.Member, library int64) error {
	if _, err := f.Catalog.needManage(ctx, m, library); err != nil {
		return err
	}
	return f.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := f.St.DeleteSourceLink(ctx, tx, library)
		if err != nil || !ok {
			return err
		}
		return f.Catalog.record(ctx, tx, "source_link.remove", library, nil)
	})
}

var errNoLink = linkInvalid("library", "This library has no linked repository.", "link one with PUT /api/v1/libraries/{id}/source-link")

// StartFetch queues a fetch of a ref as a release (maintainers); the version defaults to the ref's last part
// without a leading v.
func (f *Forge) StartFetch(ctx context.Context, m domain.Member, library int64, ref, version, lv string) (int64, error) {
	li, err := f.Catalog.needMaintain(ctx, m, library)
	if err != nil {
		return 0, err
	}
	if err := CheckRef(ref); err != nil {
		return 0, err
	}
	if version == "" {
		version = strings.TrimPrefix(ref[strings.LastIndex(ref, "/")+1:], "v")
	}
	if err := checkVersion(version); err != nil {
		return 0, err
	}
	if err := checkLanguageVersion(li.Language, lv); err != nil {
		return 0, err
	}
	link, err := f.St.SourceLinkSecret(ctx, library)
	if errors.Is(err, domain.ErrNotFound) {
		return 0, errNoLink
	}
	if err != nil {
		return 0, err
	}
	if _, err := f.ParseRepoURL(ctx, link.URL); err != nil { // the host may have been withdrawn since
		return 0, err
	}
	spec := map[string]any{"ref": ref, "channel": "git", "source_ref": ref}
	if lv != "" {
		spec["language_version"] = lv
	}
	id, err := f.Jobs.Submit(ctx, "git_fetch", library, version, spec, m.ID, nil)
	return id, jobRefusal(err)
}

// Hosts lists the permitted hosts (administrators).
func (f *Forge) Hosts(ctx context.Context, m domain.Member) ([]domain.SourceHost, error) {
	if !m.IsAdmin() {
		return nil, errAdminOnly
	}
	return f.St.SourceHosts(ctx)
}

var errNoHost = &httpx.Error{Code: "not-found", Detail: "This host is not permitted.", Suggestion: "list them with GET /api/v1/admin/source-hosts"}

// AddHost permits a Git host (administrators).
func (f *Forge) AddHost(ctx context.Context, m domain.Member, host, platform string, internal bool) (domain.SourceHost, error) {
	if !m.IsAdmin() {
		return domain.SourceHost{}, errAdminOnly
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if !hostPattern.MatchString(host) {
		return domain.SourceHost{}, invalid("host", "host-name", host, "host must be a domain name such as github.com (no scheme, path or port).", "e.g. git.example.org")
	}
	if !slices.Contains(domain.Platforms, platform) {
		return domain.SourceHost{}, invalid("platform", "platform", platform, "platform must be github, gitlab or gitea.", "gitea also covers Forgejo")
	}
	h := domain.SourceHost{Host: host, Platform: platform, Internal: internal, AddedAt: f.Catalog.now()}
	err := f.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := f.St.PutSourceHost(ctx, tx, h, m.ID); err != nil {
			return err
		}
		return f.Catalog.Audit.Record(ctx, tx, audit.Entry{Action: "source_host.add", Outcome: audit.OK, TargetType: "source_host",
			Target: host, Detail: map[string]any{"platform": platform, "internal": internal}})
	})
	return h, err
}

// RemoveHost withdraws a host (administrators); links to it stay but fetch nothing.
func (f *Forge) RemoveHost(ctx context.Context, m domain.Member, host string) error {
	if !m.IsAdmin() {
		return errAdminOnly
	}
	host = strings.ToLower(host)
	return f.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := f.St.DeleteSourceHost(ctx, tx, host)
		if err != nil {
			return err
		}
		if !ok {
			return errNoHost
		}
		return f.Catalog.Audit.Record(ctx, tx, audit.Entry{Action: "source_host.remove", Outcome: audit.OK, TargetType: "source_host", Target: host})
	})
}

package domain

import "errors"

// ErrNotFound means a thing does not exist or is not the caller's to see; the two are indistinguishable (FR-011).
var ErrNotFound = errors.New("not found")

// ErrConflict means a write collided with a uniqueness rule (a name already in use).
var ErrConflict = errors.New("conflict")

// Person is how a member appears to others.
type Person struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Candidate is a person a member search found: a member (with an account), or an allow-listed person who has not
// signed in yet (ID nil, SignedIn false), who can be granted nothing until their first sign-in creates the account.
type Candidate struct {
	ID       *int64 `json:"id"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	SignedIn bool   `json:"signed_in"`
}

// LibraryInfo is a library with its owner and creation time.
type LibraryInfo struct {
	Library
	Owner     Person
	CreatedAt int64
}

// Release is one indexed version of a library.
type Release struct {
	Version               string  `json:"version"`
	Status                string  `json:"status"`
	Entries               int     `json:"entries"`
	LanguageVersion       *string `json:"language_version"`
	LanguageVersionSource *string `json:"language_version_source"`
	Channel               string  `json:"channel"`
	SourceRef             *string `json:"source_ref"`
	IndexedAt             *int64  `json:"indexed_at"`
}

// Grant is a member's grant on a library.
type Grant struct {
	Person
	Level     GrantLevel `json:"level"`
	GrantedAt int64      `json:"granted_at"`
}

// SourceLinkInfo is what a maintainer sees of a library's Git source link (never the token).
type SourceLinkInfo struct {
	URL             string  `json:"url"`
	State           string  `json:"state"`
	LastFetchAt     *int64  `json:"last_fetch_at"`
	LastFetchStatus *string `json:"last_fetch_status"`
}

// ProjectInfo is a project with its owner, language defaults and creation time.
type ProjectInfo struct {
	Project
	Language        string
	LanguageVersion *string
	Owner           Person
	CreatedAt       int64
}

// ProjectLibrary is one library in a project, under its alias.
type ProjectLibrary struct {
	Alias     string
	Pinned    *string
	LibraryID int64
	Name      string
	Language  string
}

// Credential kinds of CodeAtlas's own credentials.
const (
	CredentialConnection = "connection"
	CredentialIndexing   = "indexing"
)

// Credential is a stored connection credential or indexing token (only its hash, never the secret).
type Credential struct {
	ID         int64   `json:"id"`
	Kind       string  `json:"kind"`
	AccountID  int64   `json:"-"`
	ProjectID  *int64  `json:"project_id"`
	LibraryID  *int64  `json:"-"`
	Library    *string `json:"library,omitempty"`
	Label      string  `json:"label"`
	Hint       string  `json:"hint"`
	Via        string  `json:"via"`
	CreatedAt  int64   `json:"created_at"`
	ExpiresAt  int64   `json:"expires_at"`
	LastUsedAt *int64  `json:"last_used_at"`
	RevokedAt  *int64  `json:"revoked_at"`
}

// Request is one logged lookup in a member's request history.
type Request struct {
	ID             int64
	At             int64
	AccountID      int64
	ProjectID      *int64
	ProjectName    string // read with the history; "" when the project is gone
	Channel, Tool  string
	Query          string
	Args           string // JSON object
	Scope          string // JSON: the libraries the request named, or null
	Verdict        *string
	BestSimilarity *float64
	NResults       int
	Results        string // JSON: compact top results
	Ms             float64
	Error          *string
}

// Read is one entry a member opened with get_symbol.
type Read struct {
	At  int64
	FQN string
}

// Outcome is what came of a search: a new entry answers it (created) or new code calls one of its results (used).
type Outcome struct {
	RequestID, AccountID, ProjectID int64
	At                              int64  // when the outcome became known
	Outcome                         string // created or used
	FQN                             string // the created or used entry
	Firm                            bool   // the query became an alias of the entry
	Detail                          string // JSON, see the search_outcomes table
	// read with the outcome: the search it belongs to
	SearchedAt           int64
	Query, Args, Verdict string
}

// Note is a hint a member attached to an entry name: stored apart from extracted facts, under its author.
type Note struct {
	ID              int64
	LibraryID       int64
	FQN, Versions   string
	Text, Author    string
	AuthorAccountID *int64
	ProjectID       *int64
	Kind            string
	CreatedAt       int64
}

// Job is bulk indexing work (an archive, a fetch from a Git host) that runs apart from lookups.
type Job struct {
	ID         int64          `json:"id"`
	Kind       string         `json:"kind"` // index, git_fetch
	LibraryID  *int64         `json:"library_id"`
	Version    string         `json:"version"`
	Status     string         `json:"status"` // queued, running, done, failed
	Progress   string         `json:"progress"`
	Counts     map[string]any `json:"counts"`
	Error      *string        `json:"error"`
	Spec       map[string]any `json:"-"`
	CreatedBy  *int64         `json:"created_by"`
	CreatedAt  int64          `json:"created_at"`
	FinishedAt *int64         `json:"finished_at"`
}

// Refusals when a job is submitted.
var (
	ErrReleaseBusy = errors.New("this release is already being indexed")
	ErrJobsFull    = errors.New("too many indexing jobs are waiting: try again in a moment")
)

// Job states.
const (
	JobQueued  = "queued"
	JobRunning = "running"
	JobDone    = "done"
	JobFailed  = "failed"
)

// SourceHost is a Git host an administrator permitted for fetching; internal hosts may resolve to private addresses.
type SourceHost struct {
	Host     string `json:"host"`
	Platform string `json:"platform"` // github, gitlab, gitea
	Internal bool   `json:"internal"`
	AddedAt  int64  `json:"added_at"`
}

// Platforms are the Git platforms a source host can be.
var Platforms = []string{"github", "gitlab", "gitea"}

// SourceLink is a library's linked repository with its sealed access token (never shown).
type SourceLink struct {
	LibraryID   int64
	URL         string
	TokenSealed []byte // nil when the person who entered it lost access
	State       string
}

// Usage is an administrator's view of request counts: per member and per tool and channel, never request content.
type Usage struct {
	Days    int           `json:"days"`
	Totals  UsageTotals   `json:"totals"`
	Members []MemberUsage `json:"members"`
	Tools   []ToolUsage   `json:"tools"`
}

// UsageTotals are the catalog's sizes.
type UsageTotals struct {
	Members   int64 `json:"members"`
	Libraries int64 `json:"libraries"`
	Releases  int64 `json:"releases"`
	Entries   int64 `json:"entries"`
	Projects  int64 `json:"projects"`
}

// MemberUsage counts one member's requests.
type MemberUsage struct {
	Email          string  `json:"email"`
	Requests       int64   `json:"requests"`
	Errors         int64   `json:"errors"`
	Searches       int64   `json:"searches"`
	NothingSimilar int64   `json:"nothing_similar"`
	AvgMS          float64 `json:"avg_ms"`
	LastAt         int64   `json:"last_at"`
}

// ToolUsage counts the requests of one tool on one channel.
type ToolUsage struct {
	Tool     string  `json:"tool"`
	Channel  string  `json:"channel"`
	Requests int64   `json:"requests"`
	AvgMS    float64 `json:"avg_ms"`
	MaxMS    float64 `json:"max_ms"`
}

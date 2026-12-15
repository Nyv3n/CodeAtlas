package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/Nyv3n/webmcp-kit/audit"
	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
)

// ProjectStore is the storage projects and credentials need, on top of the catalog's.
type ProjectStore interface {
	CatalogStore
	Project(ctx context.Context, id int64) (domain.ProjectInfo, error)
	ProjectBySlug(ctx context.Context, slug string) (domain.ProjectInfo, error)
	IsProjectMember(ctx context.Context, project, account int64) (bool, error)
	VisibleProjects(ctx context.Context, account int64) ([]domain.ProjectInfo, error)
	ProjectLibraries(ctx context.Context, project int64) ([]domain.ProjectLibrary, error)
	ReadableIDs(ctx context.Context, account int64) (map[int64]bool, error)
	ProjectMembers(ctx context.Context, project int64) ([]domain.Person, error)
	Workspace(ctx context.Context, project, account int64) (int64, error)
	Outcomes(ctx context.Context, account, project int64, limit int) ([]domain.Outcome, error)
	CreateProject(ctx context.Context, tx *sql.Tx, owner int64, name, slug, language string, lv *string, now int64) (int64, error)
	UpdateProject(ctx context.Context, tx *sql.Tx, id int64, name, language string, lv *string) error
	DeleteProject(ctx context.Context, tx *sql.Tx, id int64) error
	PutProjectLibrary(ctx context.Context, tx *sql.Tx, project, library int64, alias string, pinned *string) error
	ProjectLibraryAlias(ctx context.Context, project, library int64) (string, error)
	RemoveProjectLibrary(ctx context.Context, tx *sql.Tx, project, library int64) (bool, error)
	AddProjectMember(ctx context.Context, tx *sql.Tx, project, account, now int64) error
	RemoveProjectMember(ctx context.Context, tx *sql.Tx, project, account, now int64) (bool, error)
	CreateCredential(ctx context.Context, tx *sql.Tx, c domain.Credential, hash [32]byte) (int64, error)
	Credentials(ctx context.Context, account int64, kind string, project int64) ([]domain.Credential, error)
	Credential(ctx context.Context, id int64) (domain.Credential, error)
	CredentialByHash(ctx context.Context, hash [32]byte) (domain.Credential, error)
	RevokeCredential(ctx context.Context, tx *sql.Tx, id, now int64) (bool, error)
	TouchCredential(ctx context.Context, id, now int64) error
}

// Projects is projects as members define and share them; sharing grants no library access (FR-016).
type Projects struct {
	*Catalog
	St          ProjectStore
	OutcomeDays int // how long searches with a known outcome are kept, for the outcomes view
}

var (
	errNoProject = &httpx.Error{Code: "not-found", Detail: "No project with this id is visible to you.",
		Suggestion: "list your projects with GET /api/v1/projects"}
	errProjectOwner = &httpx.Error{Code: "forbidden", Rule: "project-owner", Detail: "Only the project's owner may change it.",
		Suggestion: "ask its owner, or leave the project"}
)

func (p *Projects) projectRecord(ctx context.Context, tx *sql.Tx, action string, project int64, detail map[string]any) error {
	return p.Audit.Record(ctx, tx, audit.Entry{Action: action, Outcome: audit.OK, TargetType: "project", Target: target(project), Detail: detail})
}

// visibleProject loads a project m owns or that is shared with m.
func (p *Projects) visibleProject(ctx context.Context, m domain.Member, id int64) (domain.ProjectInfo, error) {
	pr, err := p.St.Project(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return pr, errNoProject
	}
	if err != nil {
		return pr, err
	}
	shared, err := p.St.IsProjectMember(ctx, id, m.ID)
	if err != nil {
		return pr, err
	}
	if !domain.CanSeeProject(m, pr.Project, shared) {
		return pr, errNoProject
	}
	return pr, nil
}

func (p *Projects) ownProject(ctx context.Context, m domain.Member, id int64) (domain.ProjectInfo, error) {
	pr, err := p.visibleProject(ctx, m, id)
	if err == nil && !domain.OwnsProject(m, pr.Project) {
		return pr, errProjectOwner
	}
	return pr, err
}

// ProjectLibraryView is a project library; a library the caller may not read shows only its alias.
type ProjectLibraryView struct {
	Alias     string  `json:"alias"`
	Pinned    *string `json:"pinned_version"`
	Available bool    `json:"available"`
	LibraryID int64   `json:"library_id,omitempty"`
	Name      string  `json:"name,omitempty"`
	Language  string  `json:"language,omitempty"`
	// LanguageMismatch marks a library of another language than the project's, added before projects were limited
	// to their own language: it stays until the owner removes it.
	LanguageMismatch bool `json:"language_mismatch,omitempty"`
}

// ProjectView is a project as the caller sees it; members only for its owner.
type ProjectView struct {
	ID              int64                `json:"id"`
	Name            string               `json:"name"`
	Slug            string               `json:"slug"`
	Language        string               `json:"language"`
	LanguageVersion *string              `json:"language_version"`
	Owner           domain.Person        `json:"owner"`
	Mine            bool                 `json:"mine"`
	Libraries       []ProjectLibraryView `json:"libraries"`
	HasWorkspace    bool                 `json:"has_workspace"`
	CreatedAt       int64                `json:"created_at"`
	Members         []domain.Person      `json:"members,omitempty"`
	// MemoryBlock is the rules text for an agent's memory file, on the detail only: a person can paste it by hand.
	MemoryBlock *MemoryBlockView `json:"memory_block,omitempty"`
}

// MemoryBlockView is the memory block with its version.
type MemoryBlockView struct {
	Version int    `json:"version"`
	Marker  string `json:"marker"`
	Text    string `json:"text"`
}

// TheMemoryBlock is the current memory block.
func TheMemoryBlock() *MemoryBlockView {
	return &MemoryBlockView{Version: MemoryBlockVersion, Marker: MemoryBlockMarker(), Text: MemoryBlock()}
}

// MarshalJSON keeps an empty member list for the owner and leaves it out for everyone else.
func (v ProjectView) MarshalJSON() ([]byte, error) {
	type plain ProjectView
	if !v.Mine {
		return json.Marshal(plain(v))
	}
	members := v.Members
	if members == nil {
		members = []domain.Person{}
	}
	return json.Marshal(struct {
		plain
		Members []domain.Person `json:"members"`
	}{plain(v), members})
}

func (p *Projects) view(ctx context.Context, m domain.Member, pr domain.ProjectInfo) (ProjectView, error) {
	v := ProjectView{ID: pr.ID, Name: pr.Name, Slug: pr.Slug, Language: pr.Language, LanguageVersion: pr.LanguageVersion,
		Owner: pr.Owner, Mine: domain.OwnsProject(m, pr.Project), Libraries: []ProjectLibraryView{}, CreatedAt: pr.CreatedAt}
	readable, err := p.St.ReadableIDs(ctx, m.ID)
	if err != nil {
		return v, err
	}
	libs, err := p.St.ProjectLibraries(ctx, pr.ID)
	if err != nil {
		return v, err
	}
	for _, l := range libs {
		lv := ProjectLibraryView{Alias: l.Alias, Pinned: l.Pinned}
		if m.Active() && readable[l.LibraryID] {
			lv.Available, lv.LibraryID, lv.Name, lv.Language = true, l.LibraryID, l.Name, l.Language
			lv.LanguageMismatch = l.Language != pr.Language
		}
		v.Libraries = append(v.Libraries, lv)
	}
	ws, err := p.St.Workspace(ctx, pr.ID, m.ID)
	if err != nil {
		return v, err
	}
	v.HasWorkspace = ws != 0
	if v.Mine {
		if v.Members, err = p.St.ProjectMembers(ctx, pr.ID); err != nil {
			return v, err
		}
	}
	return v, nil
}

// List is the projects m owns or that are shared with m, by name.
func (p *Projects) List(ctx context.Context, m domain.Member) ([]ProjectView, error) {
	if !m.Active() {
		return []ProjectView{}, nil
	}
	prs, err := p.St.VisibleProjects(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectView, 0, len(prs))
	for _, pr := range prs {
		v, err := p.view(ctx, m, pr)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Get is one project m may see.
func (p *Projects) Get(ctx context.Context, m domain.Member, id int64) (ProjectView, error) {
	pr, err := p.visibleProject(ctx, m, id)
	if err != nil {
		return ProjectView{}, err
	}
	v, err := p.view(ctx, m, pr)
	v.MemoryBlock = TheMemoryBlock()
	return v, err
}

var slugJunk = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(name string) string {
	base := strings.Trim(slugJunk.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(base) > 32 {
		base = strings.TrimRight(base[:32], "-")
	}
	if base == "" {
		base = "project"
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	return base + "-" + hex.EncodeToString(b[:])
}

func projectName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if l := len([]rune(n)); l < 1 || l > 80 {
		return "", invalid("name", "project-name", name, "A project name has 1 to 80 characters.", "for example My App")
	}
	return n, nil
}

func projectTaken(name string) *httpx.Error {
	return &httpx.Error{Code: "conflict", Field: "name", Rule: "name-taken", Value: name,
		Detail: "You already have a project with this name.", Suggestion: "pick another name"}
}

// languageFields normalises a language (default Java) and an optional language version.
func languageFields(language string, lv *string) (string, *string, error) {
	if language == "" {
		language = "java"
	}
	lang, err := Language(language)
	if err != nil {
		return "", nil, err
	}
	if lv == nil || *lv == "" {
		return lang, nil, nil
	}
	canon, err := catalogVersion(lang, *lv)
	if err != nil {
		return "", nil, err
	}
	return lang, &canon, nil
}

// Create adds a project owned by m.
func (p *Projects) Create(ctx context.Context, m domain.Member, name, language string, lv *string) (ProjectView, error) {
	n, err := projectName(name)
	if err != nil {
		return ProjectView{}, err
	}
	lang, canon, err := languageFields(language, lv)
	if err != nil {
		return ProjectView{}, err
	}
	var id int64
	err = p.St.InTx(ctx, func(tx *sql.Tx) error {
		if id, err = p.St.CreateProject(ctx, tx, m.ID, n, slugify(n), lang, canon, p.now()); err != nil {
			return err
		}
		return p.projectRecord(ctx, tx, "project.create", id, map[string]any{"name": n})
	})
	if errors.Is(err, domain.ErrConflict) {
		return ProjectView{}, projectTaken(n)
	}
	if err != nil {
		return ProjectView{}, err
	}
	return p.Get(ctx, m, id)
}

// Update is a change to a project; nil fields stay, LanguageVersion set to JSON null clears it.
type Update struct {
	Name, Language  *string
	LanguageVersion json.RawMessage
}

// Update changes a project's name or language defaults (owner); its slug never changes.
func (p *Projects) Update(ctx context.Context, m domain.Member, id int64, u Update) (ProjectView, error) {
	pr, err := p.ownProject(ctx, m, id)
	if err != nil {
		return ProjectView{}, err
	}
	name, language, lv := pr.Name, pr.Language, pr.LanguageVersion
	if u.Name != nil {
		name = *u.Name
	}
	if u.Language != nil {
		language = *u.Language
	}
	if u.LanguageVersion != nil {
		lv = nil
		if string(u.LanguageVersion) != "null" {
			var s string
			if json.Unmarshal(u.LanguageVersion, &s) != nil {
				return ProjectView{}, invalid("language_version", "language-version-format", string(u.LanguageVersion),
					"The language version is a string or null.", `for example "17"`)
			}
			lv = &s
		}
	}
	n, err := projectName(name)
	if err != nil {
		return ProjectView{}, err
	}
	lang, canon, err := languageFields(language, lv)
	if err != nil {
		return ProjectView{}, err
	}
	if lang != pr.Language {
		if err := p.languageMatches(ctx, pr, lang); err != nil {
			return ProjectView{}, err
		}
	}
	err = p.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := p.St.UpdateProject(ctx, tx, id, n, lang, canon); err != nil {
			return err
		}
		return p.projectRecord(ctx, tx, "project.update", id, nil)
	})
	if errors.Is(err, domain.ErrConflict) {
		return ProjectView{}, projectTaken(n)
	}
	if err != nil {
		return ProjectView{}, err
	}
	return p.Get(ctx, m, id)
}

// languageMatches refuses switching a project to lang while it uses libraries of its current language.
func (p *Projects) languageMatches(ctx context.Context, pr domain.ProjectInfo, lang string) error {
	libs, err := p.St.ProjectLibraries(ctx, pr.ID)
	if err != nil {
		return err
	}
	var other []string
	for _, l := range libs {
		if l.Language != lang {
			other = append(other, l.Name)
		}
	}
	if len(other) == 0 {
		return nil
	}
	return invalid("language", "language-match", lang,
		pr.Name+" uses "+index.Display(pr.Language, "")+" libraries ("+strings.Join(other, ", ")+
			"): a project uses only libraries of its own language.",
		"remove them first, or create a new "+index.Display(lang, "")+" project")
}

// Delete removes a project with its working copies, sharing and connection credentials (owner).
func (p *Projects) Delete(ctx context.Context, m domain.Member, id int64) error {
	if _, err := p.ownProject(ctx, m, id); err != nil {
		return err
	}
	return p.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := p.St.DeleteProject(ctx, tx, id); err != nil {
			return err
		}
		return p.projectRecord(ctx, tx, "project.delete", id, nil)
	})
}

// PutLibrary adds a library the owner may read to a project, or changes its alias (default: the library's name or
// its current alias) and pinned version (a ready release; empty: none).
func (p *Projects) PutLibrary(ctx context.Context, m domain.Member, id, library int64, alias, pinned string) (ProjectView, error) {
	pr, err := p.ownProject(ctx, m, id)
	if err != nil {
		return ProjectView{}, err
	}
	li, _, err := p.readable(ctx, m, library)
	if err != nil {
		return ProjectView{}, err
	}
	if li.Language != pr.Language {
		return ProjectView{}, invalid("library", "language-match", li.Name,
			pr.Name+" is a "+index.Display(pr.Language, "")+" project and "+li.Name+" is a "+index.Display(li.Language, "")+
				" library: a project uses only libraries of its own language.",
			"add a "+index.Display(pr.Language, "")+" library, or use a "+index.Display(li.Language, "")+" project for "+li.Name)
	}
	if alias == "" {
		if alias, err = p.St.ProjectLibraryAlias(ctx, id, library); err != nil {
			return ProjectView{}, err
		}
		if alias == "" {
			alias = li.Name
		}
	}
	if domain.CheckName(alias, "alias") != nil {
		return ProjectView{}, invalid("alias", "name-format", alias, "An alias has 1 to 63 characters: letters, digits, '.', '_' or '-', starting with a letter or digit.",
			"for example guava")
	}
	if alias == domain.WorkspaceAlias {
		return ProjectView{}, invalid("alias", "alias-reserved", alias, "'"+domain.WorkspaceAlias+"' is reserved for your working copy.",
			"pick another alias")
	}
	var pin *string
	if pinned != "" {
		rel, err := p.St.Releases(ctx, library)
		if err != nil {
			return ProjectView{}, err
		}
		if pinned == domain.WorkspaceVersion || !slices.ContainsFunc(rel, func(r domain.Release) bool { return r.Version == pinned && r.Status == "ready" }) {
			return ProjectView{}, invalid("pinned_version", "release-known", pinned, li.Name+" has no indexed release with this version.",
				"list its releases with GET /api/v1/libraries/"+target(library)+"/releases, or leave the pin out")
		}
		pin = &pinned
	}
	err = p.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := p.St.PutProjectLibrary(ctx, tx, id, library, alias, pin); err != nil {
			return err
		}
		return p.projectRecord(ctx, tx, "project.library", id, map[string]any{"library": library, "alias": alias})
	})
	if errors.Is(err, domain.ErrConflict) {
		return ProjectView{}, &httpx.Error{Code: "conflict", Field: "alias", Rule: "alias-taken", Value: alias,
			Detail: "The project already uses this alias for another library.", Suggestion: "pick another alias"}
	}
	if err != nil {
		return ProjectView{}, err
	}
	return p.Get(ctx, m, id)
}

// RemoveLibrary takes a library out of a project (owner).
func (p *Projects) RemoveLibrary(ctx context.Context, m domain.Member, id, library int64) error {
	if _, err := p.ownProject(ctx, m, id); err != nil {
		return err
	}
	return p.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := p.St.RemoveProjectLibrary(ctx, tx, id, library)
		if err != nil || !ok {
			return err
		}
		return p.projectRecord(ctx, tx, "project.library_remove", id, map[string]any{"library": library})
	})
}

// Share lets another active member use the project's definition (owner); it grants no library access.
func (p *Projects) Share(ctx context.Context, m domain.Member, id, other int64) (ProjectView, error) {
	pr, err := p.ownProject(ctx, m, id)
	if err != nil {
		return ProjectView{}, err
	}
	who, err := p.activeMember(ctx, other)
	if err != nil {
		return ProjectView{}, err
	}
	if who.ID == pr.OwnerID {
		return ProjectView{}, invalid("member", "share-owner", target(other), "The owner is already part of the project.", "share with another member")
	}
	err = p.St.InTx(ctx, func(tx *sql.Tx) error {
		if err := p.St.AddProjectMember(ctx, tx, id, who.ID, p.now()); err != nil {
			return err
		}
		return p.projectRecord(ctx, tx, "project.share", id, map[string]any{"member": who.ID})
	})
	if err != nil {
		return ProjectView{}, err
	}
	return p.Get(ctx, m, id)
}

// Unshare ends sharing with a member (owner), or lets a member leave; the member's connection credentials for the
// project are revoked and their working copy of it deleted.
func (p *Projects) Unshare(ctx context.Context, m domain.Member, id, other int64) error {
	pr, err := p.visibleProject(ctx, m, id)
	if err != nil {
		return err
	}
	if !domain.OwnsProject(m, pr.Project) && other != m.ID {
		return errProjectOwner
	}
	return p.St.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := p.St.RemoveProjectMember(ctx, tx, id, other, p.now())
		if err != nil || !ok {
			return err
		}
		return p.projectRecord(ctx, tx, "project.unshare", id, map[string]any{"member": other})
	})
}

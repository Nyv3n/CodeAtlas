package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Nyv3n/webmcp-kit/httpx"

	"codeatlas/internal/domain"
	"codeatlas/internal/embed"
	"codeatlas/internal/index"
)

// Getting code in: archives (website and scripts) as jobs, file batches from scripts, descriptions. Scripts name a
// library; a library their token may not index looks exactly like one that does not exist.

// Indexing serves the script interface and the website's uploads.
type Indexing struct {
	Cred  *Credentials
	Jobs  *Jobs
	Index index.DB
	Emb   embed.Embedder
	Now   func() time.Time
}

var (
	errNoJob = &httpx.Error{Code: "not-found", Detail: "No job with this id is visible to you.",
		Suggestion: "use the id the upload answered"}
	errEmptyArchive = &httpx.Error{Code: "bad-request", Field: "body", Rule: "archive", Detail: "The archive is empty.",
		Suggestion: "send a zip or tar.gz of the source root"}
	errNotArchive = &httpx.Error{Code: "bad-request", Field: "body", Rule: "archive", Detail: "Send a zip or tar.gz archive.",
		Suggestion: "Content-Type application/zip or application/gzip"}
)

func badRequest(field, rule, detail, suggestion string) *httpx.Error {
	return &httpx.Error{Code: "bad-request", Field: field, Rule: rule, Detail: detail, Suggestion: suggestion}
}

// ScriptLibrary resolves a library name for a script: among those the token may index, the person's own first.
func (ix *Indexing) ScriptLibrary(ctx context.Context, m domain.Member, cr domain.Credential, name string) (LibraryView, error) {
	return ix.Cred.libraryToIndex(ctx, m, cr, name)
}

func checkVersion(v string) error {
	if err := domain.CheckVersion(v); err != nil {
		return badRequest("version", "version", err.Error(), "use a version such as 1.2.0")
	}
	return nil
}

func checkLanguageVersion(language, lv string) error {
	if lv == "" {
		return nil
	}
	if _, ok := index.Canonical(language, lv); !ok {
		return badRequest("language_version", "language-version", fmt.Sprintf("%q is not a %s language version.", lv,
			index.Display(language, "")), "leave it out to detect it from the build file")
	}
	return nil
}

// SubmitArchive queues an archive of a release of a library m maintains; channel is upload (website) or api.
func (ix *Indexing) SubmitArchive(ctx context.Context, m domain.Member, library int64, version string, data []byte, channel, lv string) (int64, error) {
	li, err := ix.Cred.needMaintain(ctx, m, library)
	if err != nil {
		return 0, err
	}
	if err := checkVersion(version); err != nil {
		return 0, err
	}
	if err := checkLanguageVersion(li.Language, lv); err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, errEmptyArchive
	}
	if !bytes.HasPrefix(data, []byte("PK")) && !bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		return 0, errNotArchive
	}
	spec := map[string]any{"channel": channel}
	if lv != "" {
		spec["language_version"] = lv
	}
	id, err := ix.Jobs.Submit(ctx, "index", library, version, spec, m.ID, data)
	return id, jobRefusal(err)
}

func jobRefusal(err error) error {
	switch {
	case errors.Is(err, domain.ErrReleaseBusy):
		return &httpx.Error{Code: "conflict", Rule: "release-busy", Detail: "This release is already being indexed.",
			Suggestion: "wait for its job to finish"}
	case errors.Is(err, domain.ErrJobsFull):
		return &httpx.Error{Code: "unavailable", Rule: "jobs-full", Detail: "Too many indexing jobs are waiting.",
			Suggestion: "try again in a moment"}
	}
	return err
}

// ScriptJob is the status of a job for the token that may see it: its person's, within the token's library.
func (ix *Indexing) ScriptJob(ctx context.Context, m domain.Member, cr domain.Credential, id int64) (map[string]any, error) {
	j, err := ix.Jobs.St.Job(ctx, id)
	if errors.Is(err, domain.ErrNotFound) || err == nil && (j.CreatedBy == nil || *j.CreatedBy != m.ID ||
		cr.LibraryID != nil && (j.LibraryID == nil || *j.LibraryID != *cr.LibraryID)) {
		return nil, errNoJob
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"status": j.Status, "progress": j.Progress, "counts": j.Counts, "error": j.Error}, nil
}

// Job is a job for the website: its creator's, or anyone's who maintains its library.
func (ix *Indexing) Job(ctx context.Context, m domain.Member, id int64) (domain.Job, error) {
	j, err := ix.Jobs.St.Job(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return j, errNoJob
	}
	if err != nil {
		return j, err
	}
	if j.CreatedBy != nil && *j.CreatedBy == m.ID {
		return j, nil
	}
	if j.LibraryID != nil {
		if _, err := ix.Cred.needMaintain(ctx, m, *j.LibraryID); err == nil {
			return j, nil
		}
	}
	return domain.Job{}, errNoJob
}

// SentFile is one file of a batch.
type SentFile struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

// FilesResult says what a batch did.
type FilesResult struct {
	Indexed         int             `json:"indexed"`
	Removed         int             `json:"removed"`
	Skipped         []index.Skipped `json:"skipped"`
	Entries         int             `json:"entries"`
	NewEntries      int             `json:"new_entries"`
	LanguageVersion *string         `json:"language_version"`
}

// Files adds, changes and deletes single files of a release (creating it if needed); the rest of the release comes
// from the index, so calls between files still resolve.
func (ix *Indexing) Files(ctx context.Context, m domain.Member, lib LibraryView, version string, sent []SentFile, deleted []string,
	channel string, batchMB, fileMB int) (FilesResult, error) {
	if err := checkVersion(version); err != nil {
		return FilesResult{}, err
	}
	if len(sent) == 0 && len(deleted) == 0 {
		return FilesResult{}, badRequest("files", "required", "Send files ([{path, content}]) and/or deleted ([path]).",
			`{"files": [{"path": "src/a/A.java", "content": "..."}]}`)
	}
	ext, ok := index.ForLanguage(lib.Language)
	if !ok {
		return FilesResult{}, badRequest("library", "language", "No extractor for "+lib.Language+".", "")
	}
	res := FilesResult{Skipped: []index.Skipped{}}
	sources, build := map[string]string{}, map[string]string{}
	total := 0
	for _, f := range sent {
		if f.Content == nil {
			return FilesResult{}, badRequest("files", "content", "Every file needs path and content (text).", "")
		}
		path, err := CheckPath(f.Path)
		if err != nil {
			return FilesResult{}, badRequest("files", "path", err.Error(), "use a relative path with forward slashes")
		}
		size := len(*f.Content)
		total += size
		switch {
		case size > fileMB<<20:
			res.Skipped = append(res.Skipped, index.Skipped{Path: path, Reason: fmt.Sprintf("larger than %d MB", fileMB)})
		case handles(ext, path):
			sources[path] = *f.Content
		case index.IsBuildFile(path):
			build[path] = *f.Content
		default:
			res.Skipped = append(res.Skipped, index.Skipped{Path: path, Reason: "not a source file"})
		}
	}
	if total > batchMB<<20 {
		return FilesResult{}, &httpx.Error{Code: "payload-too-large", Field: "files", Rule: "batch-size",
			Detail: fmt.Sprintf("More than %d MB in one call.", batchMB), Suggestion: "split the files over several calls"}
	}
	var gone []string
	for _, p := range deleted {
		path, err := CheckPath(p)
		if err != nil {
			return FilesResult{}, badRequest("deleted", "path", err.Error(), "use a relative path with forward slashes")
		}
		if handles(ext, path) {
			gone = append(gone, path)
		}
	}
	// the token's person must still maintain the library (rights are read at each call)
	if _, err := ix.Cred.needMaintain(ctx, m, lib.ID); err != nil {
		return FilesResult{}, errScriptLibrary
	}
	unlock := lockRelease(lib.ID, version)
	defer unlock()
	all, err := index.ReleaseSources(ctx, ix.Index.R, lib.ID, version)
	if err != nil {
		return FilesResult{}, err
	}
	for p, t := range sources {
		all[p] = t
	}
	for _, p := range gone {
		delete(all, p)
	}
	rel := index.Release{Library: lib.ID, Language: lib.Language, Version: version, Sources: all, BuildFiles: build,
		Channel: channel, IndexedBy: &m.ID, Now: ix.Now}
	if len(build) == 0 {
		rel.BuildFiles = nil
	}
	rep, err := index.WriteRelease(ctx, ix.Index.Tx, rel)
	if err != nil {
		return FilesResult{}, err
	}
	if _, err := index.EmbedMissing(ctx, ix.Index, ix.Emb, lib.ID); err != nil {
		return FilesResult{}, err
	}
	res.Indexed, res.Removed, res.Entries, res.NewEntries, res.LanguageVersion = len(sources), len(gone), rep.Symbols, rep.NewEntries, rep.LanguageVersion
	return res, nil
}

// DeleteRelease removes a release of a library the token may index.
func (ix *Indexing) DeleteRelease(ctx context.Context, m domain.Member, lib LibraryView, version string) error {
	unlock := lockRelease(lib.ID, version)
	defer unlock()
	return ix.Cred.DeleteRelease(ctx, m, lib.ID, version)
}

// MaxUndescribedPage bounds one page of entries without a description.
const MaxUndescribedPage = 200

// Undescribed lists a page of a library's entries without a description; cursor continues after the last id.
func (ix *Indexing) Undescribed(ctx context.Context, lib LibraryView, limit int, after int64) (map[string]any, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := index.UndescribedEntries(ctx, ix.Index.R, lib.ID, min(limit, MaxUndescribedPage), after)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, u := range rows {
		items = append(items, map[string]any{"key": u.Key, "content_hash": u.ContentHash, "fqn": u.FQN, "kind": u.Kind,
			"signature": u.Signature, "doc": u.Doc, "source": cutRunes(u.Source, 6000)})
	}
	var cursor any
	if len(rows) > 0 {
		cursor = rows[len(rows)-1].ID
	}
	return map[string]any{"items": items, "next_cursor": cursor}, nil
}

// MaxScriptDescriptions bounds one script call's descriptions (agents send at most MaxDescriptionsPerCall).
const MaxScriptDescriptions = 500

// Describe stores descriptions (hints with the person as origin) by entry key and content hash.
func (ix *Indexing) Describe(ctx context.Context, m domain.Member, lib LibraryView, items []index.Description, model string) (int, error) {
	if len(items) == 0 || len(items) > MaxScriptDescriptions {
		return 0, badRequest("items", "count", fmt.Sprintf("items must hold 1 to %d descriptions.", MaxScriptDescriptions),
			`{"items": [{"key", "content_hash", "text"}]}`)
	}
	for i := range items {
		it := &items[i]
		if it.Key == "" || it.ContentHash == "" || strings.TrimSpace(it.Text) == "" {
			return 0, badRequest("items", "required", "Every item needs key, content_hash and text.", "")
		}
		if utf8.RuneCountInString(it.Text) > MaxDescription {
			return 0, badRequest("items", "length", fmt.Sprintf("A description has at most %d characters.", MaxDescription), "shorten it")
		}
		it.Text = strings.TrimSpace(it.Text)
	}
	if _, err := ix.Cred.needMaintain(ctx, m, lib.ID); err != nil {
		return 0, errScriptLibrary
	}
	return index.SetSummaries(ctx, ix.Index, ix.Emb, lib.ID, items, &m.ID, cutRunes(model, 80), ix.now())
}

func (ix *Indexing) now() time.Time {
	if ix.Now != nil {
		return ix.Now()
	}
	return time.Now()
}

// Description is one description a script sends: by entry key and content hash.
type Description = index.Description

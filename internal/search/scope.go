package search

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"codeatlas/internal/domain"
	"codeatlas/internal/index"
)

// Scope is a caller's resolved scope (the storage layer's Scope): the libraries the caller may read in a project,
// under their aliases, with the project's language defaults.
type Scope interface {
	Language() string
	LanguageVersion() string
	Entries() []domain.ScopeEntry
}

// Release is one indexed, ready release of a library.
type Release struct {
	ID                                     int64
	Version                                string
	LanguageVersion, LanguageVersionSource *string
}

// Releases lists a library's ready releases, oldest first.
func (e *Engine) Releases(ctx context.Context, lib int64) ([]Release, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT id, version, language_version, language_version_source FROM versions
		WHERE lib_id = ? AND status = 'ready'`, lib)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Release
	for rows.Next() {
		var r Release
		if err := rows.Scan(&r.ID, &r.Version, &r.LanguageVersion, &r.LanguageVersionSource); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b Release) int { return index.CompareVersions(a.Version, b.Version) })
	return out, rows.Err()
}

// PickRelease is the release of a library to use when none is named: the one closest to the target language
// version that does not need a newer language, else the newest.
func (e *Engine) PickRelease(ctx context.Context, lib int64, language, languageVersion string) (*Release, error) {
	rs, err := e.Releases(ctx, lib)
	if err != nil {
		return nil, err
	}
	var target *float64
	if languageVersion != "" {
		if v, ok := index.ParseVersion(language, languageVersion); ok {
			target = &v
		}
	}
	r, ok := index.PickRelease(rs, language, target, func(a, b Release) int { return index.CompareVersions(a.Version, b.Version) },
		func(r Release) string { return strOr(r.LanguageVersion, "") })
	if !ok {
		return nil, nil
	}
	return &r, nil
}

// request is the scope of one request: the releases it reads and how it shows them.
type request struct {
	all     []domain.ScopeEntry // the caller's whole scope (names, suggestions, history)
	aliases map[int64]string    // library id → alias, for the whole scope
	libs    []int64             // library ids of the whole scope
	ids     []int64             // the request's releases
	lv      string              // the target language version ("" unknown)
	lang    string              // the request's language ("" mixed)
}

// resolve narrows the caller's scope to the request: libraries can only narrow it; a language and language version
// left out default to the project's. Each library contributes its pinned or named release, else the one that fits
// the target language version.
func (e *Engine) resolve(ctx context.Context, sc Scope, libraries []string, language, languageVersion string) (*request, error) {
	all := sc.Entries()
	rq := &request{all: all, aliases: map[int64]string{}}
	for _, en := range all {
		rq.aliases[en.LibraryID] = en.Alias
		rq.libs = append(rq.libs, en.LibraryID)
	}
	if language == "" {
		language = sc.Language()
	}
	if languageVersion == "" {
		languageVersion = sc.LanguageVersion()
	}
	if languageVersion != "" {
		if _, ok := index.ParseVersion(language, languageVersion); !ok {
			return nil, inputf("not a language version: %s", pyRepr(languageVersion))
		}
	}
	entries, err := domain.NarrowEntries(all, libraries)
	if err != nil {
		return nil, InputError(err.Error())
	}
	named := len(libraries) > 0
	lang := index.NormLanguage(language)
	if lang != "" && !slices.ContainsFunc(all, func(en domain.ScopeEntry) bool { return en.Language == lang }) {
		var known []string
		for _, en := range all {
			if !slices.Contains(known, en.Language) {
				known = append(known, en.Language)
			}
		}
		slices.Sort(known)
		list := strings.Join(known, ", ")
		if list == "" {
			list = "none"
		}
		return nil, inputf("no indexed %s libraries (indexed languages: %s)", index.Display(lang, ""), list)
	}
	for _, en := range entries {
		if lang != "" && en.Language != lang {
			if named {
				return nil, inputf("%s is a %s library, not %s", en.Alias, index.Display(en.Language, ""), index.Display(lang, ""))
			}
			continue
		}
		var hit *Release
		if en.Version != "" {
			rs, err := e.Releases(ctx, en.LibraryID)
			if err != nil {
				return nil, err
			}
			for i := range rs {
				if rs[i].Version == en.Version {
					hit = &rs[i]
					break
				}
			}
			if hit == nil {
				names := make([]string, len(rs))
				for i, r := range rs {
					names[i] = r.Version
				}
				return nil, inputf("%s has no indexed version '%s' (indexed: %s)", en.Alias, en.Version, strings.Join(names, ", "))
			}
		} else if hit, err = e.PickRelease(ctx, en.LibraryID, en.Language, languageVersion); err != nil {
			return nil, err
		}
		if hit != nil {
			rq.ids = append(rq.ids, hit.ID)
		}
	}
	rq.lv = languageVersion
	rq.lang = lang
	if lang == "" {
		langs, err := e.strings(ctx, `SELECT DISTINCT l.language FROM versions v JOIN libraries l ON l.id = v.lib_id
			WHERE v.id IN `+idList(rq.ids))
		if err != nil {
			return nil, err
		}
		if len(langs) == 1 {
			rq.lang = langs[0]
		}
	}
	return rq, nil
}

// scoped is the request's view: one row per entry of its releases, read from the newest of them that has it, with
// the library shown under its alias.
func (rq *request) scoped() string {
	vin := idList(rq.ids)
	return `WITH scoped AS (SELECT s.id, s.lib_id, s.key, s.content_hash, s.kind, s.package, s.owner, s.name, s.fqn,
		s.signature, s.modifiers, s.visibility, s.is_static, s.return_type, s.params, s.throws, s.extends, s.javadoc,
		s.source, s.annotations, s.deprecated, sv.file, sv.line_start, sv.line_end, sv.usage_count, sv.version_id,
		v.version AS lib_version, ` + aliasSQL(rq.aliases, "l.id") + ` AS lib, l.language AS lib_language,
		v.language_version AS lib_language_version
		FROM symbol_versions sv JOIN symbols s ON s.id = sv.symbol_id
		JOIN versions v ON v.id = sv.version_id JOIN libraries l ON l.id = v.lib_id
		WHERE sv.version_id IN ` + vin + `
		AND sv.version_id = (SELECT MAX(x.version_id) FROM symbol_versions x WHERE x.symbol_id = s.id AND x.version_id IN ` + vin + `)) `
}

func (e *Engine) strings(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := e.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s sql.NullString
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s.String)
	}
	return out, rows.Err()
}

// scopeLabel names the request's releases as alias@version, sorted.
func (e *Engine) scopeLabel(ctx context.Context, rq *request) ([]string, error) {
	q := `SELECT lib_id, version FROM versions WHERE id IN ` + idList(rq.ids) //nolint:gosec // G202: integer id list
	rows, err := e.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var lib int64
		var v string
		if err := rows.Scan(&lib, &v); err != nil {
			return nil, err
		}
		out = append(out, rq.aliases[lib]+"@"+v)
	}
	slices.Sort(out)
	return out, rows.Err()
}

// VersionsOf lists the ready versions an entry exists in, oldest first.
func (e *Engine) VersionsOf(ctx context.Context, id int64) ([]string, error) {
	vs, err := e.strings(ctx, `SELECT v.version FROM symbol_versions sv JOIN versions v ON v.id = sv.version_id
		WHERE sv.symbol_id = ? AND v.status = 'ready'`, id)
	slices.SortStableFunc(vs, index.CompareVersions)
	return vs, err
}

// ReleaseSize counts the entries of a release.
//
// The count is kept per release with its library's index generation, which every write to the library's index
// raises: list_libraries then costs no scan of the releases (SC-006).
func (e *Engine) ReleaseSize(ctx context.Context, release int64) (int, error) {
	var gen int64
	err := e.DB.QueryRowContext(ctx, `SELECT l.index_gen FROM versions v JOIN libraries l ON l.id = v.lib_id WHERE v.id = ?`, release).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	e.sizeMu.Lock()
	c, ok := e.sizes[release]
	e.sizeMu.Unlock()
	if ok && c[0] == gen {
		return int(c[1]), nil
	}
	var n int
	if err := e.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM symbol_versions WHERE version_id = ?`, release).Scan(&n); err != nil {
		return 0, err
	}
	e.sizeMu.Lock()
	e.sizes[release] = [2]int64{gen, int64(n)}
	e.sizeMu.Unlock()
	return n, nil
}

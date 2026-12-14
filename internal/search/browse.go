package search

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ErrNoFile is a file that is not in a release of the scope (or not there at all: the two are indistinguishable).
var ErrNoFile = errors.New("no such file in this scope")

// Tree lists the packages of the scope's releases (or of one library) with their public top-level types.
func (e *Engine) Tree(ctx context.Context, sc Scope, library string) ([]Obj, error) {
	var libs []string
	if library != "" {
		libs = []string{library}
	}
	rq, err := e.resolve(ctx, sc, libs, "", "")
	if err != nil {
		return nil, err
	}
	//nolint:gosec // G202: integer ids and fixed kinds
	q := rq.scoped() + `SELECT package, name, kind, fqn, lib, lib_version, deprecated IS NOT NULL,
		(SELECT COUNT(*) FROM scoped m WHERE m.package = t.package AND m.owner = t.name AND m.lib = t.lib
		 AND m.visibility IN ('public', 'protected'))
		FROM scoped t WHERE kind IN ` + typeKindsSQL + ` AND owner = '' AND visibility IN ('public', 'protected')
		ORDER BY lib, package, name LIMIT 5000`
	rows, err := e.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Obj{}
	var last Obj
	for rows.Next() {
		var pkg, name, kind, fqn, lib, version string
		var deprecated bool
		var members int
		if err := rows.Scan(&pkg, &name, &kind, &fqn, &lib, &version, &deprecated, &members); err != nil {
			return nil, err
		}
		label := lib + "@" + version
		if last == nil || last["library"] != label || last["package"] != pkg {
			last = Obj{"library": label, "package": pkg, "types": []Obj{}}
			out = append(out, last)
		}
		last["types"] = append(last["types"].([]Obj), Obj{"name": name, "kind": kind, "fqn": fqn, "members": members,
			"deprecated": deprecated})
	}
	return out, rows.Err()
}

// File reads one indexed source file of a release in scope; release is alias@version, or the alias alone for its
// pinned or best-fitting release.
func (e *Engine) File(ctx context.Context, sc Scope, release, path string) (Obj, error) {
	alias, version, _ := strings.Cut(release, "@")
	for _, en := range sc.Entries() {
		if en.Alias != alias {
			continue
		}
		if version == "" {
			version = en.Version
		}
		if version == "" {
			r, err := e.PickRelease(ctx, en.LibraryID, en.Language, sc.LanguageVersion())
			if err != nil || r == nil {
				return nil, errors.Join(ErrNoFile, err)
			}
			version = r.Version
		}
		var content string
		err := e.DB.QueryRowContext(ctx, `SELECT f.content FROM files f JOIN versions v ON v.id = f.version_id
			WHERE v.lib_id = ? AND v.version = ? AND v.status = 'ready' AND f.path = ?`, en.LibraryID, version, path).Scan(&content)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNoFile
		}
		if err != nil {
			return nil, err
		}
		return Obj{"library": alias + "@" + version, "path": path, "content": content}, nil
	}
	return nil, ErrNoFile
}

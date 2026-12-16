package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"codeatlas/internal/domain"
)

// The catalog: libraries, releases, grants and member lookup. Rights are decided by the service from these rows;
// reads take the read pool, writes take the caller's transaction so the audit entry commits with the change.

// InTx runs f in one write transaction.
func (st *Store) InTx(ctx context.Context, f func(*sql.Tx) error) error { return st.db.InTx(ctx, f) }

// activeMember is true for an enabled account whose email is on the allow-list.
const activeMember = `a.disabled_at IS NULL AND EXISTS (SELECT 1 FROM allowlist_entry e WHERE e.email = a.email)`

const libraryCols = `l.id, l.owner_id, l.name, l.language, l.kind, l.visibility, l.created_at, a.id, a.email, a.name`

func scanLibrary(sc interface{ Scan(...any) error }) (domain.LibraryInfo, error) {
	var li domain.LibraryInfo
	var kind, vis string
	err := sc.Scan(&li.ID, &li.OwnerID, &li.Name, &li.Language, &kind, &vis, &li.CreatedAt, &li.Owner.ID, &li.Owner.Email, &li.Owner.Name)
	li.Kind, li.Visibility = domain.LibraryKind(kind), domain.Visibility(vis)
	return li, err
}

// libraries runs a library query; where is one of this file's constant conditions, never client input.
func (st *Store) libraries(ctx context.Context, where string, args ...any) ([]domain.LibraryInfo, error) {
	const from = ` FROM libraries l JOIN account a ON a.id = l.owner_id WHERE l.kind = 'library' AND `
	q := `SELECT ` + libraryCols + from + where + ` ORDER BY l.name, l.id` //nolint:gosec // G202: constant fragments only
	rows, err := st.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.LibraryInfo
	for rows.Next() {
		li, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, li)
	}
	return out, rows.Err()
}

// Library returns a shared library (not a working copy) by id.
func (st *Store) Library(ctx context.Context, id int64) (domain.LibraryInfo, error) {
	li, err := scanLibrary(st.db.R.QueryRowContext(ctx, `SELECT `+libraryCols+` FROM libraries l
        JOIN account a ON a.id = l.owner_id WHERE l.id = ? AND l.kind = 'library'`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.LibraryInfo{}, ErrNotFound
	}
	return li, err
}

// ReadableLibraries are the shared libraries account may read, by name.
func (st *Store) ReadableLibraries(ctx context.Context, account int64) ([]domain.LibraryInfo, error) {
	return st.libraries(ctx, `l.id IN (`+readable+`)`, sql.Named("m", account))
}

// AllLibraries are every shared library, by name (administrators manage them without reading them).
func (st *Store) AllLibraries(ctx context.Context) ([]domain.LibraryInfo, error) {
	return st.libraries(ctx, `1`)
}

// GrantOf is account's grant on a library, or nil.
func (st *Store) GrantOf(ctx context.Context, library, account int64) (*domain.GrantLevel, error) {
	var level string
	err := st.db.R.QueryRowContext(ctx, `SELECT level FROM grants WHERE library_id = ? AND account_id = ?`, library, account).Scan(&level)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	g := domain.GrantLevel(level)
	return &g, nil
}

// Releases are a library's releases with their entry counts, in no particular order.
func (st *Store) Releases(ctx context.Context, library int64) ([]domain.Release, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT v.version, v.status,
            (SELECT count(*) FROM symbol_versions sv WHERE sv.version_id = v.id),
            v.language_version, v.language_version_source, v.channel, v.source_ref, v.indexed_at
        FROM versions v WHERE v.lib_id = ?`, library)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Release
	for rows.Next() {
		var r domain.Release
		if err := rows.Scan(&r.Version, &r.Status, &r.Entries, &r.LanguageVersion, &r.LanguageVersionSource, &r.Channel,
			&r.SourceRef, &r.IndexedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Grants are a library's grants to active members, by email.
func (st *Store) Grants(ctx context.Context, library int64) ([]domain.Grant, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT a.id, a.email, a.name, g.level, g.granted_at FROM grants g
        JOIN account a ON a.id = g.account_id WHERE g.library_id = ? AND `+activeMember+` ORDER BY a.email`, library)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Grant
	for rows.Next() {
		var g domain.Grant
		var level string
		if err := rows.Scan(&g.ID, &g.Email, &g.Name, &level, &g.GrantedAt); err != nil {
			return nil, err
		}
		g.Level = domain.GrantLevel(level)
		out = append(out, g)
	}
	return out, rows.Err()
}

// SourceLink is a library's Git source link, or nil.
func (st *Store) SourceLink(ctx context.Context, library int64) (*domain.SourceLinkInfo, error) {
	var l domain.SourceLinkInfo
	err := st.db.R.QueryRowContext(ctx, `SELECT url, state, last_fetch_at, last_fetch_status FROM source_links WHERE library_id = ?`,
		library).Scan(&l.URL, &l.State, &l.LastFetchAt, &l.LastFetchStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// SearchMembers finds active members whose email or name contains q (case-insensitive), and allow-listed people
// who have not signed in yet (no account) whose email contains q, by email.
func (st *Store) SearchMembers(ctx context.Context, q string, limit int) ([]domain.Candidate, error) {
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q)) + "%"
	rows, err := st.db.R.QueryContext(ctx, `SELECT a.id, a.email, a.name FROM account a WHERE `+activeMember+`
        AND (lower(a.email) LIKE ? ESCAPE '\' OR lower(a.name) LIKE ? ESCAPE '\')
      UNION ALL
      SELECT NULL, e.email, '' FROM allowlist_entry e
       WHERE NOT EXISTS (SELECT 1 FROM account x WHERE x.email = e.email) AND lower(e.email) LIKE ? ESCAPE '\'
      ORDER BY 2 LIMIT ?`, like, like, like, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Candidate
	for rows.Next() {
		var p domain.Candidate
		if err := rows.Scan(&p.ID, &p.Email, &p.Name); err != nil {
			return nil, err
		}
		p.SignedIn = p.ID != nil
		out = append(out, p)
	}
	return out, rows.Err()
}

// conflict turns a uniqueness violation into domain.ErrConflict.
func conflict(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return domain.ErrConflict
	}
	return err
}

// CreateLibrary adds a private library; ErrConflict when the owner already has one with that name.
func (st *Store) CreateLibrary(ctx context.Context, tx *sql.Tx, owner int64, name, language string, now int64) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO libraries (owner_id, name, language, created_at) VALUES (?, ?, ?, ?)`,
		owner, name, language, now)
	if err != nil {
		return 0, conflict(err)
	}
	return res.LastInsertId()
}

// RenameLibrary renames a library; ErrConflict when its owner already has one with that name.
func (st *Store) RenameLibrary(ctx context.Context, tx *sql.Tx, id int64, name string) error {
	_, err := tx.ExecContext(ctx, `UPDATE libraries SET name = ? WHERE id = ?`, name, id)
	return conflict(err)
}

// LibraryNameInUse reports whether the owner has another library with this name (the UNIQUE (owner_id, name) rule).
func (st *Store) LibraryNameInUse(ctx context.Context, owner, except int64, name string) (bool, error) {
	var n int
	err := st.db.R.QueryRowContext(ctx, `SELECT count(*) FROM libraries WHERE owner_id = ? AND name = ? AND id <> ?`,
		owner, name, except).Scan(&n)
	return n > 0, err
}

func ftsTable(library int64) string { return "fts_" + strconv.FormatInt(library, 10) }

// DeleteLibrary removes a library with its releases, entries, vectors, hints and keyword table.
func (st *Store) DeleteLibrary(ctx context.Context, tx *sql.Tx, id int64) error {
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+ftsTable(id)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM libraries WHERE id = ?`, id)
	return err
}

// DeleteRelease removes one release and the entries no other release contains; false when there is none.
func (st *Store) DeleteRelease(ctx context.Context, tx *sql.Tx, library int64, version string) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM versions WHERE lib_id = ? AND version = ?`, library, version)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	orphans := `SELECT id FROM symbols WHERE lib_id = ? AND id NOT IN (SELECT symbol_id FROM symbol_versions)`
	var fts int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = ?`, ftsTable(library)).Scan(&fts); err != nil {
		return false, err
	}
	if fts > 0 {
		//nolint:gosec // G202: the table name is built from an integer id
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+ftsTable(library)+` WHERE rowid IN (`+orphans+`)`, library); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM symbols WHERE id IN (`+orphans+`)`, library); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE libraries SET index_gen = index_gen + 1 WHERE id = ?`, library)
	return true, err
}

// SetReleaseLanguageVersion sets a release's language version (source "declared"); ErrNotFound without the release.
func (st *Store) SetReleaseLanguageVersion(ctx context.Context, tx *sql.Tx, library int64, version, lv string) error {
	res, err := tx.ExecContext(ctx, `UPDATE versions SET language_version = ?, language_version_source = 'declared'
        WHERE lib_id = ? AND version = ?`, lv, library, version)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

// SetGrant creates or changes a grant.
func (st *Store) SetGrant(ctx context.Context, tx *sql.Tx, library, account int64, level domain.GrantLevel, by, now int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO grants (library_id, account_id, level, granted_by, granted_at) VALUES (?, ?, ?, ?, ?)
        ON CONFLICT (library_id, account_id) DO UPDATE SET level = excluded.level, granted_by = excluded.granted_by,
        granted_at = excluded.granted_at`, library, account, string(level), by, now)
	return err
}

// RemoveGrant deletes a grant; false when there was none.
func (st *Store) RemoveGrant(ctx context.Context, tx *sql.Tx, library, account int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM grants WHERE library_id = ? AND account_id = ?`, library, account)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetVisibility changes a library's visibility.
func (st *Store) SetVisibility(ctx context.Context, tx *sql.Tx, library int64, v domain.Visibility) error {
	_, err := tx.ExecContext(ctx, `UPDATE libraries SET visibility = ? WHERE id = ? AND kind = 'library'`, string(v), library)
	return err
}

// SetOwner hands a library to another member, whose grant on it becomes unnecessary; ErrConflict when the new owner
// already has a library with that name.
func (st *Store) SetOwner(ctx context.Context, tx *sql.Tx, library, owner int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE libraries SET owner_id = ? WHERE id = ? AND kind = 'library'`, owner, library); err != nil {
		return conflict(err)
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM grants WHERE library_id = ? AND account_id = ?`, library, owner)
	return err
}

// Undocumented counts a library's public and protected methods, constructors and types, and those among them
// without any description: no doc comment prose and no submitted description (an empty description vector). Such
// an entry is found by its code, keywords and signature only. Entries still waiting for their vector are not counted.
func (st *Store) Undocumented(ctx context.Context, library int64) (missing, total int, err error) {
	err = st.db.R.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(v.vec) = 0), 0), COUNT(*) FROM vectors v
		JOIN symbols s ON s.id = v.symbol_id WHERE v.lib_id = ? AND v.channel = 'description'
		AND s.visibility IN ('public','protected') AND s.kind <> 'field'`, library).Scan(&missing, &total)
	return missing, total, err
}

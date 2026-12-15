package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"codeatlas/internal/domain"
)

const projectCols = `p.id, p.owner_id, p.slug, p.name, p.language, p.language_version, p.created_at, a.id, a.email, a.name`

func scanProject(sc interface{ Scan(...any) error }) (domain.ProjectInfo, error) {
	var p domain.ProjectInfo
	err := sc.Scan(&p.ID, &p.OwnerID, &p.Slug, &p.Name, &p.Language, &p.LanguageVersion, &p.CreatedAt, &p.Owner.ID, &p.Owner.Email, &p.Owner.Name)
	return p, err
}

// Project returns a project by id.
func (st *Store) Project(ctx context.Context, id int64) (domain.ProjectInfo, error) {
	p, err := scanProject(st.db.R.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects p JOIN account a ON a.id = p.owner_id
        WHERE p.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// ProjectBySlug returns a project by its slug.
func (st *Store) ProjectBySlug(ctx context.Context, slug string) (domain.ProjectInfo, error) {
	p, err := scanProject(st.db.R.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects p JOIN account a ON a.id = p.owner_id
        WHERE p.slug = ?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// IsProjectMember reports whether the project is shared with account.
func (st *Store) IsProjectMember(ctx context.Context, project, account int64) (bool, error) {
	var n int
	err := st.db.R.QueryRowContext(ctx, `SELECT count(*) FROM project_members WHERE project_id = ? AND account_id = ?`, project, account).Scan(&n)
	return n > 0, err
}

// VisibleProjects are the projects account owns or that are shared with it, by name.
func (st *Store) VisibleProjects(ctx context.Context, account int64) ([]domain.ProjectInfo, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT `+projectCols+` FROM projects p JOIN account a ON a.id = p.owner_id
        WHERE p.owner_id = :m OR EXISTS (SELECT 1 FROM project_members pm WHERE pm.project_id = p.id AND pm.account_id = :m)
        ORDER BY p.name, p.id`, sql.Named("m", account))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ProjectInfo
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProjectLibraries are a project's libraries by alias (working copies are not listed).
func (st *Store) ProjectLibraries(ctx context.Context, project int64) ([]domain.ProjectLibrary, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT pl.alias, pl.pinned_version, pl.library_id, l.name, l.language
        FROM project_libraries pl JOIN libraries l ON l.id = pl.library_id WHERE pl.project_id = ? AND l.kind = 'library'
        ORDER BY pl.alias`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ProjectLibrary
	for rows.Next() {
		var pl domain.ProjectLibrary
		if err := rows.Scan(&pl.Alias, &pl.Pinned, &pl.LibraryID, &pl.Name, &pl.Language); err != nil {
			return nil, err
		}
		out = append(out, pl)
	}
	return out, rows.Err()
}

// ReadableIDs are the ids of every library account may read.
func (st *Store) ReadableIDs(ctx context.Context, account int64) (map[int64]bool, error) {
	rows, err := st.db.R.QueryContext(ctx, readable, sql.Named("m", account))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ProjectMembers are the active members a project is shared with, by email.
func (st *Store) ProjectMembers(ctx context.Context, project int64) ([]domain.Person, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT a.id, a.email, a.name FROM project_members pm JOIN account a ON a.id = pm.account_id
        WHERE pm.project_id = ? AND `+activeMember+` ORDER BY a.email`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Person
	for rows.Next() {
		var p domain.Person
		if err := rows.Scan(&p.ID, &p.Email, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Workspace is account's working copy of a project (0 when there is none).
func (st *Store) Workspace(ctx context.Context, project, account int64) (int64, error) {
	var id int64
	err := st.db.R.QueryRowContext(ctx, `SELECT id FROM libraries WHERE kind = 'workspace' AND owner_id = ? AND workspace_project_id = ?`,
		account, project).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// HookSeen reports whether a file of account ever arrived through the editor hook for a project: the working copy
// was last written by the hook, or a hook request is still in the log.
func (st *Store) HookSeen(ctx context.Context, project, account int64) (bool, error) {
	var seen bool
	err := st.db.R.QueryRowContext(ctx, hookSeenSQL, account, project).Scan(&seen)
	return seen, err
}

// hookSeenSQL runs for every agent request (the connect briefing): both halves are index lookups, the second
// through the partial index req_hook.
const hookSeenSQL = `SELECT EXISTS (SELECT 1 FROM versions v JOIN libraries l ON l.id = v.lib_id
		WHERE l.kind = 'workspace' AND l.owner_id = ?1 AND l.workspace_project_id = ?2 AND v.channel = 'hook')
	OR EXISTS (SELECT 1 FROM requests WHERE account_id = ?1 AND project_id = ?2 AND channel = 'hook')`

// CreateProject adds a project; ErrConflict when the owner already has one with that name.
func (st *Store) CreateProject(ctx context.Context, tx *sql.Tx, owner int64, name, slug, language string, lv *string, now int64) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO projects (owner_id, name, slug, language, language_version, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		owner, name, slug, language, lv, now)
	if err != nil {
		return 0, conflict(err)
	}
	return res.LastInsertId()
}

// UpdateProject changes a project's name and language defaults; ErrConflict on a name the owner already uses.
func (st *Store) UpdateProject(ctx context.Context, tx *sql.Tx, id int64, name, language string, lv *string) error {
	_, err := tx.ExecContext(ctx, `UPDATE projects SET name = ?, language = ?, language_version = ? WHERE id = ?`, name, language, lv, id)
	return conflict(err)
}

// DeleteProject removes a project with its working copies, library list, sharing and connection credentials.
func (st *Store) DeleteProject(ctx context.Context, tx *sql.Tx, id int64) error {
	if err := st.deleteWorkspaces(ctx, tx, `workspace_project_id = ?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	return err
}

func (st *Store) deleteWorkspaces(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	ids, err := workspaceIDs(ctx, tx, where, args...)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := st.DeleteLibrary(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func workspaceIDs(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM libraries WHERE kind = 'workspace' AND `+where, args...) //nolint:gosec // G202: constant fragments only
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// PutProjectLibrary adds a library to a project or changes its alias and pin; ErrConflict when the alias is taken.
func (st *Store) PutProjectLibrary(ctx context.Context, tx *sql.Tx, project, library int64, alias string, pinned *string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO project_libraries (project_id, library_id, alias, pinned_version) VALUES (?, ?, ?, ?)
        ON CONFLICT (project_id, library_id) DO UPDATE SET alias = excluded.alias, pinned_version = excluded.pinned_version`,
		project, library, alias, pinned)
	return conflict(err)
}

// ProjectLibraryAlias is the alias a library has in a project ("" when it is not in it).
func (st *Store) ProjectLibraryAlias(ctx context.Context, project, library int64) (string, error) {
	var alias string
	err := st.db.R.QueryRowContext(ctx, `SELECT alias FROM project_libraries WHERE project_id = ? AND library_id = ?`, project, library).Scan(&alias)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return alias, err
}

// RemoveProjectLibrary takes a library out of a project; false when it was not in it.
func (st *Store) RemoveProjectLibrary(ctx context.Context, tx *sql.Tx, project, library int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM project_libraries WHERE project_id = ? AND library_id = ?`, project, library)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// AddProjectMember shares a project with account (no change when it already is).
func (st *Store) AddProjectMember(ctx context.Context, tx *sql.Tx, project, account, now int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO project_members (project_id, account_id, added_at) VALUES (?, ?, ?)
        ON CONFLICT DO NOTHING`, project, account, now)
	return err
}

// RemoveProjectMember ends sharing with account, revokes its connection credentials for the project and deletes its
// working copy of the project; false when the project was not shared with it.
func (st *Store) RemoveProjectMember(ctx context.Context, tx *sql.Tx, project, account, now int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM project_members WHERE project_id = ? AND account_id = ?`, project, account)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE credentials SET revoked_at = ? WHERE project_id = ? AND account_id = ? AND revoked_at IS NULL`,
		now, project, account); err != nil {
		return false, err
	}
	return true, st.deleteWorkspaces(ctx, tx, `workspace_project_id = ? AND owner_id = ?`, project, account)
}

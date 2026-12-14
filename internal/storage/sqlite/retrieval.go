package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"codeatlas/internal/domain"
)

// CreateWorkspace adds account's working copy of a project: a private library only its owner can read.
func (st *Store) CreateWorkspace(ctx context.Context, tx *sql.Tx, account, project int64, language string, now int64) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO libraries (owner_id, name, language, kind, workspace_project_id, created_at)
		VALUES (?, ?, ?, 'workspace', ?, ?)`, account, "workspace-"+strconv.FormatInt(project, 10)+"-"+strconv.FormatInt(account, 10),
		language, project, now)
	if err != nil {
		return 0, conflict(err)
	}
	return res.LastInsertId()
}

// LibraryLanguage is the language of a library or working copy.
func (st *Store) LibraryLanguage(ctx context.Context, id int64) (string, error) {
	var lang string
	err := st.db.R.QueryRowContext(ctx, `SELECT language FROM libraries WHERE id = ?`, id).Scan(&lang)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return lang, err
}

// LogRequest stores one request of a member's history.
func (st *Store) LogRequest(ctx context.Context, r domain.Request) (int64, error) {
	var id int64
	err := st.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO requests (at, account_id, project_id, channel, tool, query, args, scope,
			verdict, best_similarity, n_results, results, ms, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.At, r.AccountID, r.ProjectID, r.Channel, r.Tool, r.Query, r.Args, r.Scope, r.Verdict, r.BestSimilarity,
			r.NResults, r.Results, r.Ms, r.Error)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// RecentSearches are account's newest successful searches in a project since a time (unix milliseconds), newest first.
func (st *Store) RecentSearches(ctx context.Context, account, project, since int64, limit int) ([]domain.Request, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT id, at, coalesce(query, ''), coalesce(args, '{}'), coalesce(results, '[]')
		FROM requests WHERE account_id = ? AND project_id = ? AND tool = 'search' AND at >= ? AND error IS NULL
		ORDER BY at DESC, id DESC LIMIT ?`, account, project, since, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Request
	for rows.Next() {
		r := domain.Request{AccountID: account, ProjectID: &project, Tool: "search"}
		if err := rows.Scan(&r.ID, &r.At, &r.Query, &r.Args, &r.Results); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddNote stores a note on an entry name.
func (st *Store) AddNote(ctx context.Context, n domain.Note) (int64, error) {
	var id int64
	err := st.db.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO notes (lib_id, fqn, version_range, text, author_account_id, author,
			project_id, kind, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, n.LibraryID, n.FQN, n.Versions, n.Text,
			n.AuthorAccountID, n.Author, n.ProjectID, n.Kind, n.CreatedAt)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

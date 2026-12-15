package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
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

// RecentSearches are account's newest successful searches in a project since a time (unix milliseconds) whose
// outcome is not known yet, newest first. A search gets one outcome: once it is known, later edits are about
// something else.
func (st *Store) RecentSearches(ctx context.Context, account, project, since int64, limit int) ([]domain.Request, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT id, at, coalesce(query, ''), coalesce(args, '{}'), coalesce(results, '[]')
		FROM requests WHERE account_id = ? AND project_id = ? AND tool = 'search' AND at >= ? AND error IS NULL
		AND NOT EXISTS (SELECT 1 FROM search_outcomes o WHERE o.request_id = requests.id)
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

// Notes are the notes on an entry name in a library, oldest first.
func (st *Store) Notes(ctx context.Context, lib int64, fqn string) ([]domain.Note, error) {
	return st.notes(ctx, `WHERE lib_id = ? AND fqn = ? ORDER BY created_at, id`, lib, fqn)
}

// Note reads one note; ErrNotFound when there is none.
func (st *Store) Note(ctx context.Context, id int64) (domain.Note, error) {
	ns, err := st.notes(ctx, `WHERE id = ?`, id)
	if err != nil {
		return domain.Note{}, err
	}
	if len(ns) == 0 {
		return domain.Note{}, ErrNotFound
	}
	return ns[0], nil
}

func (st *Store) notes(ctx context.Context, where string, args ...any) ([]domain.Note, error) {
	q := `SELECT id, lib_id, fqn, version_range, text, author, author_account_id, project_id, kind, created_at FROM notes ` + where //nolint:gosec // G202: fixed conditions
	rows, err := st.db.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Note
	for rows.Next() {
		var n domain.Note
		if err := rows.Scan(&n.ID, &n.LibraryID, &n.FQN, &n.Versions, &n.Text, &n.Author, &n.AuthorAccountID, &n.ProjectID,
			&n.Kind, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// DeleteNote removes a note.
func (st *Store) DeleteNote(ctx context.Context, id int64) error {
	return st.db.InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE id = ?`, id)
		return err
	})
}

// Requests are account's own requests, newest first, before the request id before (0: from the newest).
func (st *Store) Requests(ctx context.Context, account int64, limit int, before int64) ([]domain.Request, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT r.id, r.at, r.project_id, coalesce(p.name, ''), r.channel, r.tool,
		coalesce(r.query, ''), coalesce(r.args, '{}'), coalesce(r.scope, 'null'), r.verdict, r.best_similarity,
		coalesce(r.n_results, 0), coalesce(r.results, '[]'), coalesce(r.ms, 0), r.error
		FROM requests r LEFT JOIN projects p ON p.id = r.project_id
		WHERE r.account_id = ? AND (? = 0 OR r.id < ?) ORDER BY r.id DESC LIMIT ?`, account, before, before, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Request
	for rows.Next() {
		r := domain.Request{AccountID: account}
		if err := rows.Scan(&r.ID, &r.At, &r.ProjectID, &r.ProjectName, &r.Channel, &r.Tool, &r.Query, &r.Args, &r.Scope,
			&r.Verdict, &r.BestSimilarity, &r.NResults, &r.Results, &r.Ms, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Reads are the entries account opened with get_symbol in a project since a time (unix milliseconds): the name each
// call resolved to and when, oldest first.
func (st *Store) Reads(ctx context.Context, account, project, since int64) ([]domain.Read, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT at, coalesce(results, '[]') FROM requests
		WHERE account_id = ? AND project_id = ? AND tool = 'get_symbol' AND at >= ? AND error IS NULL ORDER BY at, id`, account, project, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Read
	for rows.Next() {
		var at int64
		var res string
		if err := rows.Scan(&at, &res); err != nil {
			return nil, err
		}
		var names []struct {
			FQN string `json:"fqn"`
		}
		_ = json.Unmarshal([]byte(res), &names)
		for _, n := range names {
			if n.FQN != "" {
				out = append(out, domain.Read{At: at, FQN: n.FQN})
			}
		}
	}
	return out, rows.Err()
}

// SaveOutcome records what came of a search, once: a later edit does not change a known outcome. It answers whether
// the outcome is new.
func (st *Store) SaveOutcome(ctx context.Context, o domain.Outcome) (bool, error) {
	res, err := st.db.W.ExecContext(ctx, `INSERT OR IGNORE INTO search_outcomes (request_id, account_id, project_id, at, outcome, fqn, firm, detail)
		SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM requests WHERE id = ?)`,
		o.RequestID, o.AccountID, o.ProjectID, o.At, o.Outcome, o.FQN, o.Firm, o.Detail, o.RequestID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Outcomes are account's searches with a known outcome in a project, newest first, each with its query and sketch.
func (st *Store) Outcomes(ctx context.Context, account, project int64, limit int) ([]domain.Outcome, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT o.request_id, o.at, o.outcome, o.fqn, o.firm, o.detail, r.at, coalesce(r.query, ''),
		coalesce(r.args, '{}'), coalesce(r.verdict, '') FROM search_outcomes o JOIN requests r ON r.id = o.request_id
		WHERE o.account_id = ? AND o.project_id = ? ORDER BY o.at DESC, o.request_id DESC LIMIT ?`, account, project, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Outcome
	for rows.Next() {
		o := domain.Outcome{AccountID: account, ProjectID: project}
		if err := rows.Scan(&o.RequestID, &o.At, &o.Outcome, &o.FQN, &o.Firm, &o.Detail, &o.SearchedAt, &o.Query, &o.Args, &o.Verdict); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

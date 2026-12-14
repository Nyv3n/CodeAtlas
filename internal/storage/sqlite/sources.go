package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"codeatlas/internal/domain"
)

// SourceHosts lists the permitted Git hosts by name.
func (st *Store) SourceHosts(ctx context.Context) ([]domain.SourceHost, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT host, platform, internal, added_at FROM source_hosts ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.SourceHost{}
	for rows.Next() {
		var h domain.SourceHost
		if err := rows.Scan(&h.Host, &h.Platform, &h.Internal, &h.AddedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SourceHost reads one permitted host; ErrNotFound when it is not permitted.
func (st *Store) SourceHost(ctx context.Context, host string) (domain.SourceHost, error) {
	var h domain.SourceHost
	err := st.db.R.QueryRowContext(ctx, `SELECT host, platform, internal, added_at FROM source_hosts WHERE host = ?`, host).
		Scan(&h.Host, &h.Platform, &h.Internal, &h.AddedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	return h, err
}

// PutSourceHost adds or replaces a permitted host.
func (st *Store) PutSourceHost(ctx context.Context, tx *sql.Tx, h domain.SourceHost, by int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO source_hosts (host, platform, internal, added_by, added_at)
		VALUES (?, ?, ?, ?, ?)`, h.Host, h.Platform, h.Internal, sql.NullInt64{Int64: by, Valid: by > 0}, h.AddedAt)
	return err
}

// DeleteSourceHost withdraws a host; false when it was not permitted.
func (st *Store) DeleteSourceHost(ctx context.Context, tx *sql.Tx, host string) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM source_hosts WHERE host = ?`, host)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// PutSourceLink links a library to a repository with a sealed token entered by account.
func (st *Store) PutSourceLink(ctx context.Context, tx *sql.Tx, library int64, url string, sealed []byte, account, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO source_links (library_id, url, token_sealed, token_by, state, linked_by, linked_at)
		VALUES (?, ?, ?, ?, 'ok', ?, ?)`, library, url, sealed, account, account, at)
	return err
}

// DeleteSourceLink removes a library's link; false when it had none.
func (st *Store) DeleteSourceLink(ctx context.Context, tx *sql.Tx, library int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `DELETE FROM source_links WHERE library_id = ?`, library)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SourceLinkSecret reads a library's link with its sealed token; ErrNotFound when it has none.
func (st *Store) SourceLinkSecret(ctx context.Context, library int64) (domain.SourceLink, error) {
	l := domain.SourceLink{LibraryID: library}
	err := st.db.R.QueryRowContext(ctx, `SELECT url, token_sealed, state FROM source_links WHERE library_id = ?`, library).
		Scan(&l.URL, &l.TokenSealed, &l.State)
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, err
}

// RecordFetch stores the outcome of a fetch ("ok" or the reason it failed); a failure also marks the link failed.
func (st *Store) RecordFetch(ctx context.Context, library int64, status string, at int64) error {
	return st.db.InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE source_links SET last_fetch_at = ?, last_fetch_status = ?,
			state = CASE WHEN token_sealed IS NULL THEN 'token_missing' WHEN ? = 'ok' THEN 'ok' ELSE 'failed' END
			WHERE library_id = ?`, at, status, status, library)
		return err
	})
}

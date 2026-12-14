package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"codeatlas/internal/domain"
)

// CreateCredential stores a credential's hash and metadata.
func (st *Store) CreateCredential(ctx context.Context, tx *sql.Tx, c domain.Credential, hash [32]byte) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO credentials (hash, kind, account_id, project_id, library_id, label, hint, via, created_at, expires_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, hash[:], c.Kind, c.AccountID, c.ProjectID, c.LibraryID, c.Label, c.Hint, c.Via,
		c.CreatedAt, c.ExpiresAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

//nolint:gosec // G101: column names, not a credential
const credentialCols = `c.id, c.kind, c.account_id, c.project_id, c.library_id, l.name, c.label, c.hint, c.via, c.created_at,
    c.expires_at, c.last_used_at, c.revoked_at`

func scanCredential(sc interface{ Scan(...any) error }) (domain.Credential, error) {
	var c domain.Credential
	err := sc.Scan(&c.ID, &c.Kind, &c.AccountID, &c.ProjectID, &c.LibraryID, &c.Library, &c.Label, &c.Hint, &c.Via, &c.CreatedAt,
		&c.ExpiresAt, &c.LastUsedAt, &c.RevokedAt)
	return c, err
}

// Credentials are account's credentials of one kind, newest first; project narrows connection credentials.
func (st *Store) Credentials(ctx context.Context, account int64, kind string, project int64) ([]domain.Credential, error) {
	rows, err := st.db.R.QueryContext(ctx, `SELECT `+credentialCols+` FROM credentials c LEFT JOIN libraries l ON l.id = c.library_id
        WHERE c.account_id = ? AND c.kind = ? AND (? = 0 OR c.project_id = ?) ORDER BY c.id DESC`, account, kind, project, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Credential
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Credential returns one credential by id.
func (st *Store) Credential(ctx context.Context, id int64) (domain.Credential, error) {
	c, err := scanCredential(st.db.R.QueryRowContext(ctx, `SELECT `+credentialCols+` FROM credentials c
        LEFT JOIN libraries l ON l.id = c.library_id WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// CredentialByHash returns the credential with this hash.
func (st *Store) CredentialByHash(ctx context.Context, hash [32]byte) (domain.Credential, error) {
	c, err := scanCredential(st.db.R.QueryRowContext(ctx, `SELECT `+credentialCols+` FROM credentials c
        LEFT JOIN libraries l ON l.id = c.library_id WHERE c.hash = ?`, hash[:]))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// RevokeCredential revokes a credential; false when it already was.
func (st *Store) RevokeCredential(ctx context.Context, tx *sql.Tx, id, now int64) (bool, error) {
	res, err := tx.ExecContext(ctx, `UPDATE credentials SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TouchCredential records a use, at most once a minute.
func (st *Store) TouchCredential(ctx context.Context, id, now int64) error {
	_, err := st.db.W.ExecContext(ctx, `UPDATE credentials SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at <= ?)`,
		now, id, now-60_000)
	return err
}

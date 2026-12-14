package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/Nyv3n/webmcp-kit/auth/allowlist"
)

// revokeHook ends one kind of access a person holds in CodeAtlas, inside the kit's removal transaction.
type revokeHook struct {
	kind, label string
	count       string // SELECT count(*) ... WHERE ... :a (the account) and :now
	items       string // SELECT name, hint ... (optional), same parameters
	revoke      string // the change, same parameters
	st          *Store
	now         func() time.Time
}

func (h revokeHook) Kind() string  { return h.kind }
func (h revokeHook) Label() string { return h.label }

func (h revokeHook) args(accountID int64) []any {
	return []any{sql.Named("a", accountID), sql.Named("now", h.now().UnixMilli())}
}

func (h revokeHook) Count(ctx context.Context, accountID int64) (int, []allowlist.Item, error) {
	var n int
	if err := h.st.db.R.QueryRowContext(ctx, h.count, h.args(accountID)...).Scan(&n); err != nil {
		return 0, nil, err
	}
	if h.items == "" || n == 0 {
		return n, nil, nil
	}
	rows, err := h.st.db.R.QueryContext(ctx, h.items, h.args(accountID)...)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]allowlist.Item, 0, n)
	for rows.Next() {
		var it allowlist.Item
		if err := rows.Scan(&it.Name, &it.Hint); err != nil {
			return 0, nil, err
		}
		items = append(items, it)
	}
	return n, items, rows.Err()
}

func (h revokeHook) Revoke(ctx context.Context, tx *sql.Tx, accountID int64) (int, error) {
	res, err := tx.ExecContext(ctx, h.revoke, h.args(accountID)...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// RevokeHooks are CodeAtlas's steps of the removal cascade (FR-104): connection credentials and indexing tokens are
// revoked, library grants, project memberships and working copies deleted, and Git access tokens the person entered
// cleared (their links become token_missing). Libraries, projects and notes stay.
func (st *Store) RevokeHooks(now func() time.Time) []allowlist.RevokeHook {
	cred := func(credKind, kind, label string) revokeHook {
		where := `account_id = :a AND kind = '` + credKind + `' AND revoked_at IS NULL AND expires_at > :now`
		return revokeHook{kind: kind, label: label,
			count:  `SELECT count(*) FROM credentials WHERE ` + where,
			items:  `SELECT CASE label WHEN '' THEN '(no label)' ELSE label END, hint FROM credentials WHERE ` + where + ` ORDER BY id`,
			revoke: `UPDATE credentials SET revoked_at = :now WHERE ` + where}
	}
	hooks := []revokeHook{
		cred("connection", "connection_credential", "Agent connections"),
		cred("indexing", "indexing_token", "Indexing tokens"),
		{kind: "library_grant", label: "Library grants",
			count:  `SELECT count(*) FROM grants WHERE account_id = :a`,
			items:  `SELECT l.name, g.level FROM grants g JOIN libraries l ON l.id = g.library_id WHERE g.account_id = :a ORDER BY l.name`,
			revoke: `DELETE FROM grants WHERE account_id = :a`},
		{kind: "project_membership", label: "Shared projects",
			count:  `SELECT count(*) FROM project_members WHERE account_id = :a`,
			items:  `SELECT p.name, '' FROM project_members pm JOIN projects p ON p.id = pm.project_id WHERE pm.account_id = :a ORDER BY p.name`,
			revoke: `DELETE FROM project_members WHERE account_id = :a`},
		{kind: "working_copy", label: "Working copies",
			count:  `SELECT count(*) FROM libraries WHERE owner_id = :a AND kind = 'workspace'`,
			revoke: `DELETE FROM libraries WHERE owner_id = :a AND kind = 'workspace'`},
		{kind: "git_token", label: "Git access tokens",
			count: `SELECT count(*) FROM source_links WHERE token_by = :a AND token_sealed IS NOT NULL`,
			items: `SELECT l.name, s.url FROM source_links s JOIN libraries l ON l.id = s.library_id
                WHERE s.token_by = :a AND s.token_sealed IS NOT NULL ORDER BY l.name`,
			revoke: `UPDATE source_links SET token_sealed = NULL, state = 'token_missing' WHERE token_by = :a AND token_sealed IS NOT NULL`},
	}
	out := make([]allowlist.RevokeHook, len(hooks))
	for i, h := range hooks {
		h.st, h.now = st, now
		out[i] = h
	}
	return out
}

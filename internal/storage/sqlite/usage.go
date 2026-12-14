package sqlite

import (
	"context"

	"codeatlas/internal/domain"
)

// Usage counts requests since a time (unix ms) per member and per tool and channel, plus the catalog's sizes.
func (st *Store) Usage(ctx context.Context, since int64) (domain.Usage, error) {
	var u domain.Usage
	err := st.db.R.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM account WHERE disabled_at IS NULL), (SELECT COUNT(*) FROM libraries),
		(SELECT COUNT(*) FROM versions), (SELECT COUNT(*) FROM symbols), (SELECT COUNT(*) FROM projects)`).
		Scan(&u.Totals.Members, &u.Totals.Libraries, &u.Totals.Releases, &u.Totals.Entries, &u.Totals.Projects)
	if err != nil {
		return u, err
	}
	rows, err := st.db.R.QueryContext(ctx, `SELECT a.email, COUNT(*), COUNT(r.error), SUM(r.tool = 'search'),
		SUM(r.tool = 'search' AND r.verdict = 'weak'), ROUND(coalesce(AVG(r.ms), 0), 1), MAX(r.at)
		FROM requests r JOIN account a ON a.id = r.account_id WHERE r.at >= ? GROUP BY a.id ORDER BY 2 DESC, a.email`, since)
	if err != nil {
		return u, err
	}
	defer func() { _ = rows.Close() }()
	u.Members = []domain.MemberUsage{}
	for rows.Next() {
		var m domain.MemberUsage
		if err := rows.Scan(&m.Email, &m.Requests, &m.Errors, &m.Searches, &m.NothingSimilar, &m.AvgMS, &m.LastAt); err != nil {
			return u, err
		}
		u.Members = append(u.Members, m)
	}
	if err := rows.Err(); err != nil {
		return u, err
	}
	tools, err := st.db.R.QueryContext(ctx, `SELECT tool, channel, COUNT(*), ROUND(coalesce(AVG(ms), 0), 1), ROUND(coalesce(MAX(ms), 0), 1)
		FROM requests WHERE at >= ? GROUP BY tool, channel ORDER BY 3 DESC, tool, channel`, since)
	if err != nil {
		return u, err
	}
	defer func() { _ = tools.Close() }()
	u.Tools = []domain.ToolUsage{}
	for tools.Next() {
		var t domain.ToolUsage
		if err := tools.Scan(&t.Tool, &t.Channel, &t.Requests, &t.AvgMS, &t.MaxMS); err != nil {
			return u, err
		}
		u.Tools = append(u.Tools, t)
	}
	return u, tools.Err()
}

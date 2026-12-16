package sqlite

import "context"

// PurgeRequests deletes request history older than before (unix ms), except searches with a known outcome.
func (st *Store) PurgeRequests(ctx context.Context, before int64) (int64, error) {
	return st.purge(ctx, `DELETE FROM requests WHERE at < ? AND id NOT IN (SELECT request_id FROM search_outcomes)`, before)
}

// PurgeOutcomes deletes searches with a known outcome, and the outcome with them, older than before (unix ms).
func (st *Store) PurgeOutcomes(ctx context.Context, before int64) (int64, error) {
	return st.purge(ctx, `DELETE FROM requests WHERE at < ? AND id IN (SELECT request_id FROM search_outcomes)`, before)
}

// PurgeCredentials deletes credentials that stopped working (revoked or expired) before the given time (unix ms).
func (st *Store) PurgeCredentials(ctx context.Context, before int64) (int64, error) {
	return st.purge(ctx, `DELETE FROM credentials WHERE coalesce(revoked_at, expires_at) < ? AND (revoked_at IS NOT NULL OR expires_at < ?)`,
		before, before)
}

// PurgeJobs deletes finished jobs that ended before the given time (unix ms).
func (st *Store) PurgeJobs(ctx context.Context, before int64) (int64, error) {
	return st.purge(ctx, `DELETE FROM jobs WHERE status IN ('done', 'failed') AND finished_at < ?`, before)
}

func (st *Store) purge(ctx context.Context, q string, args ...any) (int64, error) {
	res, err := st.db.W.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

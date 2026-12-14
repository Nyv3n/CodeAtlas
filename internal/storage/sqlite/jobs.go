package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"codeatlas/internal/domain"
)

// Refusals when a job is submitted.
var (
	ErrReleaseBusy = domain.ErrReleaseBusy
	ErrJobsFull    = domain.ErrJobsFull
)

// CreateJob queues a job unless its release is already being indexed or maxWaiting jobs wait or run.
func (st *Store) CreateJob(ctx context.Context, j domain.Job, maxWaiting int) (int64, error) {
	spec, err := json.Marshal(j.Spec)
	if err != nil {
		return 0, err
	}
	var id int64
	err = st.db.InTx(ctx, func(tx *sql.Tx) error {
		var n int
		if j.LibraryID != nil {
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE library_id = ? AND version = ?
				AND status IN ('queued', 'running')`, *j.LibraryID, j.Version).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return ErrReleaseBusy
			}
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE status IN ('queued', 'running')`).Scan(&n); err != nil {
			return err
		}
		if n >= maxWaiting {
			return ErrJobsFull
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO jobs (kind, library_id, version, status, spec, created_by, created_at)
			VALUES (?, ?, ?, 'queued', ?, ?, ?)`, j.Kind, j.LibraryID, j.Version, string(spec), j.CreatedBy, j.CreatedAt)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// Job reads one job; ErrNotFound when there is none.
func (st *Store) Job(ctx context.Context, id int64) (domain.Job, error) {
	var j domain.Job
	var version sql.NullString
	var counts, spec string
	err := st.db.R.QueryRowContext(ctx, `SELECT id, kind, library_id, version, status, progress, counts, error, spec, created_by,
		created_at, finished_at FROM jobs WHERE id = ?`, id).Scan(&j.ID, &j.Kind, &j.LibraryID, &version, &j.Status, &j.Progress,
		&counts, &j.Error, &spec, &j.CreatedBy, &j.CreatedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	if err != nil {
		return j, err
	}
	j.Version = version.String
	_ = json.Unmarshal([]byte(counts), &j.Counts)
	_ = json.Unmarshal([]byte(spec), &j.Spec)
	if j.Counts == nil {
		j.Counts = map[string]any{}
	}
	return j, nil
}

// SetJobProgress records how far a job got and marks it running.
func (st *Store) SetJobProgress(ctx context.Context, id int64, progress string) error {
	return st.db.InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'running', progress = ? WHERE id = ?`, progress, id)
		return err
	})
}

// FinishJob ends a job as done (with counts) or failed (with a message safe to show).
func (st *Store) FinishJob(ctx context.Context, id int64, counts map[string]any, failure *string, at int64) error {
	raw, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	status, progress := domain.JobDone, "done"
	if failure != nil {
		status, progress = domain.JobFailed, "failed"
	}
	return st.db.InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE jobs SET status = ?, progress = ?, counts = ?, error = ?, finished_at = ? WHERE id = ?`,
			status, progress, string(raw), failure, at, id)
		return err
	})
}

// FailUnfinished fails the jobs a previous process left queued or running: their work cannot be resumed.
func (st *Store) FailUnfinished(ctx context.Context, at int64) error {
	return st.db.InTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'failed', progress = 'failed', error = 'interrupted by a restart of the service: submit it again',
			finished_at = ? WHERE status IN ('queued', 'running')`, at)
		return err
	})
}

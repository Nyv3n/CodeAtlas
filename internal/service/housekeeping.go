package service

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Retention of CodeAtlas's own data (feature 001, unchanged): dead credentials and finished jobs.
const (
	DeadCredentialDays = 7
	FinishedJobDays    = 30
)

// HousekeepingStore deletes data past its retention.
type HousekeepingStore interface {
	PurgeRequests(ctx context.Context, before int64) (int64, error)
	PurgeOutcomes(ctx context.Context, before int64) (int64, error)
	PurgeCredentials(ctx context.Context, before int64) (int64, error)
	PurgeJobs(ctx context.Context, before int64) (int64, error)
}

// Housekeeping deletes what is past its retention: request history (searches with a known outcome later than the
// rest), dead credentials, finished jobs, and through the
// kit's sweeps audit entries, expired sessions, sign-in codes and device requests.
type Housekeeping struct {
	St          HousekeepingStore
	RequestDays int
	OutcomeDays int                           // searches with a known outcome; 0: as RequestDays
	Kit         []func(context.Context) error // the kit's sweeps
	Log         *slog.Logger
	Now         func() time.Time
}

// Run deletes everything past its retention once; it goes on after a failing step and returns all failures.
func (h *Housekeeping) Run(ctx context.Context) error {
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}
	before := func(days int) int64 { return now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli() }
	var errs []error
	for _, p := range []struct {
		what string
		f    func(context.Context, int64) (int64, error)
		at   int64
	}{
		{"request history", h.St.PurgeRequests, before(h.RequestDays)},
		{"searches with a known outcome", h.St.PurgeOutcomes, before(max(h.OutcomeDays, h.RequestDays))},
		{"dead credentials", h.St.PurgeCredentials, before(DeadCredentialDays)},
		{"finished jobs", h.St.PurgeJobs, before(FinishedJobDays)},
	} {
		n, err := p.f(ctx, p.at)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if n > 0 && h.Log != nil {
			h.Log.InfoContext(ctx, "deleted past retention", "what", p.what, "count", n)
		}
	}
	for _, f := range h.Kit {
		if err := f(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Every runs Run at once and then every interval until ctx ends; failures are logged.
func (h *Housekeeping) Every(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := h.Run(ctx); err != nil && ctx.Err() == nil && h.Log != nil {
			h.Log.ErrorContext(ctx, "housekeeping failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

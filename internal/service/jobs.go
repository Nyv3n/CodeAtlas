package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"codeatlas/internal/domain"
	"codeatlas/internal/embed"
	"codeatlas/internal/index"
	"codeatlas/internal/settings"
)

// Indexing jobs: bulk work (an archive, a fetch from a Git host) that must not hold up lookups. A job is a row plus,
// for an archive, a payload file in the data directory; a bounded pool of workers runs them. A release is written in
// one transaction, so a job that fails leaves the index as it was. Jobs a stopped process left unfinished are failed
// at the next start (their payloads are gone with them).

// MaxWaitingJobs bounds the jobs queued or running at once.
const MaxWaitingJobs = 20

// JobStore persists jobs.
type JobStore interface {
	CreateJob(ctx context.Context, j domain.Job, maxWaiting int) (int64, error)
	Job(ctx context.Context, id int64) (domain.Job, error)
	SetJobProgress(ctx context.Context, id int64, progress string) error
	FinishJob(ctx context.Context, id int64, counts map[string]any, failure *string, at int64) error
	FailUnfinished(ctx context.Context, at int64) error
	LibraryLanguage(ctx context.Context, id int64) (string, error)
}

// Fetcher downloads a library's linked repository at a ref as an archive (git_fetch jobs).
type Fetcher interface {
	Fetch(ctx context.Context, library int64, ref string, maxBytes int64) ([]byte, error)
}

// Jobs runs indexing jobs.
type Jobs struct {
	St     JobStore
	Index  index.DB
	Emb    embed.Embedder
	Limits settings.Limits
	Dir    string // payload files
	Fetch  Fetcher
	Log    *slog.Logger
	Now    func() time.Time

	queue chan int64
	wg    sync.WaitGroup
	stop  context.CancelFunc
}

// Start fails what a previous process left unfinished and starts n workers.
func (j *Jobs) Start(ctx context.Context, n int) error {
	if err := os.MkdirAll(j.Dir, 0o700); err != nil {
		return err
	}
	if err := j.St.FailUnfinished(ctx, j.now().UnixMilli()); err != nil {
		return err
	}
	if old, _ := filepath.Glob(filepath.Join(j.Dir, "*.bin")); len(old) > 0 {
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	ctx, j.stop = context.WithCancel(context.WithoutCancel(ctx))
	j.queue = make(chan int64, MaxWaitingJobs)
	for range max(n, 1) {
		j.wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case id := <-j.queue:
					j.run(ctx, id)
				}
			}
		})
	}
	return nil
}

// Close stops the workers after the job each is running.
func (j *Jobs) Close() {
	if j.stop != nil {
		j.stop()
		j.wg.Wait()
	}
}

func (j *Jobs) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

func (j *Jobs) payload(id int64) string {
	return filepath.Join(j.Dir, strconv.FormatInt(id, 10)+".bin")
}

// Submit queues a job; payload (an archive) is kept in the data directory until the job ends.
func (j *Jobs) Submit(ctx context.Context, kind string, library int64, version string, spec map[string]any, by int64, payload []byte) (int64, error) {
	id, err := j.St.CreateJob(ctx, domain.Job{Kind: kind, LibraryID: &library, Version: version, Spec: spec, CreatedBy: &by,
		CreatedAt: j.now().UnixMilli()}, MaxWaitingJobs)
	if err != nil {
		return 0, err
	}
	if payload != nil {
		if err := os.WriteFile(j.payload(id), payload, 0o600); err != nil {
			msg := "internal error (payload)"
			_ = j.St.FinishJob(ctx, id, map[string]any{}, &msg, j.now().UnixMilli())
			return 0, err
		}
	}
	j.queue <- id // never blocks: at most MaxWaitingJobs are queued or running
	return id, nil
}

// failure is a reason safe to show to the sender.
type failure string

func (f failure) Error() string { return string(f) }

func (j *Jobs) run(ctx context.Context, id int64) {
	defer func() { _ = os.Remove(j.payload(id)) }()
	start := j.now()
	counts, err := j.do(ctx, id)
	var msg *string
	if err != nil {
		var f failure
		var ae index.ArchiveError
		var in InputError
		s := ""
		switch {
		case errors.As(err, &f), errors.As(err, &ae), errors.As(err, &in):
			s = err.Error()
		default: // unexpected: say that it failed, not how (details belong in the log)
			s = "internal error"
			j.Log.ErrorContext(ctx, "indexing job failed", "job", id, "err", err)
		}
		if len(s) > 500 {
			s = s[:500]
		}
		msg, counts = &s, map[string]any{}
	} else {
		counts["seconds"] = float64(j.now().Sub(start).Milliseconds()) / 1000
	}
	if err := j.St.FinishJob(context.WithoutCancel(ctx), id, counts, msg, j.now().UnixMilli()); err != nil {
		j.Log.ErrorContext(ctx, "recording a job's end", "job", id, "err", err)
	}
}

func (j *Jobs) do(ctx context.Context, id int64) (map[string]any, error) {
	job, err := j.St.Job(ctx, id)
	if err != nil || job.LibraryID == nil {
		return nil, errors.Join(failure("the job no longer exists"), err)
	}
	lib := *job.LibraryID
	language, err := j.St.LibraryLanguage(ctx, lib)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, failure("the library no longer exists")
	}
	if err != nil {
		return nil, err
	}
	if err := j.St.SetJobProgress(ctx, id, "reading"); err != nil {
		return nil, err
	}
	var data []byte
	strip, _ := job.Spec["strip_root"].(bool)
	switch job.Kind {
	case "git_fetch":
		if j.Fetch == nil {
			return nil, failure("fetching from Git hosts is not set up")
		}
		if err := j.St.SetJobProgress(ctx, id, "fetching"); err != nil {
			return nil, err
		}
		ref, _ := job.Spec["ref"].(string)
		if data, err = j.Fetch.Fetch(ctx, lib, ref, int64(j.Limits.ArchiveMB)<<20); err != nil {
			return nil, err
		}
		strip = true
	default:
		if data, err = os.ReadFile(j.payload(id)); err != nil {
			return nil, failure("the uploaded archive is gone (the server restarted)")
		}
	}
	a, err := index.ReadArchive(bytes.NewReader(data), language, index.ArchiveLimits{ArchiveMB: j.Limits.ArchiveMB,
		ArchiveFiles: j.Limits.ArchiveFiles, FileMB: j.Limits.FileMB}, strip)
	if err != nil {
		return nil, err
	}
	if len(a.Sources) == 0 {
		return nil, failure("the archive contains no source files of the library's language")
	}
	if err := j.St.SetJobProgress(ctx, id, fmt.Sprintf("indexing %d files", len(a.Sources))); err != nil {
		return nil, err
	}
	channel, _ := job.Spec["channel"].(string)
	lv, _ := job.Spec["language_version"].(string)
	rel := index.Release{Library: lib, Language: language, Version: job.Version, Sources: a.Sources, BuildFiles: a.Build,
		LanguageVersion: lv, Channel: channel, IndexedBy: job.CreatedBy, Now: j.Now}
	if ref, ok := job.Spec["source_ref"].(string); ok {
		rel.SourceRef = &ref
	}
	unlock := lockRelease(lib, job.Version)
	rep, err := index.WriteRelease(ctx, j.Index.Tx, rel)
	unlock()
	if err != nil {
		return nil, err
	}
	embedded, err := index.EmbedMissing(ctx, j.Index, j.Emb, lib)
	if err != nil {
		return nil, err
	}
	return map[string]any{"files": rep.Files, "symbols": rep.Symbols, "new_entries": rep.NewEntries,
		"reused_from_other_versions": rep.Reused, "removed_entries": rep.Removed, "callsites": rep.Callsites,
		"callsites_resolved": rep.Resolved, "embedded": embedded, "language_version": rep.LanguageVersion,
		"language_version_source": rep.LanguageVersionSource, "skipped": a.Report.Skipped, "skipped_total": a.Report.SkippedTotal}, nil
}

// One writer per release at a time: jobs, file batches, the editor hook and reindex read a release's files and write
// it back, which must not interleave.
var releaseLocks sync.Map // "lib\x00version" → *sync.Mutex

func lockRelease(lib int64, version string) func() {
	m, _ := releaseLocks.LoadOrStore(strconv.FormatInt(lib, 10)+"\x00"+version, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

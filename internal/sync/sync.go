package sync

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/uploader"
)

const (
	mayhemQueueID     = 2400
	backfillBegin     = 0
	backfillEnd       = 50
	latestBegin       = 0
	latestEnd         = 1
	reconcileEnd      = 20
	drainInterval     = 1 * time.Second
	reconcileInterval = 5 * time.Minute
)

// ErrUnauthorized is returned by Run when the uploader receives HTTP 401 so the caller can re-pair.
var ErrUnauthorized = errors.New("sync: uploader returned unauthorized")

// ErrNotLinked is returned by Run when the uploader receives HTTP 403 so the caller can re-link.
var ErrNotLinked = errors.New("sync: uploader returned account not linked")

// Client is the minimal LCU REST client interface required by the sync loop.
type Client interface {
	CurrentSummoner(ctx context.Context) (lcu.Summoner, error)
	MatchList(ctx context.Context, puuid string, begin, end int) ([]lcu.MatchSummary, error)
	Game(ctx context.Context, gameID int64) (json.RawMessage, error)
}

// Queue is the minimal persistent retry queue interface required by the sync loop.
type Queue interface {
	Enqueue(gameID int64, platformID string) bool
	Next() (queue.Item, bool)
	MarkSent(gameID int64) error
	MarkFailed(gameID int64) error
}

// Uploader is the minimal ingest client interface required by the sync loop.
type Uploader interface {
	Send(ctx context.Context, platformID string, gameID int64, match json.RawMessage) (uploader.Result, error)
}

var (
	_ Client   = (*lcu.Client)(nil)
	_ Queue    = (*queue.Queue)(nil)
	_ Uploader = (*uploader.Uploader)(nil)
)

// Deps holds dependencies for Backfill and Run.
type Deps struct {
	Client         Client
	Queue          Queue
	Uploader       Uploader
	Events         <-chan lcu.PhaseEvent
	SyncNow        <-chan struct{}
	Platform       string
	ReconcileEvery time.Duration
	OnSynced       func(time.Time)
	Logf           func(string, ...any)
}

// Backfill lists recent matches from the LCU and enqueues queueId 2400 matches.
func Backfill(ctx context.Context, d Deps) error {
	if d.Client == nil {
		return errors.New("sync: client is required")
	}
	if d.Queue == nil {
		return errors.New("sync: queue is required")
	}
	return enqueueRange(ctx, d, backfillBegin, backfillEnd)
}

// Run performs an initial Backfill, then listens for game-end events to enqueue
// newly completed ARAM Mayhem matches while draining due items from the queue.
// It stops and returns ErrUnauthorized if the uploader reports an unauthorized result.
func Run(ctx context.Context, d Deps) error {
	if d.Uploader == nil {
		return errors.New("sync: uploader is required")
	}

	if err := Backfill(ctx, d); err != nil {
		return err
	}

	var rateLimitUntil time.Time
	recordDelay := func(delay time.Duration) {
		if delay > 0 {
			rateLimitUntil = time.Now().Add(delay)
		}
	}
	drain := func() error {
		if !rateLimitUntil.IsZero() && time.Now().Before(rateLimitUntil) {
			return nil
		}
		delay, err := drainQueue(ctx, d)
		recordDelay(delay)
		return err
	}
	syncRange := func(begin, end int) error {
		if err := enqueueRange(ctx, d, begin, end); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.Logf != nil {
				d.Logf("sync: failed to list matches (%d..%d): %v", begin, end, err)
			}
			return nil
		}
		return drain()
	}

	if err := drain(); err != nil {
		return err
	}

	reconcileEvery := d.ReconcileEvery
	if reconcileEvery <= 0 {
		reconcileEvery = reconcileInterval
	}

	ticker := time.NewTicker(drainInterval)
	defer ticker.Stop()

	reconcileTicker := time.NewTicker(reconcileEvery)
	defer reconcileTicker.Stop()

	events := d.Events
	syncNow := d.SyncNow
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if !lcu.IsGameEnd(ev.Phase) {
				continue
			}
			if err := syncRange(latestBegin, latestEnd); err != nil {
				return err
			}
		case _, ok := <-syncNow:
			if !ok {
				syncNow = nil
				continue
			}
			if err := syncRange(0, reconcileEnd); err != nil {
				return err
			}
		case <-reconcileTicker.C:
			if err := syncRange(0, reconcileEnd); err != nil {
				return err
			}
		case <-ticker.C:
			if err := drain(); err != nil {
				return err
			}
		}
	}
}

func enqueueRange(ctx context.Context, d Deps, begin, end int) error {
	summoner, err := d.Client.CurrentSummoner(ctx)
	if err != nil {
		return err
	}
	matches, err := d.Client.MatchList(ctx, summoner.PUUID, begin, end)
	if err != nil {
		return err
	}
	for _, m := range matches {
		if m.QueueID != mayhemQueueID {
			continue
		}
		d.Queue.Enqueue(m.GameID, resolvePlatform(m.PlatformID, d.Platform))
	}
	return nil
}

func drainQueue(ctx context.Context, d Deps) (time.Duration, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}

		item, ok := d.Queue.Next()
		if !ok {
			return 0, nil
		}

		raw, err := d.Client.Game(ctx, item.GameID)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			if d.Logf != nil {
				d.Logf("sync: failed to fetch game %d: %v", item.GameID, err)
			}
			_ = d.Queue.MarkFailed(item.GameID)
			return 0, nil
		}

		if !uploader.IsMayhem(raw) {
			_ = d.Queue.MarkSent(item.GameID)
			continue
		}

		platform := resolvePlatform(item.PlatformID, d.Platform)
		res, err := d.Uploader.Send(ctx, platform, item.GameID, raw)
		if err != nil && d.Logf != nil {
			d.Logf("sync: upload failed for game %d: %v", item.GameID, err)
		}
		switch res {
		case uploader.Created, uploader.Duplicate:
			_ = d.Queue.MarkSent(item.GameID)
			if d.OnSynced != nil {
				d.OnSynced(time.Now())
			}
		case uploader.Rejected:
			_ = d.Queue.MarkSent(item.GameID)
		case uploader.Unauthorized:
			return 0, ErrUnauthorized
		case uploader.NotLinked:
			return 0, ErrNotLinked
		default:
			_ = d.Queue.MarkFailed(item.GameID)
			var rlErr *uploader.RateLimitError
			if errors.As(err, &rlErr) && rlErr.RetryAfter > 0 {
				return rlErr.RetryAfter, nil
			}
			return 0, nil
		}
	}
}

func resolvePlatform(summaryPlatform, fallback string) string {
	if summaryPlatform != "" {
		return summaryPlatform
	}
	return fallback
}

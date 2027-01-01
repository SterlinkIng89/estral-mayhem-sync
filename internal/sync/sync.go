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
	mayhemQueueID = 2400
	backfillBegin = 0
	backfillEnd   = 50
	latestBegin   = 0
	latestEnd     = 1
	drainInterval = 1 * time.Second
)

// ErrUnauthorized is returned by Run when the uploader receives HTTP 401 so the caller can re-pair.
var ErrUnauthorized = errors.New("sync: uploader returned unauthorized")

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

// SyncEvent describes a match uploaded or confirmed as already present.
type SyncEvent struct {
	GameID     int64
	PlatformID string
	Duplicate  bool
	At         time.Time
}

// Deps holds dependencies for Backfill and Run.
type Deps struct {
	Client       Client
	Queue        Queue
	Uploader     Uploader
	Events       <-chan lcu.PhaseEvent
	Platform     string
	OnSyncStart  func()
	OnSyncIdle   func()
	OnMatchEvent func(SyncEvent)
	OnCheckDone  func(foundNew int)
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

	if err := drainQueue(ctx, d); err != nil {
		return err
	}

	ticker := time.NewTicker(drainInterval)
	defer ticker.Stop()

	events := d.Events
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
			if err := enqueueRange(ctx, d, latestBegin, latestEnd); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				continue
			}
			if err := drainQueue(ctx, d); err != nil {
				return err
			}
		case <-ticker.C:
			if err := drainQueue(ctx, d); err != nil {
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
	foundNew := 0
	for _, m := range matches {
		if m.QueueID != mayhemQueueID {
			continue
		}
		if d.Queue.Enqueue(m.GameID, resolvePlatform(m.PlatformID, d.Platform)) {
			foundNew++
		}
	}
	if d.OnCheckDone != nil {
		d.OnCheckDone(foundNew)
	}
	return nil
}

func drainQueue(ctx context.Context, d Deps) error {
	started := false
	defer func() {
		if started && d.OnSyncIdle != nil {
			d.OnSyncIdle()
		}
	}()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		item, ok := d.Queue.Next()
		if !ok {
			return nil
		}

		if !started {
			started = true
			if d.OnSyncStart != nil {
				d.OnSyncStart()
			}
		}

		raw, err := d.Client.Game(ctx, item.GameID)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_ = d.Queue.MarkFailed(item.GameID)
			return nil
		}

		if !uploader.IsMayhem(raw) {
			_ = d.Queue.MarkSent(item.GameID)
			continue
		}

		platform := resolvePlatform(item.PlatformID, d.Platform)
		res, _ := d.Uploader.Send(ctx, platform, item.GameID, raw)
		switch res {
		case uploader.Created, uploader.Duplicate:
			_ = d.Queue.MarkSent(item.GameID)
			if d.OnMatchEvent != nil {
				d.OnMatchEvent(SyncEvent{
					GameID:     item.GameID,
					PlatformID: platform,
					Duplicate:  res == uploader.Duplicate,
					At:         time.Now(),
				})
			}
		case uploader.Rejected:
			_ = d.Queue.MarkSent(item.GameID)
		case uploader.Unauthorized:
			return ErrUnauthorized
		default:
			_ = d.Queue.MarkFailed(item.GameID)
			return nil
		}
	}
}

func resolvePlatform(summaryPlatform, fallback string) string {
	if summaryPlatform != "" {
		return summaryPlatform
	}
	return fallback
}

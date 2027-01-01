package queue

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	baseBackoff = 1 * time.Second
	maxBackoff  = 15 * time.Minute
	jitterMin   = 0.8
	jitterSpan  = 0.4
)

// Item represents a match upload tracked by the retry queue.
type Item struct {
	GameID      int64     `json:"gameId"`
	PlatformID  string    `json:"platformId"`
	Attempts    int       `json:"attempts"`
	NextAttempt time.Time `json:"nextAttempt"`
}

type persistedState struct {
	Pending []Item  `json:"pending"`
	Sent    []int64 `json:"sent"`
}

// Queue tracks pending and sent game IDs on disk with exponential backoff.
type Queue struct {
	mu      sync.Mutex
	path    string
	now     func() time.Time
	pending map[int64]Item
	sent    map[int64]struct{}
}

// Open loads queue state from path, or starts empty if the file does not exist.
// If now is nil, time.Now is used.
func Open(path string, now func() time.Time) (*Queue, error) {
	if path == "" {
		return nil, errors.New("queue: path is required")
	}
	if now == nil {
		now = time.Now
	}

	q := &Queue{
		path:    path,
		now:     now,
		pending: make(map[int64]Item),
		sent:    make(map[int64]struct{}),
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return q, nil
		}
		return nil, fmt.Errorf("queue: read %q: %w", path, err)
	}

	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("queue: parse %q: %w", path, err)
	}
	for _, item := range state.Pending {
		q.pending[item.GameID] = item
	}
	for _, id := range state.Sent {
		q.sent[id] = struct{}{}
	}
	return q, nil
}

// Close flushes the current queue state to disk.
func (q *Queue) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.saveLocked()
}

// Enqueue adds a match to the pending queue unless it is already pending or sent.
func (q *Queue) Enqueue(gameID int64, platformID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()

	if _, ok := q.sent[gameID]; ok {
		return false
	}
	if _, ok := q.pending[gameID]; ok {
		return false
	}

	q.pending[gameID] = Item{
		GameID:      gameID,
		PlatformID:  platformID,
		Attempts:    0,
		NextAttempt: q.now(),
	}
	_ = q.saveLocked()
	return true
}

// Next returns the pending item with the earliest NextAttempt that is due now.
// Ties are broken by ascending GameID.
func (q *Queue) Next() (Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	now := q.now()
	var (
		best  Item
		found bool
	)
	for _, item := range q.pending {
		if item.NextAttempt.After(now) {
			continue
		}
		if !found || item.NextAttempt.Before(best.NextAttempt) ||
			(item.NextAttempt.Equal(best.NextAttempt) && item.GameID < best.GameID) {
			best = item
			found = true
		}
	}
	return best, found
}

// PendingCount returns the number of pending items currently in memory.
func (q *Queue) PendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending)
}

// SentCount returns the number of sent match IDs currently in memory.
func (q *Queue) SentCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.sent)
}

// MarkSent removes gameID from pending, records it as sent, and persists state.
func (q *Queue) MarkSent(gameID int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	delete(q.pending, gameID)
	q.sent[gameID] = struct{}{}
	return q.saveLocked()
}

// MarkFailed increments Attempts for a pending item, schedules its next retry
// using Backoff, and persists state.
func (q *Queue) MarkFailed(gameID int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	item, ok := q.pending[gameID]
	if !ok {
		return fmt.Errorf("queue: item %d not pending", gameID)
	}
	item.Attempts++
	item.NextAttempt = q.now().Add(Backoff(item.Attempts))
	q.pending[gameID] = item
	return q.saveLocked()
}

// Backoff returns an exponential backoff duration starting at 1s, doubling per
// attempt, capped at 15m, with +-20% jitter applied.
func Backoff(attempt int) time.Duration {
	base := baseBackoff
	for i := 1; i < attempt && base < maxBackoff; i++ {
		base *= 2
		if base > maxBackoff {
			base = maxBackoff
		}
	}
	factor := jitterMin + rand.Float64()*jitterSpan
	return time.Duration(float64(base) * factor)
}

func (q *Queue) saveLocked() (err error) {
	dir := filepath.Dir(q.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("queue: create directory %q: %w", dir, err)
	}

	pending := make([]Item, 0, len(q.pending))
	for _, item := range q.pending {
		pending = append(pending, item)
	}
	slices.SortFunc(pending, func(a, b Item) int {
		return cmp.Compare(a.GameID, b.GameID)
	})

	sent := make([]int64, 0, len(q.sent))
	for id := range q.sent {
		sent = append(sent, id)
	}
	slices.Sort(sent)

	data, err := json.MarshalIndent(persistedState{
		Pending: pending,
		Sent:    sent,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("queue: marshal: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "state-*.tmp")
	if err != nil {
		return fmt.Errorf("queue: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()

	if err = tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("queue: chmod temp file: %w", err)
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("queue: write temp file: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("queue: sync temp file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("queue: close temp file: %w", err)
	}

	if err = os.Rename(tmpName, q.path); err != nil {
		return fmt.Errorf("queue: replace %q: %w", q.path, err)
	}
	return nil
}

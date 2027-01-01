package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// MaxEvents is the maximum number of recent events retained by Store.
const MaxEvents = 5

// EventKind categorizes an entry in the activity history.
type EventKind string

const (
	EventSynced    EventKind = "synced"
	EventChecked   EventKind = "checked"
	EventConnected EventKind = "connected"
	EventPaired    EventKind = "paired"
	EventError     EventKind = "error"
)

// Event represents a single recent agent event shown to the user.
type Event struct {
	Kind      EventKind `json:"kind"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// Snapshot is an immutable point-in-time view of Store state.
type Snapshot struct {
	LastSyncedAt  time.Time `json:"lastSyncedAt"`
	LastCheckedAt time.Time `json:"lastCheckedAt"`
	SessionSynced int       `json:"sessionSynced"`
	Events        []Event   `json:"events"`
}

type persistedState struct {
	LastSyncedAt  time.Time `json:"lastSyncedAt"`
	LastCheckedAt time.Time `json:"lastCheckedAt"`
	Events        []Event   `json:"events"`
}

// Store tracks sync timestamps, an in-memory session counter, and a capped
// newest-first list of recent events persisted atomically to disk.
type Store struct {
	mu            sync.Mutex
	path          string
	now           func() time.Time
	lastSyncedAt  time.Time
	lastCheckedAt time.Time
	sessionSynced int
	events        []Event
}

// Open loads activity state from path, or starts empty if the file does not
// exist. If now is nil, time.Now is used.
func Open(path string, now func() time.Time) (*Store, error) {
	if path == "" {
		return nil, errors.New("activity: path is required")
	}
	if now == nil {
		now = time.Now
	}

	s := &Store{
		path:   path,
		now:    now,
		events: []Event{},
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("activity: read %q: %w", path, err)
	}

	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("activity: parse %q: %w", path, err)
	}

	s.lastSyncedAt = state.LastSyncedAt
	s.lastCheckedAt = state.LastCheckedAt
	if len(state.Events) > 0 {
		s.events = state.Events
		if len(s.events) > MaxEvents {
			s.events = s.events[:MaxEvents]
		}
	}
	return s, nil
}

// RecordSync updates LastSyncedAt, increments SessionSynced only for new
// matches, prepends a user-friendly synced event, and persists to disk.
func (s *Store) RecordSync(gameID int64, platformID string, duplicate bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ts := s.now()
	s.lastSyncedAt = ts
	title := "Synced ARAM Mayhem match"
	if duplicate {
		title = "Match already synced"
	} else {
		s.sessionSynced++
	}
	s.prependLocked(Event{
		Kind:      EventSynced,
		Title:     title,
		Detail:    matchDetail(gameID, platformID),
		Timestamp: ts,
	})
	return s.saveLocked()
}

// RecordCheck updates LastCheckedAt, prepends a checked event, and persists
// to disk.
func (s *Store) RecordCheck(foundNew int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ts := s.now()
	s.lastCheckedAt = ts
	detail := "No new matches"
	if foundNew == 1 {
		detail = "Found 1 new match"
	} else if foundNew > 1 {
		detail = fmt.Sprintf("Found %d new matches", foundNew)
	}
	s.prependLocked(Event{
		Kind:      EventChecked,
		Title:     "Checked for matches",
		Detail:    detail,
		Timestamp: ts,
	})
	return s.saveLocked()
}

// RecordEvent prepends an event with the given kind, title, and detail, and
// persists to disk.
func (s *Store) RecordEvent(kind EventKind, title, detail string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.prependLocked(Event{
		Kind:      kind,
		Title:     title,
		Detail:    detail,
		Timestamp: s.now(),
	})
	return s.saveLocked()
}

// Snapshot returns a copy of the current activity state.
func (s *Store) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	events := []Event{}
	if len(s.events) > 0 {
		events = slices.Clone(s.events)
	}
	return Snapshot{
		LastSyncedAt:  s.lastSyncedAt,
		LastCheckedAt: s.lastCheckedAt,
		SessionSynced: s.sessionSynced,
		Events:        events,
	}
}

func (s *Store) prependLocked(ev Event) {
	s.events = append([]Event{ev}, s.events...)
	if len(s.events) > MaxEvents {
		s.events = s.events[:MaxEvents]
	}
}

func matchDetail(gameID int64, platformID string) string {
	if platformID == "" {
		return fmt.Sprintf("Match %d", gameID)
	}
	return fmt.Sprintf("Match %d (%s)", gameID, platformID)
}

func (s *Store) saveLocked() (err error) {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("activity: create directory %q: %w", dir, err)
	}

	events := s.events
	if events == nil {
		events = []Event{}
	}

	data, err := json.MarshalIndent(persistedState{
		LastSyncedAt:  s.lastSyncedAt,
		LastCheckedAt: s.lastCheckedAt,
		Events:        events,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("activity: marshal: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "activity-*.tmp")
	if err != nil {
		return fmt.Errorf("activity: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()

	if err = tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("activity: chmod temp file: %w", err)
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("activity: write temp file: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("activity: sync temp file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("activity: close temp file: %w", err)
	}

	if err = os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("activity: replace %q: %w", s.path, err)
	}
	return nil
}

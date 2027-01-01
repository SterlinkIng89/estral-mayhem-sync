package activity_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/activity"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestOpenMissingFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "activity.json")

	s, err := activity.Open(path, time.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}

	snap := s.Snapshot()
	if !snap.LastSyncedAt.IsZero() {
		t.Fatalf("LastSyncedAt = %v, want zero", snap.LastSyncedAt)
	}
	if !snap.LastCheckedAt.IsZero() {
		t.Fatalf("LastCheckedAt = %v, want zero", snap.LastCheckedAt)
	}
	if snap.SessionSynced != 0 {
		t.Fatalf("SessionSynced = %d, want 0", snap.SessionSynced)
	}
	if snap.Events == nil || len(snap.Events) != 0 {
		t.Fatalf("Events = %#v, want non-nil empty slice", snap.Events)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Open() should not create %q, stat err = %v", path, err)
	}
}

func TestOpenValidationAndMalformedJSON(t *testing.T) {
	if _, err := activity.Open("", time.Now); err == nil {
		t.Fatal("Open(\"\") expected error, got nil")
	}

	path := filepath.Join(t.TempDir(), "activity.json")
	if err := os.WriteFile(path, []byte("{bad-json"), 0o600); err != nil {
		t.Fatalf("WriteFile() unexpected error: %v", err)
	}
	if _, err := activity.Open(path, time.Now); err == nil {
		t.Fatal("Open() expected error on malformed JSON, got nil")
	}
}

func TestRecordSyncUpdatesTimestampCounterAndPersists(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	dir := t.TempDir()
	path := filepath.Join(dir, "activity.json")

	s, err := activity.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}

	firstSync := clock.Now()
	if err := s.RecordSync(101, "LA1", false); err != nil {
		t.Fatalf("RecordSync(101, false) unexpected error: %v", err)
	}

	snap := s.Snapshot()
	if !snap.LastSyncedAt.Equal(firstSync) {
		t.Fatalf("LastSyncedAt = %v, want %v", snap.LastSyncedAt, firstSync)
	}
	if snap.SessionSynced != 1 {
		t.Fatalf("SessionSynced = %d, want 1", snap.SessionSynced)
	}
	if len(snap.Events) != 1 || snap.Events[0].Kind != activity.EventSynced {
		t.Fatalf("Events = %+v, want 1 synced event", snap.Events)
	}
	if !strings.Contains(snap.Events[0].Detail, "101") || !strings.Contains(snap.Events[0].Detail, "LA1") {
		t.Fatalf("Event.Detail = %q, want gameID and platformID", snap.Events[0].Detail)
	}

	clock.Advance(1 * time.Minute)
	dupSync := clock.Now()
	if err := s.RecordSync(101, "LA1", true); err != nil {
		t.Fatalf("RecordSync(101, true) unexpected error: %v", err)
	}

	snap = s.Snapshot()
	if !snap.LastSyncedAt.Equal(dupSync) {
		t.Fatalf("LastSyncedAt = %v, want %v", snap.LastSyncedAt, dupSync)
	}
	if snap.SessionSynced != 1 {
		t.Fatalf("SessionSynced after duplicate = %d, want 1", snap.SessionSynced)
	}
	if len(snap.Events) != 2 {
		t.Fatalf("len(Events) = %d, want 2", len(snap.Events))
	}
	if !strings.Contains(strings.ToLower(snap.Events[0].Title), "already") {
		t.Fatalf("duplicate event Title = %q, want duplicate wording", snap.Events[0].Title)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%q) unexpected error: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file mode = %04o, want 0600", perm)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() unexpected error: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "activity.json" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("unexpected files in %q: [%s]", dir, strings.Join(names, ", "))
	}
}

func TestEventsCappedNewestFirst(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "activity.json")

	s, err := activity.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}

	for i := 1; i <= activity.MaxEvents+3; i++ {
		if err := s.RecordEvent(activity.EventConnected, fmt.Sprintf("Event %d", i), "detail"); err != nil {
			t.Fatalf("RecordEvent(%d) unexpected error: %v", i, err)
		}
		clock.Advance(time.Second)
	}

	snap := s.Snapshot()
	if len(snap.Events) != activity.MaxEvents {
		t.Fatalf("len(Events) = %d, want %d", len(snap.Events), activity.MaxEvents)
	}
	for i, ev := range snap.Events {
		want := fmt.Sprintf("Event %d", activity.MaxEvents+3-i)
		if ev.Title != want {
			t.Fatalf("Events[%d].Title = %q, want %q", i, ev.Title, want)
		}
	}

	// Mutating the snapshot slice must not affect the store.
	snap.Events[0].Title = "mutated"
	if got := s.Snapshot().Events[0].Title; got == "mutated" {
		t.Fatal("mutating Snapshot().Events affected internal store state")
	}
}

func TestReloadPreservesPersistedFieldsAndResetsSessionSynced(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "activity.json")

	s, err := activity.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}

	if err := s.RecordEvent(activity.EventPaired, "Paired", "Connected to backend"); err != nil {
		t.Fatalf("RecordEvent(paired) unexpected error: %v", err)
	}
	clock.Advance(10 * time.Second)
	checkedAt := clock.Now()
	if err := s.RecordCheck(2); err != nil {
		t.Fatalf("RecordCheck(2) unexpected error: %v", err)
	}
	clock.Advance(10 * time.Second)
	syncedAt := clock.Now()
	if err := s.RecordSync(500, "NA1", false); err != nil {
		t.Fatalf("RecordSync(500) unexpected error: %v", err)
	}
	clock.Advance(10 * time.Second)
	if err := s.RecordEvent(activity.EventError, "Sync error", "network timeout"); err != nil {
		t.Fatalf("RecordEvent(error) unexpected error: %v", err)
	}

	reloaded, err := activity.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("reopen Open() unexpected error: %v", err)
	}

	snap := reloaded.Snapshot()
	if !snap.LastSyncedAt.Equal(syncedAt) {
		t.Fatalf("LastSyncedAt = %v, want %v", snap.LastSyncedAt, syncedAt)
	}
	if !snap.LastCheckedAt.Equal(checkedAt) {
		t.Fatalf("LastCheckedAt = %v, want %v", snap.LastCheckedAt, checkedAt)
	}
	if snap.SessionSynced != 0 {
		t.Fatalf("SessionSynced after reload = %d, want 0", snap.SessionSynced)
	}
	if len(snap.Events) != 4 {
		t.Fatalf("len(Events) after reload = %d, want 4", len(snap.Events))
	}
	if snap.Events[0].Kind != activity.EventError ||
		snap.Events[1].Kind != activity.EventSynced ||
		snap.Events[2].Kind != activity.EventChecked ||
		snap.Events[3].Kind != activity.EventPaired {
		t.Fatalf("unexpected event order after reload: %+v", snap.Events)
	}
}

func TestConcurrentWritesAndSnapshotReads(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "activity.json")

	s, err := activity.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}

	const workers = 8
	const iters = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				var err error
				switch i % 3 {
				case 0:
					err = s.RecordSync(int64(worker*100+i), "LA1", i%2 == 1)
				case 1:
					err = s.RecordCheck(i % 2)
				default:
					err = s.RecordEvent(activity.EventConnected, "Connected", "LCU ready")
				}
				if err != nil {
					errs <- err
				}
				snap := s.Snapshot()
				if len(snap.Events) > activity.MaxEvents {
					errs <- fmt.Errorf("len(Events) = %d > MaxEvents %d", len(snap.Events), activity.MaxEvents)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent operation failed: %v", err)
	}

	snap := s.Snapshot()
	if len(snap.Events) != activity.MaxEvents {
		t.Fatalf("final len(Events) = %d, want %d", len(snap.Events), activity.MaxEvents)
	}
	if snap.LastSyncedAt.IsZero() || snap.LastCheckedAt.IsZero() {
		t.Fatalf("expected non-zero timestamps after concurrent writes: %+v", snap)
	}
}

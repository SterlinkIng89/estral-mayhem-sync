package queue_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
)

type fakeClock struct {
	now time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.now = c.now.Add(d)
}

func TestEnqueueDedupesPendingAndSent(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "state.json")

	q, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	defer func() { _ = q.Close() }()

	if !q.Enqueue(101, "LA1") {
		t.Fatal("first Enqueue(101) = false, want true")
	}
	if q.Enqueue(101, "LA1") {
		t.Fatal("duplicate pending Enqueue(101) = true, want false")
	}

	if err := q.MarkSent(101); err != nil {
		t.Fatalf("MarkSent(101) unexpected error: %v", err)
	}
	if q.Enqueue(101, "LA1") {
		t.Fatal("duplicate sent Enqueue(101) = true, want false")
	}

	if !q.Enqueue(102, "NA1") {
		t.Fatal("Enqueue(102) = false, want true")
	}
}

func TestNextReturnsEarliestDueItemAndRespectsBackoff(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "state.json")

	q, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	defer func() { _ = q.Close() }()

	if _, ok := q.Next(); ok {
		t.Fatal("Next() on empty queue returned ok=true, want false")
	}

	q.Enqueue(200, "LA1")
	clock.Advance(10 * time.Millisecond)
	q.Enqueue(201, "LA1")

	item, ok := q.Next()
	if !ok {
		t.Fatal("Next() returned ok=false, want true")
	}
	if item.GameID != 200 || item.PlatformID != "LA1" || item.Attempts != 0 {
		t.Fatalf("Next() = %+v, want GameID=200 PlatformID=LA1 Attempts=0", item)
	}

	if err := q.MarkFailed(200); err != nil {
		t.Fatalf("MarkFailed(200) unexpected error: %v", err)
	}

	// Item 200 is now backed off into the future; item 201 is still due.
	item, ok = q.Next()
	if !ok {
		t.Fatal("Next() after MarkFailed(200) returned ok=false, want item 201")
	}
	if item.GameID != 201 {
		t.Fatalf("Next().GameID = %d, want 201", item.GameID)
	}

	if err := q.MarkSent(201); err != nil {
		t.Fatalf("MarkSent(201) unexpected error: %v", err)
	}

	// Neither item should be due right now.
	if item, ok := q.Next(); ok {
		t.Fatalf("Next() returned due item %+v while backed off, want none", item)
	}

	// Advance past maximum jittered first backoff (1.2s).
	clock.Advance(1300 * time.Millisecond)
	item, ok = q.Next()
	if !ok {
		t.Fatal("Next() after advancing clock returned ok=false, want item 200")
	}
	if item.GameID != 200 || item.Attempts != 1 {
		t.Fatalf("Next() = %+v, want GameID=200 Attempts=1", item)
	}
}

func TestMarkFailedUnknownItemReturnsError(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "state.json")

	q, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	defer func() { _ = q.Close() }()

	if err := q.MarkFailed(999); err == nil {
		t.Fatal("MarkFailed(999) expected error for unknown item, got nil")
	}
}

func TestStateSurvivesCloseAndOpen(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	q, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("first Open() unexpected error: %v", err)
	}

	if !q.Enqueue(301, "LA1") {
		t.Fatal("Enqueue(301) = false, want true")
	}
	if !q.Enqueue(302, "EUW1") {
		t.Fatal("Enqueue(302) = false, want true")
	}
	if err := q.MarkSent(301); err != nil {
		t.Fatalf("MarkSent(301) unexpected error: %v", err)
	}
	if err := q.MarkFailed(302); err != nil {
		t.Fatalf("MarkFailed(302) unexpected error: %v", err)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close() unexpected error: %v", err)
	}

	// Ensure atomic write left no temp files.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() unexpected error: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "state.json" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("unexpected files in %q: [%s]", dir, strings.Join(names, ", "))
	}

	q2, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("second Open() unexpected error: %v", err)
	}
	defer func() { _ = q2.Close() }()

	if q2.Enqueue(301, "LA1") {
		t.Fatal("sent item 301 was accepted again after reopen")
	}
	if q2.Enqueue(302, "EUW1") {
		t.Fatal("pending item 302 was accepted again after reopen")
	}

	// Item 302 should still be backed off until clock advances.
	if item, ok := q2.Next(); ok {
		t.Fatalf("Next() after reopen returned %+v before backoff elapsed", item)
	}

	clock.Advance(1300 * time.Millisecond)
	item, ok := q2.Next()
	if !ok {
		t.Fatal("Next() after reopen and clock advance returned ok=false, want item 302")
	}
	if item.GameID != 302 || item.PlatformID != "EUW1" || item.Attempts != 1 {
		t.Fatalf("Next() after reopen = %+v, want GameID=302 PlatformID=EUW1 Attempts=1", item)
	}
}

func TestOpenReturnsErrorOnMalformedJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{bad-json"), 0o600); err != nil {
		t.Fatalf("WriteFile() unexpected error: %v", err)
	}

	if _, err := queue.Open(path, time.Now); err == nil {
		t.Fatal("Open() expected error on malformed JSON, got nil")
	}
}

func TestBackoffDoublesAndCapsWithJitterBounds(t *testing.T) {
	cases := []struct {
		attempt int
		base    time.Duration
	}{
		{attempt: 0, base: 1 * time.Second},
		{attempt: 1, base: 1 * time.Second},
		{attempt: 2, base: 2 * time.Second},
		{attempt: 3, base: 4 * time.Second},
		{attempt: 4, base: 8 * time.Second},
		{attempt: 10, base: 512 * time.Second},
		{attempt: 11, base: 15 * time.Minute},
		{attempt: 20, base: 15 * time.Minute},
		{attempt: 100, base: 15 * time.Minute},
	}

	for _, tc := range cases {
		minWant := time.Duration(float64(tc.base) * 0.8)
		maxWant := time.Duration(float64(tc.base) * 1.2)

		for i := 0; i < 50; i++ {
			got := queue.Backoff(tc.attempt)
			if got < minWant || got > maxWant {
				t.Fatalf("Backoff(%d) = %v, want in [%v, %v]", tc.attempt, got, minWant, maxWant)
			}
		}
	}
}

func TestCountsAcrossLifecycleAndReload(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "state.json")

	q, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}

	assertCounts := func(q *queue.Queue, wantPending, wantSent int, step string) {
		t.Helper()
		if got := q.PendingCount(); got != wantPending {
			t.Fatalf("%s: PendingCount() = %d, want %d", step, got, wantPending)
		}
		if got := q.SentCount(); got != wantSent {
			t.Fatalf("%s: SentCount() = %d, want %d", step, got, wantSent)
		}
	}

	assertCounts(q, 0, 0, "empty")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("counts should not write %q to disk, stat err = %v", path, err)
	}

	q.Enqueue(1, "LA1")
	q.Enqueue(1, "LA1")
	q.Enqueue(2, "EUW1")
	assertCounts(q, 2, 0, "after enqueue")

	if err := q.MarkFailed(1); err != nil {
		t.Fatalf("MarkFailed(1) unexpected error: %v", err)
	}
	assertCounts(q, 2, 0, "after mark failed")

	if err := q.MarkSent(1); err != nil {
		t.Fatalf("MarkSent(1) unexpected error: %v", err)
	}
	assertCounts(q, 1, 1, "after mark sent")

	if err := q.Close(); err != nil {
		t.Fatalf("Close() unexpected error: %v", err)
	}

	q2, err := queue.Open(path, clock.Now)
	if err != nil {
		t.Fatalf("reopen Open() unexpected error: %v", err)
	}
	defer func() { _ = q2.Close() }()

	assertCounts(q2, 1, 1, "after reload")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			q2.Enqueue(id, "NA1")
			_ = q2.PendingCount()
			_ = q2.SentCount()
		}(int64(10 + i))
	}
	wg.Wait()

	assertCounts(q2, 9, 1, "after concurrent enqueue")
}

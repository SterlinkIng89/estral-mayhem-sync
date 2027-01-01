package sync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	stdsync "sync"
	"testing"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/uploader"
)

type fakeClient struct {
	mu       stdsync.Mutex
	summoner lcu.Summoner
	matches  []lcu.MatchSummary
	games    map[int64]json.RawMessage
	err      error
	gameErr  map[int64]error
	calls    int
}

func (f *fakeClient) CurrentSummoner(context.Context) (lcu.Summoner, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return lcu.Summoner{}, f.err
	}
	return f.summoner, nil
}

func (f *fakeClient) MatchList(context.Context, string, int, int) ([]lcu.MatchSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := make([]lcu.MatchSummary, len(f.matches))
	copy(out, f.matches)
	return out, nil
}

func (f *fakeClient) Game(_ context.Context, gameID int64) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err, ok := f.gameErr[gameID]; ok {
		return nil, err
	}
	raw, ok := f.games[gameID]
	if !ok {
		return nil, errors.New("game not found")
	}
	return raw, nil
}

func (f *fakeClient) setMatches(matches []lcu.MatchSummary) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.matches = matches
}

type fakeQueue struct {
	mu      stdsync.Mutex
	pending []queue.Item
	sent    map[int64]bool
	failed  map[int64]int
}

func newFakeQueue() *fakeQueue {
	return &fakeQueue{
		sent:   make(map[int64]bool),
		failed: make(map[int64]int),
	}
}

func (q *fakeQueue) Enqueue(gameID int64, platformID string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sent[gameID] {
		return false
	}
	for _, item := range q.pending {
		if item.GameID == gameID {
			return false
		}
	}
	q.pending = append(q.pending, queue.Item{
		GameID:     gameID,
		PlatformID: platformID,
	})
	return true
}

func (q *fakeQueue) Next() (queue.Item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	for _, item := range q.pending {
		if !item.NextAttempt.After(now) {
			return item, true
		}
	}
	return queue.Item{}, false
}

func (q *fakeQueue) MarkSent(gameID int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.removePendingLocked(gameID)
	q.sent[gameID] = true
	return nil
}

func (q *fakeQueue) MarkFailed(gameID int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failed[gameID]++
	for i := range q.pending {
		if q.pending[i].GameID == gameID {
			q.pending[i].Attempts++
			q.pending[i].NextAttempt = time.Now().Add(time.Minute)
			break
		}
	}
	return nil
}

func (q *fakeQueue) removePendingLocked(gameID int64) {
	for i, item := range q.pending {
		if item.GameID == gameID {
			q.pending = append(q.pending[:i], q.pending[i+1:]...)
			return
		}
	}
}

func (q *fakeQueue) isSent(gameID int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.sent[gameID]
}

func (q *fakeQueue) failCount(gameID int64) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.failed[gameID]
}

func (q *fakeQueue) pendingIDs() []int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	ids := make([]int64, len(q.pending))
	for i, item := range q.pending {
		ids[i] = item.GameID
	}
	return ids
}

type uploadCall struct {
	platformID string
	gameID     int64
	match      json.RawMessage
}

type fakeUploader struct {
	mu      stdsync.Mutex
	results map[int64]uploader.Result
	errs    map[int64]error
	defRes  uploader.Result
	calls   []uploadCall
	onSend  func(uploadCall)
}

func newFakeUploader(defRes uploader.Result) *fakeUploader {
	return &fakeUploader{
		results: make(map[int64]uploader.Result),
		errs:    make(map[int64]error),
		defRes:  defRes,
	}
}

func (u *fakeUploader) Send(_ context.Context, platformID string, gameID int64, match json.RawMessage) (uploader.Result, error) {
	u.mu.Lock()
	call := uploadCall{platformID: platformID, gameID: gameID, match: match}
	u.calls = append(u.calls, call)
	res, ok := u.results[gameID]
	if !ok {
		res = u.defRes
	}
	err := u.errs[gameID]
	cb := u.onSend
	u.mu.Unlock()

	if cb != nil {
		cb(call)
	}
	return res, err
}

func (u *fakeUploader) callCount() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.calls)
}

func (u *fakeUploader) sentIDs() []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	ids := make([]int64, len(u.calls))
	for i, c := range u.calls {
		ids[i] = c.gameID
	}
	return ids
}

func loadFixtureMatchlist(t *testing.T) []lcu.MatchSummary {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "mayhem_matchlist.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read matchlist fixture: %v", err)
	}
	var payload struct {
		Games struct {
			Games []lcu.MatchSummary `json:"games"`
		} `json:"games"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("decode matchlist fixture: %v", err)
	}
	return payload.Games.Games
}

func loadFixtureGame(t *testing.T) json.RawMessage {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "mayhem_game.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read game fixture: %v", err)
	}
	if !json.Valid(data) {
		t.Fatalf("game fixture is invalid JSON")
	}
	return json.RawMessage(data)
}

func TestBackfillFiltersNon2400MatchesUsingFixtures(t *testing.T) {
	summaries := loadFixtureMatchlist(t)
	if len(summaries) == 0 {
		t.Fatal("expected matchlist fixture to contain entries")
	}

	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "00000000-0000-0000-0000-000000000004"},
		matches:  summaries,
	}
	q := newFakeQueue()

	err := Backfill(context.Background(), Deps{
		Client:   client,
		Queue:    q,
		Platform: "REGION",
	})
	if err != nil {
		t.Fatalf("Backfill() unexpected error: %v", err)
	}

	got := q.pendingIDs()
	want := []int64{1773154764, 1772974944}
	if len(got) != len(want) {
		t.Fatalf("pending IDs = %v, want %v (non-2400 game 1770784285 must be ignored)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pending IDs = %v, want %v", got, want)
		}
	}
}

func TestBackfillFallsBackToDepsPlatform(t *testing.T) {
	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches: []lcu.MatchSummary{
			{GameID: 9001, QueueID: 2400, PlatformID: ""},
			{GameID: 9002, QueueID: 450, PlatformID: "LA1"},
		},
	}
	q := newFakeQueue()

	err := Backfill(context.Background(), Deps{
		Client:   client,
		Queue:    q,
		Platform: "LA1",
	})
	if err != nil {
		t.Fatalf("Backfill() unexpected error: %v", err)
	}

	item, ok := q.Next()
	if !ok {
		t.Fatal("expected one queued item")
	}
	if item.GameID != 9001 || item.PlatformID != "LA1" {
		t.Fatalf("queued item = %+v, want {GameID:9001 PlatformID:LA1}", item)
	}
}

func TestRunUploadsFixtureAndIgnoresDuplicateOnResend(t *testing.T) {
	gameFixture := loadFixtureGame(t)

	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches: []lcu.MatchSummary{
			{GameID: 1772974944, QueueID: 2400, PlatformID: "REGION"},
			{GameID: 1770784285, QueueID: 720, PlatformID: "REGION"},
		},
		games: map[int64]json.RawMessage{
			1772974944: gameFixture,
		},
	}
	q := newFakeQueue()
	events := make(chan lcu.PhaseEvent, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	up := newFakeUploader(uploader.Duplicate)
	up.onSend = func(call uploadCall) {
		if call.gameID == 1772974944 {
			// Emit another end-of-game event with the same game after it is sent;
			// it must not be uploaded a second time.
			events <- lcu.PhaseEvent{Phase: "EndOfGame"}
			go func() {
				time.Sleep(50 * time.Millisecond)
				cancel()
			}()
		}
	}

	err := Run(ctx, Deps{
		Client:   client,
		Queue:    q,
		Uploader: up,
		Events:   events,
		Platform: "REGION",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}

	if !q.isSent(1772974944) {
		t.Fatal("expected game 1772974944 to be marked sent after Duplicate response")
	}
	if up.callCount() != 1 {
		t.Fatalf("upload call count = %d, want 1 (duplicate must not be re-sent)", up.callCount())
	}
}

func TestRunRetryReschedulesFailedUpload(t *testing.T) {
	gameFixture := loadFixtureGame(t)

	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches: []lcu.MatchSummary{
			{GameID: 1772974944, QueueID: 2400, PlatformID: "REGION"},
		},
		games: map[int64]json.RawMessage{
			1772974944: gameFixture,
		},
	}
	q := newFakeQueue()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	up := newFakeUploader(uploader.Retry)
	up.errs[1772974944] = errors.New("temporary 503")
	up.onSend = func(uploadCall) {
		go func() {
			time.Sleep(30 * time.Millisecond)
			cancel()
		}()
	}

	err := Run(ctx, Deps{
		Client:   client,
		Queue:    q,
		Uploader: up,
		Events:   make(chan lcu.PhaseEvent),
		Platform: "REGION",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}

	if q.isSent(1772974944) {
		t.Fatal("expected game 1772974944 to stay pending after Retry")
	}
	if q.failCount(1772974944) != 1 {
		t.Fatalf("MarkFailed count = %d, want 1", q.failCount(1772974944))
	}
	if got := q.pendingIDs(); len(got) != 1 || got[0] != 1772974944 {
		t.Fatalf("pending IDs = %v, want [1772974944]", got)
	}
}

func TestRunStopsAndReturnsErrUnauthorized(t *testing.T) {
	gameFixture := loadFixtureGame(t)

	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches: []lcu.MatchSummary{
			{GameID: 1772974944, QueueID: 2400, PlatformID: "REGION"},
			{GameID: 1773154764, QueueID: 2400, PlatformID: "REGION"},
		},
		games: map[int64]json.RawMessage{
			1772974944: gameFixture,
			1773154764: gameFixture,
		},
	}
	q := newFakeQueue()
	up := newFakeUploader(uploader.Unauthorized)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := Run(ctx, Deps{
		Client:   client,
		Queue:    q,
		Uploader: up,
		Events:   make(chan lcu.PhaseEvent),
		Platform: "REGION",
	})
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Run() error = %v, want ErrUnauthorized", err)
	}

	if up.callCount() != 1 {
		t.Fatalf("upload call count = %d, want 1 (must stop immediately on Unauthorized)", up.callCount())
	}
	if q.isSent(1772974944) {
		t.Fatal("expected game 1772974944 not to be marked sent on Unauthorized")
	}
}

func TestRunCapturesNewGameOnEndOfGameEvent(t *testing.T) {
	gameFixture := loadFixtureGame(t)

	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches:  []lcu.MatchSummary{},
		games: map[int64]json.RawMessage{
			1772974944: gameFixture,
		},
	}
	q := newFakeQueue()
	events := make(chan lcu.PhaseEvent, 2)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	up := newFakeUploader(uploader.Created)
	up.onSend = func(call uploadCall) {
		if call.gameID == 1772974944 {
			cancel()
		}
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		// Non-end phase should be ignored.
		events <- lcu.PhaseEvent{Phase: "InProgress"}
		client.setMatches([]lcu.MatchSummary{
			{GameID: 1770784285, QueueID: 720, PlatformID: "REGION"},
			{GameID: 1772974944, QueueID: 2400, PlatformID: "REGION"},
		})
		events <- lcu.PhaseEvent{Phase: "EndOfGame"}
	}()

	err := Run(ctx, Deps{
		Client:   client,
		Queue:    q,
		Uploader: up,
		Events:   events,
		Platform: "REGION",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}

	got := up.sentIDs()
	if len(got) != 1 || got[0] != 1772974944 {
		t.Fatalf("sent IDs = %v, want [1772974944]", got)
	}
}

func TestRunEmitsLifecycleAndMatchEvents(t *testing.T) {
	gameFixture := loadFixtureGame(t)

	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches: []lcu.MatchSummary{
			{GameID: 1, QueueID: 2400, PlatformID: "LA1"},
			{GameID: 2, QueueID: 2400, PlatformID: ""},
			{GameID: 3, QueueID: 2400, PlatformID: "LA1"},
			{GameID: 4, QueueID: 450, PlatformID: "LA1"},
		},
		games: map[int64]json.RawMessage{
			1: gameFixture,
			2: gameFixture,
			3: gameFixture,
		},
	}
	q := newFakeQueue()
	up := newFakeUploader(uploader.Created)
	up.results[2] = uploader.Duplicate
	up.results[3] = uploader.Rejected

	var order []string
	var matchEvents []SyncEvent
	var checkCounts []int

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	err := Run(ctx, Deps{
		Client:   client,
		Queue:    q,
		Uploader: up,
		Events:   make(chan lcu.PhaseEvent),
		Platform: "NA1",
		OnCheckDone: func(foundNew int) {
			order = append(order, "check")
			checkCounts = append(checkCounts, foundNew)
		},
		OnSyncStart: func() {
			order = append(order, "start")
		},
		OnMatchEvent: func(ev SyncEvent) {
			order = append(order, "match")
			matchEvents = append(matchEvents, ev)
		},
		OnSyncIdle: func() {
			order = append(order, "idle")
			cancel()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}

	if len(checkCounts) != 1 || checkCounts[0] != 3 {
		t.Fatalf("checkCounts = %v, want [3]", checkCounts)
	}
	wantOrder := []string{"check", "start", "match", "match", "idle"}
	if len(order) != len(wantOrder) {
		t.Fatalf("callback order = %v, want %v", order, wantOrder)
	}
	for i := range wantOrder {
		if order[i] != wantOrder[i] {
			t.Fatalf("callback order = %v, want %v", order, wantOrder)
		}
	}
	if len(matchEvents) != 2 {
		t.Fatalf("matchEvents len = %d, want 2", len(matchEvents))
	}
	if matchEvents[0].GameID != 1 || matchEvents[0].PlatformID != "LA1" || matchEvents[0].Duplicate || matchEvents[0].At.IsZero() {
		t.Fatalf("matchEvents[0] = %+v, want {GameID:1 PlatformID:LA1 Duplicate:false At:non-zero}", matchEvents[0])
	}
	if matchEvents[1].GameID != 2 || matchEvents[1].PlatformID != "NA1" || !matchEvents[1].Duplicate || matchEvents[1].At.IsZero() {
		t.Fatalf("matchEvents[1] = %+v, want {GameID:2 PlatformID:NA1 Duplicate:true At:non-zero}", matchEvents[1])
	}
}

func TestBackfillEmitsCheckDoneWithNewCount(t *testing.T) {
	client := &fakeClient{
		summoner: lcu.Summoner{PUUID: "puuid-1"},
		matches: []lcu.MatchSummary{
			{GameID: 100, QueueID: 2400, PlatformID: "LA1"},
			{GameID: 101, QueueID: 2400, PlatformID: "LA1"},
			{GameID: 102, QueueID: 450, PlatformID: "LA1"},
		},
	}
	q := newFakeQueue()
	var counts []int
	deps := Deps{
		Client: client,
		Queue:  q,
		OnCheckDone: func(foundNew int) {
			counts = append(counts, foundNew)
		},
	}

	if err := Backfill(context.Background(), deps); err != nil {
		t.Fatalf("first Backfill() error: %v", err)
	}
	if err := Backfill(context.Background(), deps); err != nil {
		t.Fatalf("second Backfill() error: %v", err)
	}

	if len(counts) != 2 || counts[0] != 2 || counts[1] != 0 {
		t.Fatalf("OnCheckDone counts = %v, want [2 0]", counts)
	}
}

func TestDrainQueueEmptyDoesNotEmitStartOrIdle(t *testing.T) {
	starts, idles := 0, 0
	err := drainQueue(context.Background(), Deps{
		Queue:       newFakeQueue(),
		OnSyncStart: func() { starts++ },
		OnSyncIdle:  func() { idles++ },
	})
	if err != nil {
		t.Fatalf("drainQueue() error: %v", err)
	}
	if starts != 0 || idles != 0 {
		t.Fatalf("starts=%d idles=%d, want 0, 0", starts, idles)
	}
}

func TestDrainQueueBalancesStartAndIdleOnRetryAndUnauthorized(t *testing.T) {
	gameFixture := loadFixtureGame(t)
	cases := []struct {
		name    string
		res     uploader.Result
		wantErr error
	}{
		{name: "retry", res: uploader.Retry, wantErr: nil},
		{name: "unauthorized", res: uploader.Unauthorized, wantErr: ErrUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := newFakeQueue()
			q.Enqueue(42, "LA1")
			starts, idles, matches := 0, 0, 0

			err := drainQueue(context.Background(), Deps{
				Client: &fakeClient{
					games: map[int64]json.RawMessage{42: gameFixture},
				},
				Queue:        q,
				Uploader:     newFakeUploader(tc.res),
				OnSyncStart:  func() { starts++ },
				OnSyncIdle:   func() { idles++ },
				OnMatchEvent: func(SyncEvent) { matches++ },
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("drainQueue() error = %v, want %v", err, tc.wantErr)
			}
			if starts != 1 || idles != 1 || matches != 0 {
				t.Fatalf("starts=%d idles=%d matches=%d, want 1, 1, 0", starts, idles, matches)
			}
		})
	}
}

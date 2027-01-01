package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/activity"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/logging"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/notify"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/pairing"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
	agentsync "github.com/SterlinkIng89/estral-mayhem-sync/internal/sync"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/ui"
)

type fakePopup struct {
	mu      sync.Mutex
	shows   int
	closes  int
	updates []ui.ViewState
}

func (p *fakePopup) Show() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shows++
}

func (p *fakePopup) Update(s ui.ViewState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.updates = append(p.updates, s)
}

func (p *fakePopup) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closes++
}

func (p *fakePopup) lastState() ui.ViewState {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.updates) == 0 {
		return ui.ViewState{}
	}
	return p.updates[len(p.updates)-1]
}

type fakeNotifier struct {
	mu    sync.Mutex
	calls []string
}

func (n *fakeNotifier) Notify(title, body string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls = append(n.calls, title+"|"+body)
	return nil
}

func (n *fakeNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.calls)
}

type fakeTray struct {
	mu            sync.Mutex
	statuses      []tray.State
	lastSync      time.Time
	pending       int
	sessionSynced int
	autoStart     bool
	notifications bool
}

func (t *fakeTray) controller() tray.Controller {
	return tray.Controller{
		SetStatus: func(s tray.State, _ string) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.statuses = append(t.statuses, s)
		},
		SetLastSync: func(ts time.Time) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.lastSync = ts
		},
		SetQueueSummary: func(pending, synced int) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.pending = pending
			t.sessionSynced = synced
		},
		SetAutoStart: func(enabled bool) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.autoStart = enabled
		},
		SetNotifications: func(enabled bool) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.notifications = enabled
		},
	}
}

func newTestAgent(t *testing.T, cfg config.Config) (*agent, *fakeTray, *fakePopup, *fakeNotifier, string) {
	t.Helper()

	dir := t.TempDir()
	logger, err := logging.Open(filepath.Join(dir, logFileName), logging.DefaultMaxSize, logging.DefaultMaxFiles)
	if err != nil {
		t.Fatalf("open logger: %v", err)
	}
	t.Cleanup(func() { _ = logger.Close() })

	q, err := queue.Open(filepath.Join(dir, queueFileName), nil)
	if err != nil {
		t.Fatalf("open queue: %v", err)
	}
	t.Cleanup(func() { _ = q.Close() })

	act, err := activity.Open(filepath.Join(dir, activityFileName), nil)
	if err != nil {
		t.Fatalf("open activity: %v", err)
	}

	rawNotifier := &fakeNotifier{}
	_, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	a := newAgent(cfg, dir, logger, q, act, notify.NewDebouncer(rawNotifier, 10*time.Second), cancel)
	popup := &fakePopup{}
	a.popup = popup
	a.saveConfig = func(c config.Config) error { return nil }
	a.setAutoStart = func(bool) error { return nil }

	ft := &fakeTray{}
	a.attachTray(ft.controller())
	return a, ft, popup, rawNotifier, dir
}

func TestAttachTraySeedsPersistedActivityAndKeepsPopupClosed(t *testing.T) {
	dir := t.TempDir()
	actPath := filepath.Join(dir, activityFileName)
	seedTime := time.Now().Add(-5 * time.Minute).UTC().Truncate(time.Second)

	act, err := activity.Open(actPath, func() time.Time { return seedTime })
	if err != nil {
		t.Fatalf("open activity: %v", err)
	}
	if err := act.RecordSync(1001, "LA1", false); err != nil {
		t.Fatalf("record sync: %v", err)
	}

	reloaded, err := activity.Open(actPath, nil)
	if err != nil {
		t.Fatalf("reopen activity: %v", err)
	}
	logger, err := logging.Open(filepath.Join(dir, logFileName), logging.DefaultMaxSize, logging.DefaultMaxFiles)
	if err != nil {
		t.Fatalf("open logger: %v", err)
	}
	t.Cleanup(func() { _ = logger.Close() })

	q, err := queue.Open(filepath.Join(dir, queueFileName), nil)
	if err != nil {
		t.Fatalf("open queue: %v", err)
	}
	t.Cleanup(func() { _ = q.Close() })

	_, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	enabled := false
	a := newAgent(config.Config{Token: "tok-secret", AutoStart: true, NotificationsEnabled: &enabled}, dir, logger, q, reloaded, nil, cancel)
	popup := &fakePopup{}
	a.popup = popup
	ft := &fakeTray{}
	a.attachTray(ft.controller())

	if !ft.lastSync.Equal(seedTime) {
		t.Fatalf("expected seeded lastSync %v, got %v", seedTime, ft.lastSync)
	}
	if !ft.autoStart {
		t.Fatal("expected tray autoStart to be true")
	}
	if ft.notifications {
		t.Fatal("expected tray notifications to be false")
	}
	if popup.shows != 0 {
		t.Fatalf("expected popup to remain closed on startup, got %d shows", popup.shows)
	}
	last := popup.lastState()
	if len(last.Events) != 1 || last.Events[0].Kind != activity.EventSynced {
		t.Fatalf("expected 1 seeded synced event, got %+v", last.Events)
	}
	if !last.Paired {
		t.Fatal("expected popup paired state to be true")
	}
}

func TestSyncDepsTransitionsAndNotifications(t *testing.T) {
	a, ft, popup, rawNotifier, dir := newTestAgent(t, config.Config{Token: "tok-very-secret"})
	deps := a.syncDeps(nil, nil, nil)

	deps.OnSyncStart()
	deps.OnMatchEvent(agentsync.SyncEvent{GameID: 42, PlatformID: "LA1", Duplicate: false})
	deps.OnMatchEvent(agentsync.SyncEvent{GameID: 43, PlatformID: "LA1", Duplicate: true})
	deps.OnMatchEvent(agentsync.SyncEvent{GameID: 44, PlatformID: "LA1", Duplicate: false})
	deps.OnCheckDone(2)
	deps.OnSyncIdle()

	if len(ft.statuses) != 2 || ft.statuses[0] != tray.StateSyncing || ft.statuses[1] != tray.StateConnected {
		t.Fatalf("unexpected state transitions: %+v", ft.statuses)
	}
	if ft.sessionSynced != 2 {
		t.Fatalf("expected 2 non-duplicate session syncs, got %d", ft.sessionSynced)
	}
	if rawNotifier.count() != 1 {
		t.Fatalf("expected 1 debounced notification, got %d", rawNotifier.count())
	}
	if popup.lastState().State != "connected" {
		t.Fatalf("expected popup state connected, got %q", popup.lastState().State)
	}

	raw, err := os.ReadFile(filepath.Join(dir, activityFileName))
	if err != nil {
		t.Fatalf("read activity.json: %v", err)
	}
	if strings.Contains(string(raw), "tok-very-secret") {
		t.Fatal("token leaked into activity.json")
	}
}

func TestDuplicateMatchDoesNotNotifyOrIncrementSession(t *testing.T) {
	a, ft, _, rawNotifier, _ := newTestAgent(t, config.Config{Token: "tok"})
	deps := a.syncDeps(nil, nil, nil)

	deps.OnMatchEvent(agentsync.SyncEvent{GameID: 7, PlatformID: "NA1", Duplicate: true})

	if ft.sessionSynced != 0 {
		t.Fatalf("expected 0 session synced for duplicate, got %d", ft.sessionSynced)
	}
	if rawNotifier.count() != 0 {
		t.Fatalf("expected 0 notifications for duplicate, got %d", rawNotifier.count())
	}
}

func TestTogglesKeepTrayPopupAndConfigInSync(t *testing.T) {
	a, ft, popup, rawNotifier, _ := newTestAgent(t, config.Config{Token: "tok"})
	var saved []config.Config
	a.saveConfig = func(c config.Config) error {
		saved = append(saved, c)
		return nil
	}

	a.toggleNotifications()
	if ft.notifications {
		t.Fatal("expected tray notifications disabled")
	}
	if popup.lastState().Notifications {
		t.Fatal("expected popup notifications disabled")
	}
	if len(saved) != 1 || saved[0].NotificationsOn() {
		t.Fatalf("expected saved notifications disabled, got %+v", saved)
	}

	a.notifyUser("Title", "Body")
	if rawNotifier.count() != 0 {
		t.Fatalf("expected notifications suppressed when disabled, got %d", rawNotifier.count())
	}

	a.toggleAutoStart()
	if !ft.autoStart || !popup.lastState().AutoStart {
		t.Fatal("expected autoStart enabled in both tray and popup")
	}
	if len(saved) != 2 || !saved[1].AutoStart {
		t.Fatalf("expected saved autoStart enabled, got %+v", saved)
	}
}

func TestPairingEventsRecordActivityAndNotify(t *testing.T) {
	a, _, popup, rawNotifier, _ := newTestAgent(t, config.Config{})

	a.pairFn = func(context.Context, string) (string, error) {
		return "", pairing.ErrExpired
	}
	if a.runPairingFlow(context.Background()) {
		t.Fatal("expected expired pairing to return false")
	}
	if last := popup.lastState(); len(last.Events) == 0 || last.Events[0].Kind != activity.EventError {
		t.Fatalf("expected error event after expired pairing, got %+v", last.Events)
	}
	if rawNotifier.count() != 1 {
		t.Fatalf("expected 1 notification for expired pairing, got %d", rawNotifier.count())
	}

	a.notifier = &fakeNotifier{}
	a.pairFn = func(context.Context, string) (string, error) {
		return "new-secret-token", nil
	}
	if !a.runPairingFlow(context.Background()) {
		t.Fatal("expected pairing success")
	}
	if last := popup.lastState(); len(last.Events) == 0 || last.Events[0].Kind != activity.EventPaired {
		t.Fatalf("expected paired event, got %+v", last.Events)
	}
}

func TestWebsiteURL(t *testing.T) {
	if got := websiteURL("dev"); got != "http://localhost:5173" {
		t.Fatalf("expected dev URL, got %q", got)
	}
	if got := websiteURL("1.2.3"); got != "https://estralinsight.com" {
		t.Fatalf("expected prod URL, got %q", got)
	}
}

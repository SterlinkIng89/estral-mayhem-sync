package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/activity"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/autostart"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/logging"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/notify"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/pairing"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
	agentsync "github.com/SterlinkIng89/estral-mayhem-sync/internal/sync"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/ui"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/uploader"
)

type statusPopup interface {
	Show()
	Update(ui.ViewState)
	Close()
}

type agent struct {
	mu           sync.Mutex
	cfg          config.Config
	cfgDir       string
	logger       *logging.Logger
	queue        *queue.Queue
	activity     *activity.Store
	notifier     notify.Notifier
	trayCtrl     tray.Controller
	popup        statusPopup
	state        tray.State
	statusMsg    string
	now          func() time.Time
	saveConfig   func(config.Config) error
	setAutoStart func(bool) error
	openBrowser  func(string) error
	pairFn       func(context.Context, string) (string, error)
	pairTrigger  chan struct{}
	cancel       context.CancelFunc
	wg           sync.WaitGroup
}

func newAgent(
	cfg config.Config,
	cfgDir string,
	logger *logging.Logger,
	q *queue.Queue,
	act *activity.Store,
	notifier notify.Notifier,
	cancel context.CancelFunc,
) *agent {
	return &agent{
		cfg:          cfg,
		cfgDir:       cfgDir,
		logger:       logger,
		queue:        q,
		activity:     act,
		notifier:     notifier,
		state:        tray.StateIdle,
		statusMsg:    "Idle",
		now:          time.Now,
		saveConfig:   config.Save,
		setAutoStart: updateAutoStart,
		openBrowser:  pairing.OpenBrowser,
		pairFn: func(ctx context.Context, apiBase string) (string, error) {
			return pairing.Pair(ctx, apiBase, pairing.OpenBrowser)
		},
		pairTrigger: make(chan struct{}, 1),
		cancel:      cancel,
	}
}

func updateAutoStart(enabled bool) error {
	if !enabled {
		return autostart.Disable()
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	return autostart.Enable(exePath)
}

func websiteURL(ver string) string {
	if ver == "" || ver == "dev" {
		return devWebsiteURL
	}
	return prodWebsiteURL
}

func (a *agent) attachTray(ctrl tray.Controller) {
	a.mu.Lock()
	a.trayCtrl = ctrl
	a.mu.Unlock()

	a.syncUI()
}

func (a *agent) buildViewStateLocked(snap activity.Snapshot, pending int) ui.ViewState {
	return ui.ViewState{
		State:         ui.StateName(a.state),
		StatusMessage: a.statusMsg,
		Version:       version,
		Paired:        a.cfg.Token != "",
		LastMatch:     tray.FormatRelativeTime(snap.LastSyncedAt, a.now()),
		Pending:       pending,
		SessionSynced: snap.SessionSynced,
		AutoStart:     a.cfg.AutoStart,
		Notifications: a.cfg.NotificationsOn(),
		Events:        snap.Events,
	}
}

func (a *agent) activitySnapshot() (activity.Snapshot, int) {
	var snap activity.Snapshot
	if a.activity != nil {
		snap = a.activity.Snapshot()
	}
	pending := 0
	if a.queue != nil {
		pending = a.queue.PendingCount()
	}
	return snap, pending
}

func (a *agent) syncUI() {
	snap, pending := a.activitySnapshot()

	a.mu.Lock()
	ctrl := a.trayCtrl
	popup := a.popup
	autoStart := a.cfg.AutoStart
	notifications := a.cfg.NotificationsOn()
	view := a.buildViewStateLocked(snap, pending)
	a.mu.Unlock()

	if ctrl.SetLastSync != nil {
		ctrl.SetLastSync(snap.LastSyncedAt)
	}
	if ctrl.SetQueueSummary != nil {
		ctrl.SetQueueSummary(pending, snap.SessionSynced)
	}
	if ctrl.SetAutoStart != nil {
		ctrl.SetAutoStart(autoStart)
	}
	if ctrl.SetNotifications != nil {
		ctrl.SetNotifications(notifications)
	}
	if popup != nil {
		popup.Update(view)
	}
}

func (a *agent) updateStatus(state tray.State, text string) {
	snap, pending := a.activitySnapshot()

	a.mu.Lock()
	a.state = state
	a.statusMsg = text
	ctrl := a.trayCtrl
	popup := a.popup
	view := a.buildViewStateLocked(snap, pending)
	a.mu.Unlock()

	if ctrl.SetStatus != nil {
		ctrl.SetStatus(state, text)
	}
	if popup != nil {
		popup.Update(view)
	}
}

func (a *agent) openStatus() {
	snap, pending := a.activitySnapshot()

	a.mu.Lock()
	popup := a.popup
	view := a.buildViewStateLocked(snap, pending)
	a.mu.Unlock()

	if popup == nil {
		return
	}
	popup.Update(view)
	popup.Show()
}

func (a *agent) closePopup() {
	a.mu.Lock()
	popup := a.popup
	a.mu.Unlock()

	if popup != nil {
		popup.Close()
	}
}

func (a *agent) notifyUser(title, body string) {
	a.mu.Lock()
	enabled := a.cfg.NotificationsOn()
	n := a.notifier
	a.mu.Unlock()

	if !enabled || n == nil {
		return
	}
	if err := n.Notify(title, body); err != nil {
		a.logger.Printf("notification failed: %v", err)
	}
}

func (a *agent) recordEvent(kind activity.EventKind, title, detail string) {
	if a.activity != nil {
		if err := a.activity.RecordEvent(kind, title, detail); err != nil {
			a.logger.Printf("activity: record event failed: %v", err)
		}
	}
	a.syncUI()
}

func (a *agent) requestPair() {
	select {
	case a.pairTrigger <- struct{}{}:
	default:
	}
}

func (a *agent) clearPairTrigger() {
	select {
	case <-a.pairTrigger:
	default:
	}
}

func (a *agent) toggleAutoStart() {
	a.mu.Lock()
	next := !a.cfg.AutoStart
	setFn := a.setAutoStart
	saveFn := a.saveConfig
	a.mu.Unlock()

	if err := setFn(next); err != nil {
		a.logger.Printf("autostart: update failed (enabled=%v): %v", next, err)
		a.syncUI()
		return
	}

	a.mu.Lock()
	a.cfg.AutoStart = next
	cfg := a.cfg
	a.mu.Unlock()

	if err := saveFn(cfg); err != nil {
		a.logger.Printf("autostart: save config failed: %v", err)
	} else {
		a.logger.Printf("autostart updated (enabled=%v)", next)
	}
	a.syncUI()
}

func (a *agent) toggleNotifications() {
	a.mu.Lock()
	next := !a.cfg.NotificationsOn()
	a.cfg.NotificationsEnabled = &next
	cfg := a.cfg
	saveFn := a.saveConfig
	a.mu.Unlock()

	if err := saveFn(cfg); err != nil {
		a.logger.Printf("notifications: save config failed: %v", err)
	} else {
		a.logger.Printf("notifications updated (enabled=%v)", next)
	}
	a.syncUI()
}

func (a *agent) openWebsite() {
	target := websiteURL(version)
	a.mu.Lock()
	openFn := a.openBrowser
	a.mu.Unlock()

	if openFn == nil {
		return
	}
	if err := openFn(target); err != nil {
		a.logger.Printf("failed to open website: %v", err)
	}
}

func (a *agent) openLogs() {
	if err := exec.Command("explorer", a.cfgDir).Start(); err != nil {
		a.logger.Printf("failed to open logs directory: %v", err)
	}
}

func (a *agent) quit() {
	a.logger.Printf("quit requested")
	a.cancel()
}

func (a *agent) getConfigSnapshot() config.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func (a *agent) saveToken(token string) error {
	a.logger.AddSecret(token)

	a.mu.Lock()
	a.cfg.Token = token
	cfg := a.cfg
	saveFn := a.saveConfig
	a.mu.Unlock()

	return saveFn(cfg)
}

func (a *agent) syncDeps(client agentsync.Client, up agentsync.Uploader, events <-chan lcu.PhaseEvent) agentsync.Deps {
	return agentsync.Deps{
		Client:   client,
		Queue:    a.queue,
		Uploader: up,
		Events:   events,
		OnSyncStart: func() {
			a.updateStatus(tray.StateSyncing, "Uploading matches...")
			a.syncUI()
		},
		OnSyncIdle: func() {
			a.updateStatus(tray.StateConnected, "Connected")
			a.syncUI()
		},
		OnMatchEvent: func(ev agentsync.SyncEvent) {
			if a.activity != nil {
				if err := a.activity.RecordSync(ev.GameID, ev.PlatformID, ev.Duplicate); err != nil {
					a.logger.Printf("activity: record sync failed: %v", err)
				}
			}
			a.syncUI()
			if !ev.Duplicate {
				body := fmt.Sprintf("Match %d uploaded", ev.GameID)
				if ev.PlatformID != "" {
					body = fmt.Sprintf("Match %d (%s) uploaded", ev.GameID, ev.PlatformID)
				}
				a.notifyUser("ARAM Mayhem match synced", body)
			}
		},
		OnCheckDone: func(foundNew int) {
			if a.activity != nil {
				if err := a.activity.RecordCheck(foundNew); err != nil {
					a.logger.Printf("activity: record check failed: %v", err)
				}
			}
			a.syncUI()
		},
	}
}

func (a *agent) runPairingFlow(ctx context.Context) bool {
	cfg := a.getConfigSnapshot()

	a.updateStatus(tray.StateUnpaired, "Pairing in browser...")
	a.logger.Printf("starting pairing flow")

	token, err := a.pairFn(ctx, cfg.APIBase)
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		a.logger.Printf("pairing failed: %v", err)
		if errors.Is(err, pairing.ErrExpired) {
			a.updateStatus(tray.StateUnpaired, "Pairing expired - Click Pair account")
			a.recordEvent(activity.EventError, "Pairing expired", "Click Pair account to try again")
			a.notifyUser("Pairing expired", "Click Pair account to reconnect.")
		} else {
			a.updateStatus(tray.StateError, "Pairing error - Click Pair account")
			a.recordEvent(activity.EventError, "Pairing failed", "Click Pair account to try again")
			a.notifyUser("Pairing failed", "Click Pair account to retry.")
		}
		return false
	}

	if err := a.saveToken(token); err != nil {
		a.logger.Printf("failed to save pairing token: %v", err)
		a.updateStatus(tray.StateError, "Failed to save token")
		a.recordEvent(activity.EventError, "Failed to save token", "Check config directory permissions")
		return false
	}

	a.logger.Printf("pairing succeeded")
	a.recordEvent(activity.EventPaired, "Account paired", "Connected to Estral Insight")
	a.notifyUser("Account paired", "Estral Mayhem Sync is ready.")
	return true
}

func (a *agent) waitForPairAction(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-a.pairTrigger:
		return true
	}
}

func (a *agent) waitOrPair(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-a.pairTrigger:
		return true
	case <-timer.C:
		return true
	}
}

func (a *agent) runLoop(ctx context.Context) {
	defer a.wg.Done()

	waitForUserPair := false

	for {
		if ctx.Err() != nil {
			return
		}

		cfg := a.getConfigSnapshot()
		if cfg.Token == "" {
			if waitForUserPair {
				a.updateStatus(tray.StateUnpaired, "Unpaired - Click Pair account")
				if !a.waitForPairAction(ctx) {
					return
				}
			}
			a.clearPairTrigger()
			waitForUserPair = !a.runPairingFlow(ctx)
			continue
		}

		select {
		case <-a.pairTrigger:
			a.runPairingFlow(ctx)
			continue
		default:
		}

		a.updateStatus(tray.StateIdle, "Waiting for League client...")
		lf, err := lcu.Discover()
		if err != nil {
			if !a.waitOrPair(ctx, discoverInterval) {
				return
			}
			continue
		}

		a.logger.AddSecret(lf.Password)
		a.logger.Printf("discovered League client on port %d (%s)", lf.Port, lf.Protocol)

		unauthorized := a.runConnectedSession(ctx, cfg, lf)
		if ctx.Err() != nil {
			return
		}
		if unauthorized {
			a.logger.Printf("backend returned unauthorized; clearing token")
			if err := a.saveToken(""); err != nil {
				a.logger.Printf("failed to clear token: %v", err)
			}
			a.clearPairTrigger()
			a.updateStatus(tray.StateUnpaired, "Unpaired - Click Pair account")
			a.recordEvent(activity.EventError, "Session expired", "Click Pair account to reconnect")
			a.notifyUser("Session expired", "Click Pair account to reconnect.")
			waitForUserPair = true
			continue
		}

		if !a.waitOrPair(ctx, discoverInterval) {
			return
		}
	}
}

func (a *agent) runConnectedSession(ctx context.Context, cfg config.Config, lf lcu.Lockfile) (unauthorized bool) {
	client := lcu.NewClient(lf)
	up := uploader.New(cfg.APIBase, cfg.Token)

	connCtx, connCancel := context.WithCancel(ctx)
	events := make(chan lcu.PhaseEvent, eventBufferSize)
	listenDone := make(chan error, 1)

	go func() {
		defer close(events)
		err := lcu.Listen(connCtx, lf, events)
		listenDone <- err
		connCancel()
	}()

	a.updateStatus(tray.StateConnected, "Connected")
	a.recordEvent(activity.EventConnected, "League client connected", "")
	syncErr := agentsync.Run(connCtx, a.syncDeps(client, up, events))

	connCancel()
	listenErr := <-listenDone

	if ctx.Err() != nil {
		return false
	}

	if errors.Is(syncErr, agentsync.ErrUnauthorized) {
		return true
	}

	if listenErr != nil && !errors.Is(listenErr, context.Canceled) {
		a.logger.Printf("LCU listener disconnected: %v", listenErr)
	}
	if syncErr != nil && !errors.Is(syncErr, context.Canceled) {
		a.logger.Printf("sync loop error: %v", syncErr)
		a.updateStatus(tray.StateError, "Sync error - retrying...")
		a.recordEvent(activity.EventError, "Sync error", "Retrying automatically")
	} else {
		a.updateStatus(tray.StateIdle, "Waiting for League client...")
	}

	return false
}

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/autostart"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/link"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/logging"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/pairing"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
	agentsync "github.com/SterlinkIng89/estral-mayhem-sync/internal/sync"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/uploader"
)

var version = "dev"

const (
	logFileName      = "agent.log"
	queueFileName    = "state.json"
	discoverInterval = 5 * time.Second
	eventBufferSize  = 16
)

type agent struct {
	mu          sync.Mutex
	cfg         config.Config
	cfgDir      string
	logger      *logging.Logger
	queue       *queue.Queue
	setStatus   func(tray.State, string)
	setLastSync func(time.Time)
	connCancel  context.CancelFunc
	pairTrigger chan struct{}
	syncTrigger chan struct{}
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

func main() {
	release, ok := tray.Acquire()
	if !ok {
		return
	}
	defer release()

	cfgDir, err := config.Dir()
	if err != nil {
		return
	}

	logger, err := logging.Open(filepath.Join(cfgDir, logFileName), logging.DefaultMaxSize, logging.DefaultMaxFiles)
	if err != nil {
		return
	}
	defer func() {
		_ = logger.Close()
	}()

	cfg, err := config.Load()
	if err != nil {
		logger.Printf("failed to load config, using defaults: %v", err)
		cfg = config.Config{}
	}
	if cfg.APIBase == "" {
		if config.IsDev() {
			cfg.APIBase = config.DefaultDevAPIBase
		} else {
			cfg.APIBase = config.DefaultAPIBase
		}
	}
	if cfg.Token != "" {
		logger.AddSecret(cfg.Token)
	}

	q, err := queue.Open(filepath.Join(cfgDir, queueFileName), nil)
	if err != nil {
		logger.Printf("failed to open queue: %v", err)
		return
	}
	defer func() {
		if err := q.Close(); err != nil {
			logger.Printf("failed to close queue: %v", err)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := &agent{
		cfg:         cfg,
		cfgDir:      cfgDir,
		logger:      logger,
		queue:       q,
		pairTrigger: make(chan struct{}, 1),
		syncTrigger: make(chan struct{}, 1),
		cancel:      cancel,
	}

	logger.Printf("agent started (version=%s, mode=%s, apiBase=%s)", version, config.Mode, cfg.APIBase)

	actions := tray.Actions{
		OnPair:            a.requestPair,
		OnSyncNow:         a.requestSync,
		OnToggleAutoStart: a.toggleAutoStart,
		OnOpenLogs:        a.openLogs,
		OnQuit:            a.quit,
		InitialAutoStart:  cfg.AutoStart,
	}

	tray.RunWithLastSync(actions, func(set func(tray.State, string), setLastSync func(time.Time)) {
		a.mu.Lock()
		a.setStatus = set
		a.setLastSync = setLastSync
		a.mu.Unlock()

		a.wg.Add(1)
		go a.runLoop(ctx)
	})

	cancel()
	a.wg.Wait()
	logger.Printf("agent stopped")
}

func (a *agent) updateStatus(state tray.State, text string) {
	a.mu.Lock()
	set := a.setStatus
	a.mu.Unlock()

	if set != nil {
		set(state, text)
	}
}

func (a *agent) updateLastSync(t time.Time) {
	a.mu.Lock()
	set := a.setLastSync
	a.mu.Unlock()

	if set != nil {
		set(t)
	}
}

func (a *agent) requestPair() {
	select {
	case a.pairTrigger <- struct{}{}:
	default:
	}

	a.mu.Lock()
	cc := a.connCancel
	a.mu.Unlock()
	if cc != nil {
		cc()
	}
}

func (a *agent) requestSync() {
	select {
	case a.syncTrigger <- struct{}{}:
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
	a.mu.Unlock()

	var err error
	if next {
		exePath, exeErr := os.Executable()
		if exeErr != nil {
			a.logger.Printf("autostart: resolve executable failed: %v", exeErr)
			return
		}
		err = autostart.Enable(exePath)
	} else {
		err = autostart.Disable()
	}
	if err != nil {
		a.logger.Printf("autostart: update failed (enabled=%v): %v", next, err)
		return
	}

	a.mu.Lock()
	a.cfg.AutoStart = next
	cfg := a.cfg
	a.mu.Unlock()

	if err := config.Save(cfg); err != nil {
		a.logger.Printf("autostart: save config failed: %v", err)
		return
	}
	a.logger.Printf("autostart updated (enabled=%v)", next)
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
	a.mu.Unlock()

	return config.Save(cfg)
}

func (a *agent) runPairingFlow(ctx context.Context) bool {
	cfg := a.getConfigSnapshot()

	a.updateStatus(tray.StateUnpaired, "Pairing in browser...")
	a.logger.Printf("starting pairing flow")

	token, err := pairing.PairWithCode(ctx, cfg.APIBase, pairing.OpenBrowser, func(code string) {
		a.updateStatus(tray.StateUnpaired, "Pairing code: "+code)
	})
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		a.logger.Printf("pairing failed: %v", err)
		if errors.Is(err, pairing.ErrExpired) {
			a.updateStatus(tray.StateUnpaired, "Pairing expired - Click Pair account")
		} else {
			a.updateStatus(tray.StateError, "Pairing error - Click Pair account")
		}
		return false
	}

	if err := a.saveToken(token); err != nil {
		a.logger.Printf("failed to save pairing token: %v", err)
		a.updateStatus(tray.StateError, "Failed to save token")
		return false
	}

	a.logger.Printf("pairing succeeded")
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
	a.mu.Lock()
	a.connCancel = connCancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.connCancel = nil
		a.mu.Unlock()
	}()

	events := make(chan lcu.PhaseEvent, eventBufferSize)
	listenDone := make(chan error, 1)

	go func() {
		defer close(events)
		err := lcu.Listen(connCtx, lf, events)
		listenDone <- err
		connCancel()
	}()

	synced := false
	var syncErr error
	unauthorized = runLinkedSession(connCtx, sessionDeps{
		identity: client.Identity,
		link: func(c context.Context, id lcu.Identity) (link.Status, error) {
			return link.Link(c, cfg.APIBase, cfg.Token, id)
		},
		setStatus: a.updateStatus,
		logf:      a.logger.Printf,
		runSync: func(id lcu.Identity) {
			synced = true
			a.updateStatus(tray.StateConnected, tray.FormatConnectedStatus(id.GameName, id.TagLine))
			syncErr = agentsync.Run(connCtx, agentsync.Deps{
				Client:   client,
				Queue:    a.queue,
				Uploader: up,
				Events:   events,
				SyncNow:  a.syncTrigger,
				Platform: id.PlatformID,
				OnSynced: a.updateLastSync,
				Logf:     a.logger.Printf,
			})
		},
		waitReconnect: func() {
			drainEvents(ctx, connCtx, events)
		},
	})

	connCancel()
	listenErr := <-listenDone

	if ctx.Err() != nil {
		return false
	}

	if unauthorized || errors.Is(syncErr, agentsync.ErrUnauthorized) {
		return true
	}

	if errors.Is(syncErr, agentsync.ErrNotLinked) {
		a.logger.Printf("backend reported account not linked; stopping uploads")
		a.updateStatus(tray.StateError, "Account unlinked - Link your Riot account")
		return false
	}

	if listenErr != nil && !errors.Is(listenErr, context.Canceled) {
		a.logger.Printf("LCU listener disconnected: %v", listenErr)
	}
	if !synced {
		return false
	}
	if syncErr != nil && !errors.Is(syncErr, context.Canceled) {
		a.logger.Printf("sync loop error: %v", syncErr)
		a.updateStatus(tray.StateError, "Sync error - retrying...")
	} else {
		a.updateStatus(tray.StateIdle, "Waiting for League client...")
	}

	return false
}

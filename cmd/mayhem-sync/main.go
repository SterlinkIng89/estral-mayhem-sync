package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/activity"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/config"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/logging"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/notify"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/queue"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/ui"
)

var version = "dev"

const (
	logFileName      = "agent.log"
	queueFileName    = "state.json"
	activityFileName = "activity.json"
	notifyAppID      = "Estral Mayhem Sync"
	notifyCooldown   = 10 * time.Second
	discoverInterval = 5 * time.Second
	eventBufferSize  = 16
	devWebsiteURL    = "http://localhost:5173"
	prodWebsiteURL   = "https://estralinsight.com"
)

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
		cfg.APIBase = config.DefaultAPIBase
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

	act, err := activity.Open(filepath.Join(cfgDir, activityFileName), nil)
	if err != nil {
		logger.Printf("failed to open activity store: %v", err)
		return
	}

	notifier := notify.NewDebouncer(notify.NewWindowsNotifier(notifyAppID), notifyCooldown)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := newAgent(cfg, cfgDir, logger, q, act, notifier, cancel)
	a.popup = ui.New(ui.Callbacks{
		OnPair:                a.requestPair,
		OnOpenInsight:         a.openWebsite,
		OnToggleAutoStart:     a.toggleAutoStart,
		OnToggleNotifications: a.toggleNotifications,
		OnOpenLogs:            a.openLogs,
		OnQuit:                a.quit,
	})

	logger.Printf("agent started")

	actions := tray.Actions{
		OnOpenStatus:          a.openStatus,
		OnPair:                a.requestPair,
		OnOpenInsight:         a.openWebsite,
		OnToggleNotifications: a.toggleNotifications,
		OnToggleAutoStart:     a.toggleAutoStart,
		OnOpenLogs:            a.openLogs,
		OnQuit:                a.quit,
	}

	tray.RunWithController(actions, func(ctrl tray.Controller) {
		a.attachTray(ctrl)

		a.wg.Add(1)
		go a.runLoop(ctx)
	})

	cancel()
	a.wg.Wait()
	a.closePopup()
	logger.Printf("agent stopped")
}

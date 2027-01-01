package tray

import (
	_ "embed"
	"sync"
	"time"

	"github.com/getlantern/systray"
)

//go:embed icons/idle.ico
var iconIdle []byte

//go:embed icons/connected.ico
var iconConnected []byte

//go:embed icons/syncing.ico
var iconSyncing []byte

//go:embed icons/unpaired.ico
var iconUnpaired []byte

//go:embed icons/error.ico
var iconError []byte

const lastSyncRefreshInterval = 30 * time.Second

// State represents the visual status shown in the system tray icon.
type State int

const (
	StateIdle State = iota
	StateConnected
	StateSyncing
	StateError
	StateUnpaired
)

// Actions defines callbacks invoked by system tray menu items.
type Actions struct {
	OnOpenStatus          func()
	OnSyncNow             func()
	OnPair                func()
	OnOpenInsight         func()
	OnToggleNotifications func()
	OnToggleAutoStart     func()
	OnOpenLogs            func()
	OnQuit                func()
}

// Controller updates tray state and menu labels after the tray is ready.
type Controller struct {
	SetStatus        func(State, string)
	SetLastSync      func(time.Time)
	SetQueueSummary  func(pending, sessionSynced int)
	SetAutoStart     func(enabled bool)
	SetNotifications func(enabled bool)
}

func iconForState(s State) []byte {
	switch s {
	case StateConnected:
		return iconConnected
	case StateSyncing:
		return iconSyncing
	case StateUnpaired:
		return iconUnpaired
	case StateError:
		return iconError
	default:
		return iconIdle
	}
}

func setChecked(item *systray.MenuItem, enabled bool) {
	if enabled {
		item.Check()
	} else {
		item.Uncheck()
	}
}

// Run starts the system tray event loop and blocks until Quit is triggered.
// Once the menu is ready, ready is invoked with a setter that updates the
// tray icon, tooltip, and status menu line.
func Run(a Actions, ready func(set func(State, string))) {
	RunWithController(a, func(ctrl Controller) {
		if ready != nil {
			ready(ctrl.SetStatus)
		}
	})
}

// RunWithLastSync starts the system tray event loop and provides setters for
// the tray status and the last synced match timestamp.
func RunWithLastSync(a Actions, ready func(set func(State, string), setLastSync func(time.Time))) {
	RunWithController(a, func(ctrl Controller) {
		if ready != nil {
			ready(ctrl.SetStatus, ctrl.SetLastSync)
		}
	})
}

// RunWithController starts the system tray event loop and blocks until Quit is
// triggered. Once the menu is ready, ready receives a Controller for updating
// status, timestamps, queue summary, and checkbox state.
func RunWithController(a Actions, ready func(Controller)) {
	done := make(chan struct{})
	var lastSyncMu sync.Mutex
	var lastSync time.Time

	onReady := func() {
		systray.SetTitle("Estral Mayhem Sync")
		systray.SetTooltip("Estral Mayhem Sync")
		systray.SetIcon(iconIdle)

		mStatus := systray.AddMenuItem("Idle", "Current agent status")
		mStatus.Disable()
		mLastSync := systray.AddMenuItem(FormatLastSyncRelative(time.Time{}, time.Now()), "Last synced match time")
		mLastSync.Disable()
		mQueueSummary := systray.AddMenuItem(FormatQueueSummary(0, 0), "Upload queue summary")
		mQueueSummary.Disable()

		systray.AddSeparator()

		mOpenStatus := systray.AddMenuItem("Open status", "Open agent status window")
		mSyncNow := systray.AddMenuItem("Sync now", "Trigger an immediate sync")
		mPair := systray.AddMenuItem("Pair account", "Link this agent to your account")
		mOpenInsight := systray.AddMenuItem("Open Estral Insight", "Open Estral Insight in your browser")

		systray.AddSeparator()

		mNotifications := systray.AddMenuItemCheckbox("Desktop notifications", "Show notifications when matches sync", true)
		mAutoStart := systray.AddMenuItemCheckbox("Start with Windows", "Launch automatically at sign-in", false)
		mOpenLogs := systray.AddMenuItem("Open logs", "Open agent log directory")

		systray.AddSeparator()

		mQuit := systray.AddMenuItem("Quit", "Exit Estral Mayhem Sync")

		ctrl := Controller{
			SetStatus: func(s State, status string) {
				systray.SetIcon(iconForState(s))
				if status != "" {
					mStatus.SetTitle(status)
					systray.SetTooltip("Estral Mayhem Sync - " + status)
				} else {
					systray.SetTooltip("Estral Mayhem Sync")
				}
			},
			SetLastSync: func(t time.Time) {
				lastSyncMu.Lock()
				lastSync = t
				lastSyncMu.Unlock()
				mLastSync.SetTitle(FormatLastSyncRelative(t, time.Now()))
			},
			SetQueueSummary: func(pending, sessionSynced int) {
				mQueueSummary.SetTitle(FormatQueueSummary(pending, sessionSynced))
			},
			SetAutoStart: func(enabled bool) {
				setChecked(mAutoStart, enabled)
			},
			SetNotifications: func(enabled bool) {
				setChecked(mNotifications, enabled)
			},
		}

		ticker := time.NewTicker(lastSyncRefreshInterval)
		go func() {
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					lastSyncMu.Lock()
					ts := lastSync
					lastSyncMu.Unlock()
					mLastSync.SetTitle(FormatLastSyncRelative(ts, time.Now()))
				case <-mOpenStatus.ClickedCh:
					if a.OnOpenStatus != nil {
						a.OnOpenStatus()
					}
				case <-mSyncNow.ClickedCh:
					if a.OnSyncNow != nil {
						a.OnSyncNow()
					}
				case <-mPair.ClickedCh:
					if a.OnPair != nil {
						a.OnPair()
					}
				case <-mOpenInsight.ClickedCh:
					if a.OnOpenInsight != nil {
						a.OnOpenInsight()
					}
				case <-mNotifications.ClickedCh:
					setChecked(mNotifications, !mNotifications.Checked())
					if a.OnToggleNotifications != nil {
						a.OnToggleNotifications()
					}
				case <-mAutoStart.ClickedCh:
					setChecked(mAutoStart, !mAutoStart.Checked())
					if a.OnToggleAutoStart != nil {
						a.OnToggleAutoStart()
					}
				case <-mOpenLogs.ClickedCh:
					if a.OnOpenLogs != nil {
						a.OnOpenLogs()
					}
				case <-mQuit.ClickedCh:
					if a.OnQuit != nil {
						a.OnQuit()
					}
					systray.Quit()
					return
				}
			}
		}()

		if ready != nil {
			ready(ctrl)
		}
	}

	onExit := func() {
		close(done)
	}

	systray.Run(onReady, onExit)
}

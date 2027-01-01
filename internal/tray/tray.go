package tray

import (
	_ "embed"
	"time"

	"github.com/getlantern/systray"
)

//go:embed icons/idle.ico
var iconIdle []byte

//go:embed icons/connected.ico
var iconConnected []byte

//go:embed icons/error.ico
var iconError []byte

// State represents the visual status shown in the system tray icon.
type State int

const (
	StateIdle State = iota
	StateConnected
	StateError
	StateUnpaired
)

// Actions defines callbacks invoked by system tray menu items.
type Actions struct {
	OnPair            func()
	OnSyncNow         func()
	OnToggleAutoStart func()
	OnOpenLogs        func()
	OnQuit            func()
	InitialAutoStart  bool
}

func iconForState(s State) []byte {
	switch s {
	case StateConnected:
		return iconConnected
	case StateError:
		return iconError
	default:
		return iconIdle
	}
}

// Run starts the system tray event loop and blocks until Quit is triggered.
// Once the menu is ready, ready is invoked with a setter that updates the
// tray icon, tooltip, and status menu line.
func Run(a Actions, ready func(set func(State, string))) {
	var onReady func(setStatus func(State, string), setLastSync func(time.Time))
	if ready != nil {
		onReady = func(setStatus func(State, string), _ func(time.Time)) {
			ready(setStatus)
		}
	}
	RunWithLastSync(a, onReady)
}

// RunWithLastSync starts the system tray event loop and invokes ready with
// setters for the status line/icon and the last successful sync timestamp.
func RunWithLastSync(a Actions, ready func(setStatus func(State, string), setLastSync func(time.Time))) {
	done := make(chan struct{})

	onReady := func() {
		systray.SetTitle("Estral Mayhem Sync")
		systray.SetTooltip("Estral Mayhem Sync")
		systray.SetIcon(iconIdle)

		mStatus := systray.AddMenuItem("Idle", "Current agent status")
		mStatus.Disable()

		mLastSync := systray.AddMenuItem(FormatLastSync(time.Time{}), "Last successful match upload")
		mLastSync.Disable()

		systray.AddSeparator()

		mSyncNow := systray.AddMenuItem("Sync now", "Check for new ARAM Mayhem matches")
		mPair := systray.AddMenuItem("Pair account", "Link this agent to your account")
		mAutoStart := systray.AddMenuItemCheckbox("Start with Windows", "Launch automatically at sign-in", a.InitialAutoStart)
		mOpenLogs := systray.AddMenuItem("Open logs", "Open agent log directory")

		systray.AddSeparator()

		mQuit := systray.AddMenuItem("Quit", "Exit Estral Mayhem Sync")

		setStatus := func(s State, status string) {
			systray.SetIcon(iconForState(s))
			if status != "" {
				mStatus.SetTitle(status)
				systray.SetTooltip("Estral Mayhem Sync - " + status)
			} else {
				systray.SetTooltip("Estral Mayhem Sync")
			}
		}

		setLastSync := func(t time.Time) {
			mLastSync.SetTitle(FormatLastSync(t))
		}

		go func() {
			for {
				select {
				case <-done:
					return
				case <-mSyncNow.ClickedCh:
					if a.OnSyncNow != nil {
						a.OnSyncNow()
					}
				case <-mPair.ClickedCh:
					if a.OnPair != nil {
						a.OnPair()
					}
				case <-mAutoStart.ClickedCh:
					if mAutoStart.Checked() {
						mAutoStart.Uncheck()
					} else {
						mAutoStart.Check()
					}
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
			ready(setStatus, setLastSync)
		}
	}

	onExit := func() {
		close(done)
	}

	systray.Run(onReady, onExit)
}

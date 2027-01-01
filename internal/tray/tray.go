package tray

import (
	_ "embed"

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
	OnToggleAutoStart func()
	OnOpenLogs        func()
	OnQuit            func()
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
	done := make(chan struct{})

	onReady := func() {
		systray.SetTitle("Estral Mayhem Sync")
		systray.SetTooltip("Estral Mayhem Sync")
		systray.SetIcon(iconIdle)

		mStatus := systray.AddMenuItem("Idle", "Current agent status")
		mStatus.Disable()

		systray.AddSeparator()

		mPair := systray.AddMenuItem("Pair account", "Link this agent to your account")
		mAutoStart := systray.AddMenuItemCheckbox("Start with Windows", "Launch automatically at sign-in", false)
		mOpenLogs := systray.AddMenuItem("Open logs", "Open agent log directory")

		systray.AddSeparator()

		mQuit := systray.AddMenuItem("Quit", "Exit Estral Mayhem Sync")

		set := func(s State, status string) {
			systray.SetIcon(iconForState(s))
			if status != "" {
				mStatus.SetTitle(status)
				systray.SetTooltip("Estral Mayhem Sync - " + status)
			} else {
				systray.SetTooltip("Estral Mayhem Sync")
			}
		}

		go func() {
			for {
				select {
				case <-done:
					return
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
			ready(set)
		}
	}

	onExit := func() {
		close(done)
	}

	systray.Run(onReady, onExit)
}

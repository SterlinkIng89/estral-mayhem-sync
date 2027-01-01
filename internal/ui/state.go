package ui

import (
	"encoding/json"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/activity"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
)

// ViewState is the serialized snapshot rendered by the status popup.
type ViewState struct {
	State         string           `json:"state"`
	StatusMessage string           `json:"statusMessage"`
	Version       string           `json:"version"`
	Paired        bool             `json:"paired"`
	RiotID        string           `json:"riotId"`
	Platform      string           `json:"platform"`
	LastMatch     string           `json:"lastMatch"`
	Pending       int              `json:"pending"`
	SessionSynced int              `json:"sessionSynced"`
	AutoStart     bool             `json:"autoStart"`
	Notifications bool             `json:"notifications"`
	Events        []activity.Event `json:"events"`
}

// MarshalJSON ensures Events always serializes as a JSON array instead of null,
// and fills defaults for empty State and LastMatch values.
func (v ViewState) MarshalJSON() ([]byte, error) {
	type alias ViewState
	if v.Events == nil {
		v.Events = []activity.Event{}
	}
	if v.State == "" {
		v.State = StateName(tray.StateIdle)
	}
	if v.LastMatch == "" {
		v.LastMatch = "none yet"
	}
	return json.Marshal(alias(v))
}

// Callbacks defines actions invoked by controls inside the status popup.
type Callbacks struct {
	OnSyncNow             func()
	OnPair                func()
	OnOpenInsight         func()
	OnToggleAutoStart     func()
	OnToggleNotifications func()
	OnOpenLogs            func()
	OnQuit                func()
}

// StateName maps a tray.State to the lowercase identifier used by the popup UI.
func StateName(s tray.State) string {
	switch s {
	case tray.StateConnected:
		return "connected"
	case tray.StateSyncing:
		return "syncing"
	case tray.StateUnpaired:
		return "unpaired"
	case tray.StateError:
		return "error"
	default:
		return "idle"
	}
}

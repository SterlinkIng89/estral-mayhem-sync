package ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/activity"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
)

func TestStateName(t *testing.T) {
	tests := []struct {
		state tray.State
		want  string
	}{
		{tray.StateIdle, "idle"},
		{tray.StateConnected, "connected"},
		{tray.StateSyncing, "syncing"},
		{tray.StateUnpaired, "unpaired"},
		{tray.StateError, "error"},
		{tray.State(99), "idle"},
	}

	for _, tc := range tests {
		if got := StateName(tc.state); got != tc.want {
			t.Errorf("StateName(%d) = %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestViewStateMarshalJSON_EmptyEventsIsArray(t *testing.T) {
	raw, err := json.Marshal(ViewState{})
	if err != nil {
		t.Fatalf("json.Marshal(ViewState{}) failed: %v", err)
	}

	encoded := string(raw)
	if !strings.Contains(encoded, `"events":[]`) {
		t.Fatalf("expected events to serialize as [], got %s", encoded)
	}
	if strings.Contains(encoded, `"events":null`) {
		t.Fatalf("events must not serialize as null, got %s", encoded)
	}

	var decoded ViewState
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if decoded.State != "idle" {
		t.Errorf("default State = %q, want %q", decoded.State, "idle")
	}
	if decoded.LastMatch != "none yet" {
		t.Errorf("default LastMatch = %q, want %q", decoded.LastMatch, "none yet")
	}
	if decoded.Events == nil || len(decoded.Events) != 0 {
		t.Errorf("decoded Events = %#v, want empty non-nil slice", decoded.Events)
	}
}

func TestViewStateMarshalJSON_PreservesEvents(t *testing.T) {
	ts := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	state := ViewState{
		State:         StateName(tray.StateConnected),
		StatusMessage: "Waiting for matches",
		Version:       "0.1.0",
		Paired:        true,
		RiotID:        "Player#NA1",
		Platform:      "NA1",
		LastMatch:     "5 min ago",
		Pending:       1,
		SessionSynced: 3,
		AutoStart:     true,
		Notifications: true,
		Events: []activity.Event{
			{
				Kind:      activity.EventSynced,
				Title:     "Synced ARAM Mayhem match",
				Detail:    "Match 42 (NA1)",
				Timestamp: ts,
			},
		},
	}

	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var decoded ViewState
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if decoded.RiotID != "Player#NA1" || !decoded.Paired || decoded.SessionSynced != 3 {
		t.Errorf("unexpected decoded state: %+v", decoded)
	}
	if len(decoded.Events) != 1 || decoded.Events[0].Title != "Synced ARAM Mayhem match" {
		t.Errorf("unexpected decoded events: %+v", decoded.Events)
	}
}

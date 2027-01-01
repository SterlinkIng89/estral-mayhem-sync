package tray

import (
	"testing"
	"time"
)

func TestFormatRelativeTime(t *testing.T) {
	now := time.Date(2027, 1, 1, 18, 30, 0, 0, time.UTC)

	tests := []struct {
		name string
		ts   time.Time
		want string
	}{
		{name: "zero time", ts: time.Time{}, want: "never"},
		{name: "future clock skew", ts: now.Add(2 * time.Minute), want: "just now"},
		{name: "same instant", ts: now, want: "just now"},
		{name: "under 60 seconds", ts: now.Add(-59 * time.Second), want: "just now"},
		{name: "one minute", ts: now.Add(-time.Minute), want: "1 min ago"},
		{name: "multiple minutes", ts: now.Add(-12 * time.Minute), want: "12 min ago"},
		{name: "one hour", ts: now.Add(-time.Hour), want: "1 hr ago"},
		{name: "multiple hours", ts: now.Add(-2 * time.Hour), want: "2 hr ago"},
		{name: "one day", ts: now.Add(-24 * time.Hour), want: "1 day ago"},
		{name: "multiple days", ts: now.Add(-72 * time.Hour), want: "3 days ago"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatRelativeTime(tc.ts, now); got != tc.want {
				t.Errorf("FormatRelativeTime(%v, %v) = %q, want %q", tc.ts, now, got, tc.want)
			}
		})
	}
}

func TestFormatLastSyncRelative(t *testing.T) {
	now := time.Date(2027, 1, 1, 18, 30, 0, 0, time.UTC)

	tests := []struct {
		name string
		ts   time.Time
		want string
	}{
		{name: "zero time", ts: time.Time{}, want: "Last match: none yet"},
		{name: "just now", ts: now.Add(-15 * time.Second), want: "Last match: just now"},
		{name: "minutes ago", ts: now.Add(-12 * time.Minute), want: "Last match: 12 min ago"},
		{name: "hours ago", ts: now.Add(-2 * time.Hour), want: "Last match: 2 hr ago"},
		{name: "one day ago", ts: now.Add(-24 * time.Hour), want: "Last match: 1 day ago"},
		{name: "days ago", ts: now.Add(-3 * 24 * time.Hour), want: "Last match: 3 days ago"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatLastSyncRelative(tc.ts, now); got != tc.want {
				t.Errorf("FormatLastSyncRelative(%v, %v) = %q, want %q", tc.ts, now, got, tc.want)
			}
		})
	}
}

func TestFormatQueueSummary(t *testing.T) {
	tests := []struct {
		name          string
		pending       int
		sessionSynced int
		want          string
	}{
		{name: "single pending", pending: 1, sessionSynced: 0, want: "Uploading 1 match..."},
		{name: "multiple pending", pending: 4, sessionSynced: 2, want: "Uploading 4 matches..."},
		{name: "caught up with synced", pending: 0, sessionSynced: 5, want: "All caught up (5 synced)"},
		{name: "caught up with none synced", pending: 0, sessionSynced: 0, want: "All caught up"},
		{name: "negative pending falls back to caught up", pending: -1, sessionSynced: 3, want: "All caught up (3 synced)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatQueueSummary(tc.pending, tc.sessionSynced); got != tc.want {
				t.Errorf("FormatQueueSummary(%d, %d) = %q, want %q", tc.pending, tc.sessionSynced, got, tc.want)
			}
		})
	}
}

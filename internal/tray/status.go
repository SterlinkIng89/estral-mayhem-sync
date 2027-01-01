package tray

import (
	"fmt"
	"time"
)

// FormatRelativeTime formats t relative to now in plain language.
func FormatRelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}

	d := now.Sub(t)
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d min ago", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d hr ago", int(d/time.Hour))
	}

	days := int(d / (24 * time.Hour))
	if days == 1 {
		return "1 day ago"
	}
	return fmt.Sprintf("%d days ago", days)
}

// FormatLastSyncRelative formats the last synced match timestamp relative to now.
func FormatLastSyncRelative(t, now time.Time) string {
	if t.IsZero() {
		return "Last match: none yet"
	}
	return "Last match: " + FormatRelativeTime(t, now)
}

// FormatQueueSummary formats a plain-language summary of pending and synced matches.
func FormatQueueSummary(pending, sessionSynced int) string {
	if pending == 1 {
		return "Uploading 1 match..."
	}
	if pending > 1 {
		return fmt.Sprintf("Uploading %d matches...", pending)
	}
	if sessionSynced > 0 {
		return fmt.Sprintf("All caught up (%d synced)", sessionSynced)
	}
	return "All caught up"
}

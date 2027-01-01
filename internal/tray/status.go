package tray

import (
	"strings"
	"time"
)

const lastSyncTimeLayout = "15:04:05"

// FormatConnectedStatus returns the tray status text for a connected Riot account.
func FormatConnectedStatus(gameName, tagLine string) string {
	gameName = strings.TrimSpace(gameName)
	tagLine = strings.TrimSpace(tagLine)
	if gameName == "" || tagLine == "" {
		return "Connected"
	}
	return "Connected as " + gameName + "#" + tagLine
}

// FormatLastSync returns the read-only menu label for the last successful upload.
func FormatLastSync(t time.Time) string {
	if t.IsZero() {
		return "Last sync: none yet"
	}
	return "Last sync: " + t.Local().Format(lastSyncTimeLayout)
}

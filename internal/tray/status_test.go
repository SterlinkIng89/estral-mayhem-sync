package tray

import (
	"testing"
	"time"
)

func TestFormatConnectedStatus(t *testing.T) {
	tests := []struct {
		name     string
		gameName string
		tagLine  string
		want     string
	}{
		{
			name:     "both game name and tag line",
			gameName: "Faker",
			tagLine:  "KR1",
			want:     "Connected as Faker#KR1",
		},
		{
			name:     "trims surrounding whitespace",
			gameName: "  Player One ",
			tagLine:  " LAS ",
			want:     "Connected as Player One#LAS",
		},
		{
			name:     "missing tag line",
			gameName: "Faker",
			tagLine:  "",
			want:     "Connected",
		},
		{
			name:     "missing game name",
			gameName: "",
			tagLine:  "KR1",
			want:     "Connected",
		},
		{
			name:     "both empty",
			gameName: "   ",
			tagLine:  "   ",
			want:     "Connected",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatConnectedStatus(tt.gameName, tt.tagLine); got != tt.want {
				t.Errorf("FormatConnectedStatus(%q, %q) = %q, want %q", tt.gameName, tt.tagLine, got, tt.want)
			}
		})
	}
}

func TestFormatLastSync(t *testing.T) {
	if got, want := FormatLastSync(time.Time{}), "Last sync: none yet"; got != want {
		t.Errorf("FormatLastSync(zero) = %q, want %q", got, want)
	}

	ts := time.Date(2026, 4, 15, 18, 23, 45, 0, time.UTC)
	want := "Last sync: " + ts.Local().Format("15:04:05")
	if got := FormatLastSync(ts); got != want {
		t.Errorf("FormatLastSync(%v) = %q, want %q", ts, got, want)
	}
}

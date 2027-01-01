package tray

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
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

func TestTrayIconAssets(t *testing.T) {
	wantIcons := []struct {
		file   string
		accent color.NRGBA
	}{
		{file: "idle.ico", accent: color.NRGBA{R: 0x8B, G: 0x8B, B: 0x8D, A: 0xFF}},
		{file: "connected.ico", accent: color.NRGBA{R: 0x32, G: 0xD5, B: 0x83, A: 0xFF}},
		{file: "syncing.ico", accent: color.NRGBA{R: 0xFA, G: 0x47, B: 0x26, A: 0xFF}},
		{file: "unpaired.ico", accent: color.NRGBA{R: 0xF5, G: 0xB8, B: 0x3D, A: 0xFF}},
		{file: "error.ico", accent: color.NRGBA{R: 0xE8, G: 0x40, B: 0x57, A: 0xFF}},
	}
	wantSizes := []int{16, 24, 32}
	brandFill := color.NRGBA{R: 0x10, G: 0x10, B: 0x12, A: 0xFF}
	brandBorder := color.NRGBA{R: 0x30, G: 0x30, B: 0x35, A: 0xFF}
	brandMark := color.NRGBA{R: 0xFA, G: 0x47, B: 0x26, A: 0xFF}

	seen := make(map[string]string, len(wantIcons))
	for _, tc := range wantIcons {
		t.Run(tc.file, func(t *testing.T) {
			path := filepath.Join("icons", tc.file)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if prev, dup := seen[string(data)]; dup {
				t.Fatalf("%s is byte-identical to %s", tc.file, prev)
			}
			seen[string(data)] = tc.file

			if len(data) < 6 {
				t.Fatalf("%s too short for ICO header: %d bytes", tc.file, len(data))
			}
			if !bytes.Equal(data[:4], []byte{0x00, 0x00, 0x01, 0x00}) {
				t.Fatalf("%s invalid ICO header: %x", tc.file, data[:4])
			}
			count := int(binary.LittleEndian.Uint16(data[4:6]))
			if count < len(wantSizes) {
				t.Fatalf("%s has %d entries, want at least %d", tc.file, count, len(wantSizes))
			}
			if len(data) < 6+16*count {
				t.Fatalf("%s truncated directory table", tc.file)
			}

			foundSizes := make(map[int]bool, count)
			for i := range count {
				entry := data[6+16*i : 6+16*(i+1)]
				w := int(entry[0])
				h := int(entry[1])
				if w == 0 {
					w = 256
				}
				if h == 0 {
					h = 256
				}
				if w != h {
					t.Errorf("entry %d non-square: %dx%d", i, w, h)
				}
				sizeBytes := int(binary.LittleEndian.Uint32(entry[8:12]))
				offset := int(binary.LittleEndian.Uint32(entry[12:16]))
				if offset+sizeBytes > len(data) {
					t.Fatalf("entry %d payload out of bounds", i)
				}
				img, err := png.Decode(bytes.NewReader(data[offset : offset+sizeBytes]))
				if err != nil {
					t.Fatalf("entry %d (%dx%d) invalid PNG: %v", i, w, h, err)
				}
				bounds := img.Bounds()
				if bounds.Dx() != w || bounds.Dy() != h {
					t.Errorf("entry %d PNG dimensions %dx%d != entry %dx%d", i, bounds.Dx(), bounds.Dy(), w, h)
				}
				foundSizes[w] = true

				var hasFill, hasBorder, hasMark, hasAccent bool
				for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
					for x := bounds.Min.X; x < bounds.Max.X; x++ {
						c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
						switch c {
						case brandFill:
							hasFill = true
						case brandBorder:
							hasBorder = true
						case brandMark:
							hasMark = true
						}
						if c == tc.accent {
							hasAccent = true
						}
						if c.A != 0 && c.A != 255 {
							t.Errorf("entry %d (%dx%d) pixel (%d,%d) has semi-transparent alpha %d", i, w, h, x, y, c.A)
						}
					}
				}
				if !hasFill || !hasBorder || !hasMark || !hasAccent {
					t.Errorf("entry %d (%dx%d) missing brand/accent colors: fill=%v border=%v mark=%v accent=%v", i, w, h, hasFill, hasBorder, hasMark, hasAccent)
				}
			}

			for _, want := range wantSizes {
				if !foundSizes[want] {
					t.Errorf("%s missing resolution %dx%d", tc.file, want, want)
				}
			}
		})
	}
}

func TestIconForState(t *testing.T) {
	tests := []struct {
		name  string
		state State
		want  []byte
	}{
		{name: "idle", state: StateIdle, want: iconIdle},
		{name: "connected", state: StateConnected, want: iconConnected},
		{name: "syncing", state: StateSyncing, want: iconSyncing},
		{name: "unpaired", state: StateUnpaired, want: iconUnpaired},
		{name: "error", state: StateError, want: iconError},
	}

	seen := make(map[string]State, len(tests))
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := iconForState(tc.state)
			if !bytes.Equal(got, tc.want) {
				t.Errorf("iconForState(%v) returned unexpected icon bytes", tc.state)
			}
			if prev, dup := seen[string(got)]; dup {
				t.Errorf("iconForState(%v) shares icon bytes with %v", tc.state, prev)
			}
			seen[string(got)] = tc.state
		})
	}
}

package notify

import (
	"encoding/xml"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordedCall struct {
	title string
	body  string
}

type fakeNotifier struct {
	mu    sync.Mutex
	calls []recordedCall
	err   error
}

func (f *fakeNotifier) Notify(title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, recordedCall{title: title, body: body})
	return f.err
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func TestBuildToastXML_EscapesSpecialCharacters(t *testing.T) {
	title := `<Match & "Sync">`
	body := `Player's <score> & "rank" updated`

	payload := BuildToastXML(title, body)

	for _, raw := range []string{`<Match`, `& "`, `"Sync"`, `Player's`, `<score>`} {
		if strings.Contains(payload, raw) {
			t.Errorf("payload contains unescaped sequence %q: %s", raw, payload)
		}
	}

	var parsed struct {
		Texts []string `xml:"visual>binding>text"`
	}
	if err := xml.Unmarshal([]byte(payload), &parsed); err != nil {
		t.Fatalf("BuildToastXML produced invalid XML: %v\npayload: %s", err, payload)
	}
	if len(parsed.Texts) != 2 {
		t.Fatalf("expected 2 text elements, got %d", len(parsed.Texts))
	}
	if parsed.Texts[0] != title {
		t.Errorf("title mismatch: got %q, want %q", parsed.Texts[0], title)
	}
	if parsed.Texts[1] != body {
		t.Errorf("body mismatch: got %q, want %q", parsed.Texts[1], body)
	}
}

func TestDebouncer_CooldownWindow(t *testing.T) {
	fake := &fakeNotifier{}
	current := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	d := NewDebouncer(fake, 30*time.Second)
	d.now = func() time.Time { return current }

	if err := d.Notify("First", "Match 1"); err != nil {
		t.Fatalf("first notify failed: %v", err)
	}
	if fake.count() != 1 {
		t.Fatalf("expected 1 call after first notify, got %d", fake.count())
	}

	current = current.Add(10 * time.Second)
	if err := d.Notify("Second", "Match 2"); err != nil {
		t.Fatalf("second notify failed: %v", err)
	}
	if fake.count() != 1 {
		t.Fatalf("expected call within cooldown to be suppressed, got %d", fake.count())
	}

	current = current.Add(19 * time.Second)
	if err := d.Notify("Third", "Match 3"); err != nil {
		t.Fatalf("third notify failed: %v", err)
	}
	if fake.count() != 1 {
		t.Fatalf("expected call at 29s to be suppressed, got %d", fake.count())
	}

	current = current.Add(1 * time.Second)
	if err := d.Notify("Fourth", "Match 4"); err != nil {
		t.Fatalf("fourth notify failed: %v", err)
	}
	if fake.count() != 2 {
		t.Fatalf("expected call at 30s to forward, got %d", fake.count())
	}
}

func TestDebouncer_ConcurrentAndError(t *testing.T) {
	wantErr := errors.New("boom")
	fake := &fakeNotifier{err: wantErr}
	d := NewDebouncer(fake, time.Minute)

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- d.Notify("Title", "Body")
		}()
	}
	wg.Wait()
	close(errs)

	if fake.count() != 1 {
		t.Fatalf("expected exactly 1 forwarded call, got %d", fake.count())
	}

	var errCount int
	for err := range errs {
		if errors.Is(err, wantErr) {
			errCount++
		}
	}
	if errCount != 1 {
		t.Fatalf("expected 1 error from forwarded call, got %d", errCount)
	}
}

func TestWindowsNotifier_DoesNotInterpolateUntrustedInput(t *testing.T) {
	title := `$(Remove-Item -Force C:\temp) <tag>`
	body := `'; Start-Process calc.exe # "quote" & 'amp'`
	appID := `Estral.Test';whoami #`

	var captured *exec.Cmd
	n := NewWindowsNotifier(appID)
	n.runCmd = func(cmd *exec.Cmd) error {
		captured = cmd
		return nil
	}

	if err := n.Notify(title, body); err != nil {
		t.Fatalf("Notify returned unexpected error: %v", err)
	}
	if captured == nil {
		t.Fatal("expected command to be constructed")
	}

	argsJoined := strings.Join(captured.Args, " ")
	for _, secret := range []string{"Remove-Item", "calc.exe", "whoami", title, body, appID} {
		if strings.Contains(argsJoined, secret) {
			t.Errorf("untrusted input %q appeared in command args: %s", secret, argsJoined)
		}
	}

	var gotXML, gotAppID string
	for _, kv := range captured.Env {
		if val, ok := strings.CutPrefix(kv, toastEnvVar+"="); ok {
			gotXML = val
		}
		if val, ok := strings.CutPrefix(kv, appIDEnvVar+"="); ok {
			gotAppID = val
		}
	}
	if gotXML != BuildToastXML(title, body) {
		t.Errorf("unexpected %s env value: %q", toastEnvVar, gotXML)
	}
	if gotAppID != appID {
		t.Errorf("unexpected %s env value: %q, want %q", appIDEnvVar, gotAppID, appID)
	}
}

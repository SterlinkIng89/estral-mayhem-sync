package notify

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	defaultAppID = "Estral.MayhemSync"
	toastEnvVar  = "MAYHEM_TOAST_XML"
	appIDEnvVar  = "MAYHEM_TOAST_APP_ID"
)

const toastScript = `
$ErrorActionPreference = 'Stop'
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] | Out-Null
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml($env:MAYHEM_TOAST_XML)
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:MAYHEM_TOAST_APP_ID).Show($toast)
`

// Notifier delivers desktop notifications.
type Notifier interface {
	Notify(title, body string) error
}

// BuildToastXML renders a Windows ToastGeneric XML payload with XML-escaped text.
func BuildToastXML(title, body string) string {
	var b strings.Builder
	b.WriteString(`<toast><visual><binding template="ToastGeneric"><text>`)
	_ = xml.EscapeText(&b, []byte(title))
	b.WriteString(`</text><text>`)
	_ = xml.EscapeText(&b, []byte(body))
	b.WriteString(`</text></binding></visual></toast>`)
	return b.String()
}

// Debouncer forwards a notification and suppresses subsequent calls until cooldown elapses.
type Debouncer struct {
	next     Notifier
	cooldown time.Duration
	now      func() time.Time

	mu   sync.Mutex
	last time.Time
}

// NewDebouncer wraps next with a cooldown window.
func NewDebouncer(next Notifier, cooldown time.Duration) *Debouncer {
	return &Debouncer{
		next:     next,
		cooldown: cooldown,
		now:      time.Now,
	}
}

// Notify forwards to the wrapped notifier if the cooldown window has elapsed.
func (d *Debouncer) Notify(title, body string) error {
	if d == nil || d.next == nil {
		return nil
	}

	now := d.now()
	d.mu.Lock()
	if !d.last.IsZero() && d.cooldown > 0 && now.Sub(d.last) < d.cooldown {
		d.mu.Unlock()
		return nil
	}
	d.last = now
	d.mu.Unlock()

	return d.next.Notify(title, body)
}

// WindowsNotifier sends native Windows 10/11 WinRT toast notifications via PowerShell.
type WindowsNotifier struct {
	AppID  string
	runCmd func(cmd *exec.Cmd) error
}

// NewWindowsNotifier creates a WindowsNotifier for the given application ID.
func NewWindowsNotifier(appID string) *WindowsNotifier {
	if strings.TrimSpace(appID) == "" {
		appID = defaultAppID
	}
	return &WindowsNotifier{AppID: appID}
}

func (n *WindowsNotifier) buildCommand(title, body string) *exec.Cmd {
	appID := n.AppID
	if strings.TrimSpace(appID) == "" {
		appID = defaultAppID
	}
	cmd := exec.Command(
		"powershell",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-Command", toastScript,
	)
	cmd.Env = append(
		os.Environ(),
		toastEnvVar+"="+BuildToastXML(title, body),
		appIDEnvVar+"="+appID,
	)
	hideWindow(cmd)
	return cmd
}

// Notify invokes PowerShell in a hidden window with the toast XML passed via environment variables.
func (n *WindowsNotifier) Notify(title, body string) error {
	if n == nil {
		return nil
	}
	cmd := n.buildCommand(title, body)
	if n.runCmd != nil {
		return n.runCmd(cmd)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("notify: send toast: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

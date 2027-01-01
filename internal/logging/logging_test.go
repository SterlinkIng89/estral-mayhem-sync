package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestOpenAndWriteRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")

	l, err := Open(logPath, DefaultMaxSize, DefaultMaxFiles)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() {
		if err := l.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()

	const (
		token    = "tok_super_secret_value_12345"
		password = "lcu_lockfile_password_98765"
	)

	l.AddSecret("")
	l.AddSecret(token)
	l.AddSecret(password)

	l.Printf("pairing saved token=%s", token)
	l.Printf("connected with password=%s", password)
	l.Printf("Authorization: Bearer another-bearer-token")
	l.Printf("Authorization: Basic cmlvdDphbm90aGVyLXBhc3N3b3Jk")
	l.Printf("normal log line ok")

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	content := string(data)

	for _, forbidden := range []string{token, password, "another-bearer-token", "cmlvdDphbm90aGVyLXBhc3N3b3Jk"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("log file leaked secret %q:\n%s", forbidden, content)
		}
	}
	if !strings.Contains(content, "[REDACTED]") {
		t.Errorf("expected [REDACTED] placeholder in log file:\n%s", content)
	}
	if !strings.Contains(content, "normal log line ok") {
		t.Errorf("expected normal log message in log file:\n%s", content)
	}
}

func TestRotationBySizeAndMaxFiles(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")

	l, err := Open(logPath, 200, 2)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() {
		if err := l.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()

	for i := 0; i < 25; i++ {
		l.Printf("entry-%02d: %s", i, strings.Repeat("x", 40))
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 2 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("got %d files (%v), want 2", len(entries), names)
	}

	if _, err := os.Stat(logPath); err != nil {
		t.Errorf("active log %q missing: %v", logPath, err)
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Errorf("rotated log %q missing: %v", logPath+".1", err)
	}
	if _, err := os.Stat(logPath + ".2"); !os.IsNotExist(err) {
		t.Errorf("unexpected extra backup file %q exists", logPath+".2")
	}

	activeData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(active) error = %v", err)
	}
	if int64(len(activeData)) > 200 {
		t.Errorf("active log size %d exceeds maxSize 200", len(activeData))
	}
	if !strings.Contains(string(activeData), "entry-24") {
		t.Errorf("expected latest entry in active log, got:\n%s", string(activeData))
	}
}

func TestRedactLongestFirst(t *testing.T) {
	dir := t.TempDir()
	l, err := Open(filepath.Join(dir, "agent.log"), DefaultMaxSize, DefaultMaxFiles)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = l.Close() }()

	l.AddSecret("abc")
	l.AddSecret("abcdef")

	got := l.Redact("value=abcdef!")
	want := "value=[REDACTED]!"
	if got != want {
		t.Errorf("Redact() = %q, want %q", got, want)
	}
}

func TestConcurrentWritesAndSecretRegistration(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "agent.log")

	l, err := Open(logPath, 512, 2)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = l.Close() }()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			secret := fmt.Sprintf("secret-goroutine-%d", id)
			l.AddSecret(secret)
			for i := 0; i < 20; i++ {
				l.Printf("g=%d i=%d secret=%s", id, i, secret)
			}
		}(g)
	}
	wg.Wait()

	for _, name := range []string{"agent.log", "agent.log.1"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for g := 0; g < 8; g++ {
			secret := fmt.Sprintf("secret-goroutine-%d", g)
			if strings.Contains(string(data), secret) {
				t.Errorf("%s leaked %q", name, secret)
			}
		}
	}
}

package logging

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const (
	// DefaultMaxSize is the default per-file rotation threshold (1 MB).
	DefaultMaxSize int64 = 1 << 20
	// DefaultMaxFiles is the default total number of retained log files (active + backups).
	DefaultMaxFiles = 2

	redactedPlaceholder = "[REDACTED]"
)

var (
	bearerPattern = regexp.MustCompile(`(?i)\b(Bearer)\s+[^\s"']+`)
	basicPattern  = regexp.MustCompile(`(?i)\b(Basic)\s+[^\s"']+`)
)

// Logger writes timestamped log entries to a size-rotated file while redacting
// registered secrets and HTTP authorization credentials.
type Logger struct {
	mu       sync.Mutex
	path     string
	maxSize  int64
	maxFiles int
	file     *os.File
	size     int64
	secrets  []string
	stdLog   *log.Logger
}

// Open opens or creates the log file at path with size-based rotation.
// If maxSize <= 0, DefaultMaxSize is used. If maxFiles < 1, DefaultMaxFiles is used.
func Open(path string, maxSize int64, maxFiles int) (*Logger, error) {
	if path == "" {
		return nil, fmt.Errorf("logging: path is required")
	}
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	if maxFiles < 1 {
		maxFiles = DefaultMaxFiles
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("logging: create directory %q: %w", dir, err)
	}

	f, size, err := openLogFile(path)
	if err != nil {
		return nil, err
	}

	l := &Logger{
		path:     path,
		maxSize:  maxSize,
		maxFiles: maxFiles,
		file:     f,
		size:     size,
	}
	l.stdLog = log.New(l, "", log.LstdFlags)
	return l, nil
}

// AddSecret registers a secret value (such as a pairing token or lockfile password)
// to be replaced with [REDACTED] in all subsequent log output.
func (l *Logger) AddSecret(secret string) {
	if secret == "" {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if slices.Contains(l.secrets, secret) {
		return
	}
	l.secrets = append(l.secrets, secret)
	slices.SortFunc(l.secrets, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
}

// Redact returns s with all registered secrets and authorization header values replaced.
func (l *Logger) Redact(s string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.redactLocked(s)
}

func (l *Logger) redactLocked(s string) string {
	for _, secret := range l.secrets {
		s = strings.ReplaceAll(s, secret, redactedPlaceholder)
	}
	s = bearerPattern.ReplaceAllString(s, "$1 "+redactedPlaceholder)
	s = basicPattern.ReplaceAllString(s, "$1 "+redactedPlaceholder)
	return s
}

// Printf writes a formatted log line through the logger.
func (l *Logger) Printf(format string, args ...any) {
	l.stdLog.Printf(format, args...)
}

// Write redacts p, rotates the log file if necessary, and appends the line to disk.
// It returns len(p) on success to satisfy io.Writer callers.
func (l *Logger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file == nil {
		return 0, os.ErrClosed
	}

	redacted := []byte(l.redactLocked(string(p)))
	if l.size > 0 && l.size+int64(len(redacted)) > l.maxSize {
		if err := l.rotateLocked(); err != nil {
			return 0, err
		}
	}

	n, err := l.file.Write(redacted)
	l.size += int64(n)
	if err != nil {
		return n, err
	}
	return len(p), nil
}

// Close closes the underlying log file.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *Logger) rotateLocked() error {
	_ = l.file.Close()
	l.file = nil

	if l.maxFiles <= 1 {
		_ = os.Remove(l.path)
	} else {
		oldest := fmt.Sprintf("%s.%d", l.path, l.maxFiles-1)
		_ = os.Remove(oldest)

		for i := l.maxFiles - 1; i >= 2; i-- {
			src := fmt.Sprintf("%s.%d", l.path, i-1)
			dst := fmt.Sprintf("%s.%d", l.path, i)
			if err := os.Rename(src, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("logging: rotate %q to %q: %w", src, dst, err)
			}
		}

		firstBackup := l.path + ".1"
		if err := os.Rename(l.path, firstBackup); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("logging: rotate %q to %q: %w", l.path, firstBackup, err)
		}
	}

	f, size, err := openLogFile(l.path)
	if err != nil {
		return err
	}
	l.file = f
	l.size = size
	return nil
}

func openLogFile(path string) (*os.File, int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, 0, fmt.Errorf("logging: open %q: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("logging: stat %q: %w", path, err)
	}
	return f, info.Size(), nil
}

package lcu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultProtocol = "https"
	commandTimeout  = 5 * time.Second
)

// ErrClientNotRunning is returned when no running League client can be located.
var ErrClientNotRunning = errors.New("league client not running")

// Lockfile holds connection details for the local League Client Update (LCU) API.
type Lockfile struct {
	Port     int
	Password string
	Protocol string
}

var defaultInstallPaths = []string{
	`C:\Riot Games\League of Legends\lockfile`,
	`D:\Riot Games\League of Legends\lockfile`,
	`E:\Riot Games\League of Legends\lockfile`,
}

var registryHints = []struct {
	key   string
	value string
}{
	{
		key:   `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Riot Game league_of_legends.live`,
		value: "InstallLocation",
	},
	{
		key:   `HKLM\SOFTWARE\WOW6432Node\Riot Games, Inc\League of Legends`,
		value: "Location",
	},
	{
		key:   `HKLM\SOFTWARE\Riot Games, Inc\League of Legends`,
		value: "Location",
	},
}

// ParseLockfile parses a lockfile string formatted as name:pid:port:password:protocol.
func ParseLockfile(content string) (Lockfile, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return Lockfile{}, errors.New("lcu: lockfile content is empty")
	}

	parts := strings.Split(trimmed, ":")
	if len(parts) != 5 {
		return Lockfile{}, fmt.Errorf("lcu: invalid lockfile field count: got %d, want 5", len(parts))
	}

	port, err := parsePort(parts[2])
	if err != nil {
		return Lockfile{}, fmt.Errorf("lcu: invalid lockfile port: %w", err)
	}

	password := parts[3]
	if password == "" {
		return Lockfile{}, errors.New("lcu: lockfile password is empty")
	}

	protocol := parts[4]
	if protocol == "" {
		return Lockfile{}, errors.New("lcu: lockfile protocol is empty")
	}

	return Lockfile{
		Port:     port,
		Password: password,
		Protocol: protocol,
	}, nil
}

// ParseCommandLine extracts LCU connection details from a LeagueClientUx.exe command line.
func ParseCommandLine(cmdLine string) (Lockfile, error) {
	tokens := splitCommandLine(cmdLine)
	if len(tokens) == 0 {
		return Lockfile{}, errors.New("lcu: command line is empty")
	}

	var (
		portStr  string
		password string
		protocol = defaultProtocol
	)

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		name, val, hasEq := strings.Cut(tok, "=")
		if !hasEq && i+1 < len(tokens) {
			val = tokens[i+1]
		}
		switch name {
		case "--app-port":
			portStr = val
			if !hasEq && i+1 < len(tokens) {
				i++
			}
		case "--remoting-auth-token":
			password = val
			if !hasEq && i+1 < len(tokens) {
				i++
			}
		case "--remoting-protocol":
			if val != "" {
				protocol = val
			}
			if !hasEq && i+1 < len(tokens) {
				i++
			}
		}
	}

	if portStr == "" {
		return Lockfile{}, errors.New("lcu: command line missing --app-port")
	}
	port, err := parsePort(portStr)
	if err != nil {
		return Lockfile{}, fmt.Errorf("lcu: invalid --app-port: %w", err)
	}
	if password == "" {
		return Lockfile{}, errors.New("lcu: command line missing --remoting-auth-token")
	}

	return Lockfile{
		Port:     port,
		Password: password,
		Protocol: protocol,
	}, nil
}

// Discover locates a running League client by checking known install paths and
// Windows registry hints for the lockfile, falling back to inspecting the
// command line of LeagueClientUx.exe.
func Discover() (Lockfile, error) {
	seen := make(map[string]struct{}, len(defaultInstallPaths)+len(registryHints))
	tryPath := func(raw string) (Lockfile, bool) {
		cleaned := filepath.Clean(strings.TrimSpace(raw))
		if cleaned == "" || cleaned == "." {
			return Lockfile{}, false
		}
		key := strings.ToLower(cleaned)
		if _, exists := seen[key]; exists {
			return Lockfile{}, false
		}
		seen[key] = struct{}{}

		data, err := os.ReadFile(cleaned)
		if err != nil {
			return Lockfile{}, false
		}
		lf, err := ParseLockfile(string(data))
		return lf, err == nil
	}

	for _, path := range defaultInstallPaths {
		if lf, ok := tryPath(path); ok {
			return lf, nil
		}
	}

	for _, hint := range registryHints {
		if installDir := queryRegistryString(hint.key, hint.value); installDir != "" {
			if lf, ok := tryPath(filepath.Join(installDir, "lockfile")); ok {
				return lf, nil
			}
		}
	}

	lines, err := queryProcessCommandLines()
	if err == nil {
		for _, line := range lines {
			if lf, parseErr := ParseCommandLine(line); parseErr == nil {
				return lf, nil
			}
		}
	}

	return Lockfile{}, ErrClientNotRunning
}

func parsePort(raw string) (int, error) {
	port, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("port %q is not numeric", raw)
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("port %d out of range", port)
	}
	return port, nil
}

func splitCommandLine(cmdLine string) []string {
	var (
		tokens  []string
		current strings.Builder
		inQuote bool
	)

	flush := func() {
		if current.Len() > 0 {
			tokens = append(tokens, current.String())
			current.Reset()
		}
	}

	for i := 0; i < len(cmdLine); i++ {
		ch := cmdLine[i]
		switch {
		case ch == '"':
			inQuote = !inQuote
		case (ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n') && !inQuote:
			flush()
		default:
			current.WriteByte(ch)
		}
	}
	flush()
	return tokens
}

func queryRegistryString(key, valueName string) string {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "reg", "query", key, "/v", valueName).Output()
	if err != nil {
		return ""
	}

	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(strings.ToLower(trimmed), strings.ToLower(valueName)) {
			continue
		}
		idx := strings.Index(trimmed, "REG_")
		if idx == -1 {
			continue
		}
		rest := trimmed[idx:]
		fields := strings.SplitN(rest, " ", 2)
		if len(fields) == 2 {
			return strings.TrimSpace(fields[1])
		}
	}

	return ""
}

func queryProcessCommandLines() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	const script = `Get-CimInstance Win32_Process -Filter "Name='LeagueClientUx.exe'" | Select-Object -ExpandProperty CommandLine`
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil, err
	}

	rawLines := strings.Split(string(out), "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines, nil
}

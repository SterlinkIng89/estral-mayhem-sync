package lcu_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
)

func TestParseLockfile(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    lcu.Lockfile
		wantErr bool
	}{
		{
			name:  "valid lockfile",
			input: "LeagueClient:12345:54321:sample-secret-token:https",
			want: lcu.Lockfile{
				Port:     54321,
				Password: "sample-secret-token",
				Protocol: "https",
			},
		},
		{
			name:  "valid lockfile with trailing CRLF",
			input: "LeagueClient:999:44321:another-secret:https\r\n",
			want: lcu.Lockfile{
				Port:     44321,
				Password: "another-secret",
				Protocol: "https",
			},
		},
		{
			name:    "empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:    "too few fields",
			input:   "LeagueClient:12345:54321:sample-secret-token",
			wantErr: true,
		},
		{
			name:    "too many fields",
			input:   "LeagueClient:12345:54321:sample-secret-token:https:extra",
			wantErr: true,
		},
		{
			name:    "non-numeric port",
			input:   "LeagueClient:12345:notaport:sample-secret-token:https",
			wantErr: true,
		},
		{
			name:    "port zero",
			input:   "LeagueClient:12345:0:sample-secret-token:https",
			wantErr: true,
		},
		{
			name:    "port above max",
			input:   "LeagueClient:12345:70000:sample-secret-token:https",
			wantErr: true,
		},
		{
			name:    "empty password",
			input:   "LeagueClient:12345:54321::https",
			wantErr: true,
		},
		{
			name:    "empty protocol",
			input:   "LeagueClient:12345:54321:sample-secret-token:",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := lcu.ParseLockfile(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseLockfile(%q) expected error, got nil", tc.input)
				}
				if tc.input != "" && strings.Contains(err.Error(), "sample-secret-token") {
					t.Fatalf("ParseLockfile error leaked password: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseLockfile(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("ParseLockfile(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
		})
	}
}

func TestParseCommandLine(t *testing.T) {
	tests := []struct {
		name    string
		cmdLine string
		want    lcu.Lockfile
		wantErr bool
	}{
		{
			name:    "typical quoted LeagueClientUx command line",
			cmdLine: `"C:\Riot Games\League of Legends\LeagueClientUx.exe" "--riotclient-auth-token=ignored" "--remoting-auth-token=sample-token-123" "--app-port=51234" "--region=LA1"`,
			want: lcu.Lockfile{
				Port:     51234,
				Password: "sample-token-123",
				Protocol: "https",
			},
		},
		{
			name:    "unquoted flags with explicit protocol",
			cmdLine: `LeagueClientUx.exe --app-port=60000 --remoting-auth-token=abc_XYZ-99 --remoting-protocol=http`,
			want: lcu.Lockfile{
				Port:     60000,
				Password: "abc_XYZ-99",
				Protocol: "http",
			},
		},
		{
			name:    "space separated flags",
			cmdLine: `LeagueClientUx.exe --app-port 49152 --remoting-auth-token space-token`,
			want: lcu.Lockfile{
				Port:     49152,
				Password: "space-token",
				Protocol: "https",
			},
		},
		{
			name:    "empty command line",
			cmdLine: "",
			wantErr: true,
		},
		{
			name:    "missing app-port",
			cmdLine: `"LeagueClientUx.exe" "--remoting-auth-token=sample-token-123"`,
			wantErr: true,
		},
		{
			name:    "missing remoting-auth-token",
			cmdLine: `"LeagueClientUx.exe" "--app-port=51234"`,
			wantErr: true,
		},
		{
			name:    "non-numeric app-port",
			cmdLine: `"LeagueClientUx.exe" "--app-port=abc" "--remoting-auth-token=sample-token-123"`,
			wantErr: true,
		},
		{
			name:    "out-of-range app-port",
			cmdLine: `"LeagueClientUx.exe" "--app-port=99999" "--remoting-auth-token=sample-token-123"`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := lcu.ParseCommandLine(tc.cmdLine)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseCommandLine() expected error, got nil")
				}
				if strings.Contains(err.Error(), "sample-token-123") {
					t.Fatalf("ParseCommandLine error leaked token: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCommandLine() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ParseCommandLine() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDiscoverReturnsErrClientNotRunningWhenNothingFound(t *testing.T) {
	_, err := lcu.Discover()
	if err == nil {
		t.Skip("League client appears to be running on this machine")
	}
	if !errors.Is(err, lcu.ErrClientNotRunning) {
		t.Fatalf("Discover() error = %v, want errors.Is(_, ErrClientNotRunning)", err)
	}
}

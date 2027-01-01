package pairing

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setFastPollInterval(t *testing.T, d time.Duration) {
	t.Helper()
	prev := pollInterval
	pollInterval = d
	t.Cleanup(func() {
		pollInterval = prev
	})
}

func TestPairPendingThenAuthorized(t *testing.T) {
	setFastPollInterval(t, 5*time.Millisecond)

	const (
		pairCode  = "AB12CD34"
		wantToken = "test-bearer-token-value"
	)

	var statusCalls atomic.Int32
	var srvURL string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/pair/start":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"code":         pairCode,
				"expiresAt":    time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
				"authorizeUrl": srvURL + "/pair?code=" + pairCode,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mayhem/pair/status":
			if got := r.URL.Query().Get("code"); got != pairCode {
				t.Errorf("status code query = %q, want %q", got, pairCode)
			}
			call := statusCalls.Add(1)
			if call < 3 {
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status": "authorized",
				"token":  wantToken,
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	var openedURL, gotCode string
	token, err := PairWithCode(context.Background(), srv.URL+"/", func(u string) error {
		openedURL = u
		return nil
	}, func(code string) {
		gotCode = code
	})
	if err != nil {
		t.Fatalf("PairWithCode() unexpected error: %v", err)
	}
	if gotCode != pairCode {
		t.Fatalf("onCode = %q, want %q", gotCode, pairCode)
	}
	if token != wantToken {
		t.Fatalf("Pair() token = %q, want %q", token, wantToken)
	}
	if openedURL != srv.URL+"/pair?code="+pairCode {
		t.Fatalf("opened URL = %q, want %q", openedURL, srv.URL+"/pair?code="+pairCode)
	}
	if got := statusCalls.Load(); got != 3 {
		t.Fatalf("status poll count = %d, want 3", got)
	}
}

func TestPairExpiredReturnsErrExpired(t *testing.T) {
	setFastPollInterval(t, 5*time.Millisecond)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/pair/start":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"code":         "EXP12345",
				"expiresAt":    time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
				"authorizeUrl": srvURL + "/pair?code=EXP12345",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mayhem/pair/status":
			w.WriteHeader(http.StatusGone)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "expired"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	token, err := Pair(context.Background(), srv.URL, func(string) error { return nil })
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("Pair() err = %v, want ErrExpired", err)
	}
	if token != "" {
		t.Fatalf("Pair() token = %q, want empty", token)
	}
}

func TestPairContextCancelStopsPolling(t *testing.T) {
	setFastPollInterval(t, 10*time.Millisecond)

	var statusCalls atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/pair/start":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"code":         "CXL12345",
				"expiresAt":    time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
				"authorizeUrl": srvURL + "/pair?code=CXL12345",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mayhem/pair/status":
			statusCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()

	token, err := Pair(ctx, srv.URL, func(string) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("Pair() err = %v, want context cancellation", err)
	}
	if token != "" {
		t.Fatalf("Pair() token = %q, want empty", token)
	}

	callsAtCancel := statusCalls.Load()
	time.Sleep(40 * time.Millisecond)
	if after := statusCalls.Load(); after != callsAtCancel {
		t.Fatalf("polling continued after ctx cancel: before=%d after=%d", callsAtCancel, after)
	}
}

func TestPairOnlyOpensAllowedURLs(t *testing.T) {
	setFastPollInterval(t, 5*time.Millisecond)

	tests := []struct {
		name         string
		authorizeURL string
		wantAllowed  bool
	}{
		{name: "https remote", authorizeURL: "https://estral.example.com/pair?code=AB12CD34", wantAllowed: true},
		{name: "http localhost", authorizeURL: "http://localhost:3000/pair?code=AB12CD34", wantAllowed: true},
		{name: "http 127.0.0.1", authorizeURL: "http://127.0.0.1:8080/pair?code=AB12CD34", wantAllowed: true},
		{name: "http ipv6 loopback", authorizeURL: "http://[::1]:8080/pair?code=AB12CD34", wantAllowed: true},
		{name: "http remote rejected", authorizeURL: "http://estral.example.com/pair?code=AB12CD34", wantAllowed: false},
		{name: "file scheme rejected", authorizeURL: "file:///C:/Windows/System32/calc.exe", wantAllowed: false},
		{name: "javascript scheme rejected", authorizeURL: "javascript:alert(1)", wantAllowed: false},
		{name: "empty url rejected", authorizeURL: "", wantAllowed: false},
		{name: "missing host rejected", authorizeURL: "https:///pair?code=AB12CD34", wantAllowed: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/mayhem/pair/start":
					_ = json.NewEncoder(w).Encode(map[string]string{
						"code":         "URL12345",
						"expiresAt":    time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
						"authorizeUrl": tc.authorizeURL,
					})
				case "/api/mayhem/pair/status":
					_ = json.NewEncoder(w).Encode(map[string]string{
						"status": "authorized",
						"token":  "tok",
					})
				}
			}))
			defer srv.Close()

			var opened bool
			_, err := Pair(context.Background(), srv.URL, func(string) error {
				opened = true
				return nil
			})

			if tc.wantAllowed {
				if err != nil {
					t.Fatalf("Pair() unexpected error for %q: %v", tc.authorizeURL, err)
				}
				if !opened {
					t.Fatalf("expected open to be called for %q", tc.authorizeURL)
				}
				return
			}

			if err == nil {
				t.Fatalf("Pair() expected error for disallowed URL %q, got nil", tc.authorizeURL)
			}
			if opened {
				t.Fatalf("open must not be called for disallowed URL %q", tc.authorizeURL)
			}
		})
	}
}

func TestOpenBrowserRejectsDisallowedURL(t *testing.T) {
	err := OpenBrowser("http://example.com/pair?code=AB12CD34")
	if err == nil {
		t.Fatal("OpenBrowser() expected error for non-loopback http URL, got nil")
	}
	if !strings.Contains(err.Error(), "disallowed") {
		t.Fatalf("OpenBrowser() err = %v, expected disallowed URL error", err)
	}
}

func TestPairRetriesTransientStatusErrors(t *testing.T) {
	setFastPollInterval(t, 5*time.Millisecond)

	var statusCalls atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/pair/start":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"code":         "RTY12345",
				"expiresAt":    time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
				"authorizeUrl": srvURL + "/pair?code=RTY12345",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/mayhem/pair/status":
			call := statusCalls.Add(1)
			switch call {
			case 1:
				w.WriteHeader(http.StatusInternalServerError)
			case 2:
				w.WriteHeader(http.StatusTooManyRequests)
			default:
				_ = json.NewEncoder(w).Encode(map[string]string{
					"status": "authorized",
					"token":  "recovered-token",
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	token, err := Pair(context.Background(), srv.URL, func(string) error { return nil })
	if err != nil {
		t.Fatalf("Pair() unexpected error: %v", err)
	}
	if token != "recovered-token" {
		t.Fatalf("Pair() token = %q, want %q", token, "recovered-token")
	}
	if got := statusCalls.Load(); got != 3 {
		t.Fatalf("status poll count = %d, want 3", got)
	}
}

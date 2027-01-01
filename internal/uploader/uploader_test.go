package uploader

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsMayhem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		match string
		want  bool
	}{
		{
			name:  "queueId 2400",
			match: `{"gameId":1,"queueId":2400,"participants":[]}`,
			want:  true,
		},
		{
			name:  "queueId 420",
			match: `{"gameId":1,"queueId":420}`,
			want:  false,
		},
		{
			name:  "missing queueId",
			match: `{"gameId":1}`,
			want:  false,
		},
		{
			name:  "null queueId",
			match: `{"gameId":1,"queueId":null}`,
			want:  false,
		},
		{
			name:  "string queueId",
			match: `{"gameId":1,"queueId":"2400"}`,
			want:  false,
		},
		{
			name:  "float queueId",
			match: `{"gameId":1,"queueId":2400.5}`,
			want:  false,
		},
		{
			name:  "nested queueId only",
			match: `{"gameId":1,"meta":{"queueId":2400}}`,
			want:  false,
		},
		{
			name:  "invalid json",
			match: `{not-json`,
			want:  false,
		},
		{
			name:  "empty payload",
			match: ``,
			want:  false,
		},
		{
			name:  "json array",
			match: `[2400]`,
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsMayhem(json.RawMessage(tc.match)); got != tc.want {
				t.Fatalf("IsMayhem(%s) = %v, want %v", tc.match, got, tc.want)
			}
		})
	}
}

func TestSendStatusMappings(t *testing.T) {
	t.Parallel()

	const testToken = "secret-test-bearer-token-do-not-leak"

	tests := []struct {
		name       string
		statusCode int
		want       Result
		wantErr    bool
	}{
		{name: "201 Created", statusCode: http.StatusCreated, want: Created, wantErr: false},
		{name: "200 Duplicate", statusCode: http.StatusOK, want: Duplicate, wantErr: false},
		{name: "401 Unauthorized", statusCode: http.StatusUnauthorized, want: Unauthorized, wantErr: false},
		{name: "403 NotLinked", statusCode: http.StatusForbidden, want: NotLinked, wantErr: false},
		{name: "413 Rejected", statusCode: http.StatusRequestEntityTooLarge, want: Rejected, wantErr: true},
		{name: "422 Rejected", statusCode: http.StatusUnprocessableEntity, want: Rejected, wantErr: false},
		{name: "429 Retry", statusCode: http.StatusTooManyRequests, want: Retry, wantErr: true},
		{name: "500 Retry", statusCode: http.StatusInternalServerError, want: Retry, wantErr: true},
		{name: "502 Retry", statusCode: http.StatusBadGateway, want: Retry, wantErr: true},
		{name: "503 Retry", statusCode: http.StatusServiceUnavailable, want: Retry, wantErr: true},
		{name: "400 Rejected", statusCode: http.StatusBadRequest, want: Rejected, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %s, want POST", r.Method)
				}
				if r.URL.Path != "/api/mayhem/ingest" {
					t.Errorf("path = %s, want /api/mayhem/ingest", r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
					t.Errorf("Authorization header = %q, want Bearer token", got)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want application/json", got)
				}
				w.WriteHeader(tc.statusCode)
			}))
			defer srv.Close()

			u := New(srv.URL, testToken)
			match := json.RawMessage(`{"gameId":1234567890,"platformId":"LA1","queueId":2400}`)
			got, err := u.Send(context.Background(), "LA1", 1234567890, match)
			if got != tc.want {
				t.Fatalf("Send() result = %v, want %v", got, tc.want)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("Send() err = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), testToken) {
				t.Fatalf("Send() error leaked token: %v", err)
			}
		})
	}
}

func TestSendNetworkErrorReturnsRetryWithoutLeakingToken(t *testing.T) {
	t.Parallel()

	const testToken = "secret-network-error-token"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	baseURL := srv.URL
	srv.Close()

	u := New(baseURL, testToken)
	match := json.RawMessage(`{"gameId":42,"queueId":2400}`)
	got, err := u.Send(context.Background(), "LA1", 42, match)
	if got != Retry {
		t.Fatalf("Send() result = %v, want Retry (%v)", got, Retry)
	}
	if err == nil {
		t.Fatal("Send() expected error on network failure, got nil")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("Send() error leaked token: %v", err)
	}
}

func TestSendBodyContainsExactKeys(t *testing.T) {
	t.Parallel()

	var rawBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		rawBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	u := New(srv.URL+"/", "tok-123")
	match := json.RawMessage(`{"gameId":999,"platformId":"LA1","queueId":2400,"participants":[]}`)

	got, err := u.Send(context.Background(), "LA1", 999, match)
	if err != nil {
		t.Fatalf("Send() unexpected error: %v", err)
	}
	if got != Created {
		t.Fatalf("Send() result = %v, want Created", got)
	}

	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &decoded); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}

	if len(decoded) != 3 {
		t.Fatalf("body has %d keys (%v), want exactly 3", len(decoded), decoded)
	}
	for _, key := range []string{"platformId", "gameId", "match"} {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("body missing required key %q", key)
		}
	}

	var platformID string
	if err := json.Unmarshal(decoded["platformId"], &platformID); err != nil || platformID != "LA1" {
		t.Fatalf("platformId = %s (err=%v), want \"LA1\"", decoded["platformId"], err)
	}

	var gameID int64
	if err := json.Unmarshal(decoded["gameId"], &gameID); err != nil || gameID != 999 {
		t.Fatalf("gameId = %s (err=%v), want 999", decoded["gameId"], err)
	}

	if string(decoded["match"]) != string(match) {
		t.Fatalf("match = %s, want %s", decoded["match"], match)
	}
}

func TestSendRateLimitParsesRetryAfter(t *testing.T) {
	t.Parallel()

	futureDate := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Second)

	tests := []struct {
		name     string
		header   string
		wantZero bool
		wantMin  time.Duration
		wantMax  time.Duration
	}{
		{name: "empty header", header: "", wantZero: true},
		{name: "integer seconds", header: "30", wantMin: 30 * time.Second, wantMax: 30 * time.Second},
		{name: "zero seconds", header: "0", wantZero: true},
		{name: "negative seconds", header: "-5", wantZero: true},
		{name: "invalid value", header: "soon", wantZero: true},
		{name: "http date future", header: futureDate.Format(http.TimeFormat), wantMin: 110 * time.Second, wantMax: 125 * time.Second},
		{name: "http date past", header: time.Now().UTC().Add(-time.Minute).Format(http.TimeFormat), wantZero: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header != "" {
					w.Header().Set("Retry-After", tc.header)
				}
				w.WriteHeader(http.StatusTooManyRequests)
			}))
			defer srv.Close()

			u := New(srv.URL, "tok-429")
			got, err := u.Send(context.Background(), "LA1", 42, json.RawMessage(`{"gameId":42,"queueId":2400}`))
			if got != Retry {
				t.Fatalf("Send() result = %v, want Retry", got)
			}
			var rlErr *RateLimitError
			if !errors.As(err, &rlErr) {
				t.Fatalf("Send() error = %T (%v), want *RateLimitError", err, err)
			}
			if tc.wantZero {
				if rlErr.RetryAfter != 0 {
					t.Fatalf("RetryAfter = %v, want 0", rlErr.RetryAfter)
				}
				return
			}
			if rlErr.RetryAfter < tc.wantMin || rlErr.RetryAfter > tc.wantMax {
				t.Fatalf("RetryAfter = %v, want in [%v, %v]", rlErr.RetryAfter, tc.wantMin, tc.wantMax)
			}
		})
	}
}

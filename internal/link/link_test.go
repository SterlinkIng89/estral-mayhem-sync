package link

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
)

func TestLinkStatusMappings(t *testing.T) {
	t.Parallel()

	const testToken = "emt_secret-test-bearer-token-do-not-leak"
	id := lcu.Identity{
		PUUID:      "puuid-123",
		GameName:   "PlayerOne",
		TagLine:    "LAN",
		PlatformID: "LA1",
	}

	tests := []struct {
		name       string
		statusCode int
		body       string
		want       Status
		wantErr    bool
	}{
		{
			name:       "200 linked",
			statusCode: http.StatusOK,
			body:       `{"status":"linked","verified":false}`,
			want:       Linked,
			wantErr:    false,
		},
		{
			name:       "200 already_linked",
			statusCode: http.StatusOK,
			body:       `{"status":"already_linked","verified":false}`,
			want:       AlreadyLinked,
			wantErr:    false,
		},
		{
			name:       "200 unknown status",
			statusCode: http.StatusOK,
			body:       `{"status":"unexpected"}`,
			want:       Retry,
			wantErr:    true,
		},
		{
			name:       "200 invalid json",
			statusCode: http.StatusOK,
			body:       `{not-json`,
			want:       Retry,
			wantErr:    true,
		},
		{
			name:       "409 conflict other user",
			statusCode: http.StatusConflict,
			body:       `{"error":"account_linked_to_other_user"}`,
			want:       ConflictOtherUser,
			wantErr:    false,
		},
		{
			name:       "401 unauthorized",
			statusCode: http.StatusUnauthorized,
			body:       `{"error":"unauthorized"}`,
			want:       Unauthorized,
			wantErr:    false,
		},
		{
			name:       "429 retry",
			statusCode: http.StatusTooManyRequests,
			want:       Retry,
			wantErr:    true,
		},
		{
			name:       "500 retry",
			statusCode: http.StatusInternalServerError,
			want:       Retry,
			wantErr:    true,
		},
		{
			name:       "502 retry",
			statusCode: http.StatusBadGateway,
			want:       Retry,
			wantErr:    true,
		},
		{
			name:       "503 retry",
			statusCode: http.StatusServiceUnavailable,
			want:       Retry,
			wantErr:    true,
		},
		{
			name:       "400 unexpected status",
			statusCode: http.StatusBadRequest,
			want:       Retry,
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("method = %s, want POST", r.Method)
				}
				if r.URL.Path != "/api/mayhem/link" {
					t.Errorf("path = %s, want /api/mayhem/link", r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
					t.Errorf("Authorization header = %q, want Bearer token", got)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want application/json", got)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			got, err := Link(context.Background(), srv.URL, testToken, id)
			if got != tc.want {
				t.Fatalf("Link() status = %v, want %v", got, tc.want)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("Link() err = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), testToken) {
				t.Fatalf("Link() error leaked token: %v", err)
			}
		})
	}
}

func TestLinkNetworkErrorReturnsRetryWithoutLeakingToken(t *testing.T) {
	t.Parallel()

	const testToken = "emt_secret-network-error-token"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	baseURL := srv.URL
	srv.Close()

	got, err := Link(context.Background(), baseURL, testToken, lcu.Identity{
		PUUID:      "puuid-456",
		GameName:   "OfflineUser",
		TagLine:    "LAS",
		PlatformID: "LA2",
	})
	if got != Retry {
		t.Fatalf("Link() status = %v, want Retry (%v)", got, Retry)
	}
	if err == nil {
		t.Fatal("Link() expected error on network failure, got nil")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("Link() error leaked token: %v", err)
	}
}

func TestLinkBodyContainsExactKeys(t *testing.T) {
	t.Parallel()

	const testToken = "emt_exact-keys-token"
	var rawBody []byte
	var authHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		var err error
		rawBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"linked","verified":false}`)
	}))
	defer srv.Close()

	id := lcu.Identity{
		PUUID:      "puuid-789",
		GameName:   "EstralPlayer",
		TagLine:    "MEX",
		PlatformID: "LA1",
	}

	got, err := Link(context.Background(), srv.URL+"/", testToken, id)
	if err != nil {
		t.Fatalf("Link() unexpected error: %v", err)
	}
	if got != Linked {
		t.Fatalf("Link() status = %v, want Linked", got)
	}
	if authHeader != "Bearer "+testToken {
		t.Fatalf("Authorization header = %q, want %q", authHeader, "Bearer "+testToken)
	}

	var decoded map[string]string
	if err := json.Unmarshal(rawBody, &decoded); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}

	if len(decoded) != 4 {
		t.Fatalf("body has %d keys (%v), want exactly 4", len(decoded), decoded)
	}
	want := map[string]string{
		"puuid":      id.PUUID,
		"gameName":   id.GameName,
		"tagLine":    id.TagLine,
		"platformId": id.PlatformID,
	}
	for k, v := range want {
		if decoded[k] != v {
			t.Fatalf("body[%q] = %q, want %q", k, decoded[k], v)
		}
	}
}

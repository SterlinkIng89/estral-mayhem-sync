package lcu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func lockfileFromServer(t *testing.T, srv *httptest.Server, password string) Lockfile {
	t.Helper()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse test server port %q: %v", u.Port(), err)
	}
	if u.Hostname() != "127.0.0.1" {
		t.Fatalf("expected test server bound to 127.0.0.1, got %q", u.Hostname())
	}

	return Lockfile{
		Port:     port,
		Password: password,
		Protocol: u.Scheme,
	}
}

func TestClientCurrentSummoner(t *testing.T) {
	const password = "test-lcu-password"

	var gotUser, gotPass string
	var gotAuthOK bool
	var gotPath string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotAuthOK = r.BasicAuth()
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"puuid":"puuid-123","gameName":"PlayerOne","tagLine":"TAG1","summonerId":999}`))
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	got, err := client.CurrentSummoner(context.Background())
	if err != nil {
		t.Fatalf("CurrentSummoner() unexpected error: %v", err)
	}

	if !gotAuthOK || gotUser != "riot" || gotPass != password {
		t.Fatalf("BasicAuth = (%q, %q, %v), want (%q, %q, true)", gotUser, gotPass, gotAuthOK, "riot", password)
	}
	if gotPath != "/lol-summoner/v1/current-summoner" {
		t.Fatalf("path = %q, want %q", gotPath, "/lol-summoner/v1/current-summoner")
	}
	want := Summoner{PUUID: "puuid-123", GameName: "PlayerOne", TagLine: "TAG1"}
	if got != want {
		t.Fatalf("CurrentSummoner() = %+v, want %+v", got, want)
	}
}

func TestClientPlatformID(t *testing.T) {
	const password = "test-lcu-password"

	var gotUser, gotPass string
	var gotAuthOK bool
	var gotPath string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotAuthOK = r.BasicAuth()
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"locale":"en_US","region":"LA1","webLanguage":"en","webRegion":"lan"}`))
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	got, err := client.PlatformID(context.Background())
	if err != nil {
		t.Fatalf("PlatformID() unexpected error: %v", err)
	}

	if !gotAuthOK || gotUser != "riot" || gotPass != password {
		t.Fatalf("BasicAuth = (%q, %q, %v), want (%q, %q, true)", gotUser, gotPass, gotAuthOK, "riot", password)
	}
	if gotPath != "/riotclient/region-locale" {
		t.Fatalf("path = %q, want %q", gotPath, "/riotclient/region-locale")
	}
	if got != "LA1" {
		t.Fatalf("PlatformID() = %q, want %q", got, "LA1")
	}
}

func TestClientPlatformIDEmptyReturnsTypedError(t *testing.T) {
	const password = "super-secret-password"

	cases := []struct {
		name string
		body string
	}{
		{name: "empty string", body: `{"region":""}`},
		{name: "whitespace only", body: `{"region":"   "}`},
		{name: "missing field", body: `{"locale":"en_US"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := NewClient(lockfileFromServer(t, srv, password))
			got, err := client.PlatformID(context.Background())
			if !errors.Is(err, ErrEmptyPlatformID) {
				t.Fatalf("PlatformID() err = %v, want ErrEmptyPlatformID", err)
			}
			if got != "" {
				t.Fatalf("PlatformID() = %q, want empty string", got)
			}
			if strings.Contains(err.Error(), password) {
				t.Fatalf("error %q leaked password", err.Error())
			}
		})
	}
}

func TestClientIdentity(t *testing.T) {
	const password = "super-secret-password"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "riot" || pass != password {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/lol-summoner/v1/current-summoner":
			_, _ = w.Write([]byte(`{"puuid":"puuid-123","gameName":"PlayerOne","tagLine":"TAG1"}`))
		case "/riotclient/region-locale":
			_, _ = w.Write([]byte(`{"region":"LA1","locale":"es_MX"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	got, err := client.Identity(context.Background())
	if err != nil {
		t.Fatalf("Identity() unexpected error: %v", err)
	}

	want := Identity{
		PUUID:      "puuid-123",
		GameName:   "PlayerOne",
		TagLine:    "TAG1",
		PlatformID: "LA1",
	}
	if got != want {
		t.Fatalf("Identity() = %+v, want %+v", got, want)
	}
}

func TestClientPlatformIDNonOKDoesNotLeakPassword(t *testing.T) {
	const password = "super-secret-password"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	_, err := client.PlatformID(context.Background())
	if err == nil {
		t.Fatal("PlatformID() expected error on HTTP 401, got nil")
	}
	if strings.Contains(err.Error(), password) {
		t.Fatalf("error %q leaked password", err.Error())
	}
}

func TestClientMatchList(t *testing.T) {
	const password = "test-lcu-password"

	var gotPath string
	var gotQuery url.Values
	var gotAuthOK bool
	var gotUser, gotPass string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotAuthOK = r.BasicAuth()
		gotPath = r.URL.Path
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"platformId": "LA1",
			"games": {
				"games": [
					{"gameId": 1001, "queueId": 2400, "platformId": "LA1"},
					{"gameId": 1002, "queueId": 450, "platformId": "LA1"}
				]
			}
		}`))
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	got, err := client.MatchList(context.Background(), "puuid-abc", 0, 19)
	if err != nil {
		t.Fatalf("MatchList() unexpected error: %v", err)
	}

	if !gotAuthOK || gotUser != "riot" || gotPass != password {
		t.Fatalf("BasicAuth = (%q, %q, %v), want (%q, %q, true)", gotUser, gotPass, gotAuthOK, "riot", password)
	}
	wantPath := "/lol-match-history/v1/products/lol/puuid-abc/matches"
	if gotPath != wantPath {
		t.Fatalf("path = %q, want %q", gotPath, wantPath)
	}
	if gotQuery.Get("begIndex") != "0" || gotQuery.Get("endIndex") != "19" {
		t.Fatalf("query = %v, want begIndex=0 and endIndex=19", gotQuery)
	}
	if len(got) != 2 {
		t.Fatalf("len(MatchList()) = %d, want 2", len(got))
	}
	wantFirst := MatchSummary{GameID: 1001, QueueID: 2400, PlatformID: "LA1"}
	wantSecond := MatchSummary{GameID: 1002, QueueID: 450, PlatformID: "LA1"}
	if got[0] != wantFirst || got[1] != wantSecond {
		t.Fatalf("MatchList() = %+v, want [%+v %+v]", got, wantFirst, wantSecond)
	}
}

func TestClientGameReturnsRawJSONUntouched(t *testing.T) {
	const password = "test-lcu-password"
	const rawBody = `{"gameId":1234567890,  "queueId":2400,"nested":{"extra":true,"order":[3,1,2]}}`

	var gotPath string
	var gotAuthOK bool
	var gotUser, gotPass string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPass, gotAuthOK = r.BasicAuth()
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(rawBody))
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	got, err := client.Game(context.Background(), 1234567890)
	if err != nil {
		t.Fatalf("Game() unexpected error: %v", err)
	}

	if !gotAuthOK || gotUser != "riot" || gotPass != password {
		t.Fatalf("BasicAuth = (%q, %q, %v), want (%q, %q, true)", gotUser, gotPass, gotAuthOK, "riot", password)
	}
	if gotPath != "/lol-match-history/v1/games/1234567890" {
		t.Fatalf("path = %q, want %q", gotPath, "/lol-match-history/v1/games/1234567890")
	}
	if string(got) != rawBody {
		t.Fatalf("Game() = %q, want exact raw JSON %q", string(got), rawBody)
	}
	if !json.Valid(got) {
		t.Fatalf("Game() returned invalid JSON: %q", string(got))
	}
}

func TestClientNonOKStatusReturnsErrorWithoutPassword(t *testing.T) {
	const password = "super-secret-password"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	client := NewClient(lockfileFromServer(t, srv, password))
	_, err := client.CurrentSummoner(context.Background())
	if err == nil {
		t.Fatal("CurrentSummoner() expected error on HTTP 401, got nil")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("error %q does not mention HTTP status 401", err.Error())
	}
	if strings.Contains(err.Error(), password) {
		t.Fatalf("error %q leaked password", err.Error())
	}
}

func TestClientRejectsNonLoopbackHosts(t *testing.T) {
	hosts := []string{
		"https://example.com:443",
		"https://192.168.1.10:2999",
		"https://localhost:2999",
		"https://[::1]:2999",
	}

	for _, baseURL := range hosts {
		t.Run(baseURL, func(t *testing.T) {
			client := NewClient(Lockfile{Port: 2999, Password: "pw", Protocol: "https"})
			client.baseURL = baseURL

			_, err := client.CurrentSummoner(context.Background())
			if err == nil {
				t.Fatalf("expected error dialing non-loopback host %s, got nil", baseURL)
			}
			if !strings.Contains(err.Error(), "127.0.0.1") && !strings.Contains(err.Error(), "non-loopback") {
				t.Fatalf("expected loopback restriction error for %s, got: %v", baseURL, err)
			}
		})
	}
}

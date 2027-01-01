package contract

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/link"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/pairing"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/uploader"
)

const (
	pairAlphabet     = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	pairCodeLen      = 8
	mayhemQueueID    = 2400
	maxIngestBytes   = 256 * 1024
	tokenPrefix      = "emt_"
	expectedTokenLen = len(tokenPrefix) + 43
	testUserJWT      = "test-insight-jwt"
	testUserID       = "user-1"
)

type pairRecord struct {
	ownerID    string
	token      string
	expiresAt  time.Time
	authorized bool
	consumed   bool
}

type fakeInsightServer struct {
	srv *httptest.Server

	mu            sync.Mutex
	codes         map[string]*pairRecord
	tokens        map[string]string // sha256(token) hex -> userID
	linkedPUUIDs  map[string]string // puuid -> userID
	ingested      map[string]struct{}
	rateLimitNext bool
	retryAfter    string
}

func newFakeInsightServer(t *testing.T) *fakeInsightServer {
	t.Helper()
	f := &fakeInsightServer{
		codes:        make(map[string]*pairRecord),
		tokens:       make(map[string]string),
		linkedPUUIDs: make(map[string]string),
		ingested:     make(map[string]struct{}),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeInsightServer) url() string {
	return f.srv.URL
}

func (f *fakeInsightServer) setRateLimit(retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateLimitNext = true
	f.retryAfter = retryAfter
}

func (f *fakeInsightServer) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/pair/start":
		f.handlePairStart(w)
	case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/pair/authorize":
		f.handlePairAuthorize(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/mayhem/pair/status":
		f.handlePairStatus(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/link":
		f.handleLink(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/mayhem/ingest":
		f.handleIngest(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeInsightServer) handlePairStart(w http.ResponseWriter) {
	code := randomCode()
	expiresAt := time.Now().Add(10 * time.Minute).UTC()

	f.mu.Lock()
	f.codes[code] = &pairRecord{expiresAt: expiresAt}
	f.mu.Unlock()

	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":         code,
		"expiresAt":    expiresAt.Format(time.RFC3339),
		"authorizeUrl": f.srv.URL + "/mayhem/pair?code=" + code,
	})
}

func (f *fakeInsightServer) handlePairAuthorize(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+testUserJWT {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	rec, ok := f.codes[body.Code]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "unknown_code"})
		return
	}
	if rec.consumed || time.Now().After(rec.expiresAt) {
		w.WriteHeader(http.StatusGone)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "expired"})
		return
	}
	if !rec.authorized {
		tok := randomToken()
		rec.ownerID = testUserID
		rec.token = tok
		rec.authorized = true
		f.tokens[hashToken(tok)] = testUserID
	}

	_ = json.NewEncoder(w).Encode(map[string]string{"status": "authorized"})
}

func (f *fakeInsightServer) handlePairStatus(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")

	f.mu.Lock()
	defer f.mu.Unlock()

	rec, ok := f.codes[code]
	if !ok || rec.consumed || time.Now().After(rec.expiresAt) {
		w.WriteHeader(http.StatusGone)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "expired"})
		return
	}
	if !rec.authorized {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
		return
	}

	tok := rec.token
	rec.token = ""
	rec.consumed = true

	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "authorized",
		"token":  tok,
	})
}

func (f *fakeInsightServer) authenticateDevice(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return "", false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	ownerID, exists := f.tokens[hashToken(token)]
	return ownerID, exists
}

func (f *fakeInsightServer) handleLink(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := f.authenticateDevice(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var body struct {
		PUUID      string `json:"puuid"`
		GameName   string `json:"gameName"`
		TagLine    string `json:"tagLine"`
		PlatformID string `json:"platformId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if existing, linked := f.linkedPUUIDs[body.PUUID]; linked {
		if existing != ownerID {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "account_linked_to_other_user"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "already_linked", "verified": false})
		return
	}

	f.linkedPUUIDs[body.PUUID] = ownerID
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "linked", "verified": false})
}

func (f *fakeInsightServer) handleIngest(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := f.authenticateDevice(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	f.mu.Lock()
	if f.rateLimitNext {
		f.rateLimitNext = false
		retryAfter := f.retryAfter
		f.mu.Unlock()
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	f.mu.Unlock()

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxIngestBytes+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(raw) > maxIngestBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}

	var payload struct {
		PlatformID string `json:"platformId"`
		GameID     int64  `json:"gameId"`
		Match      struct {
			QueueID               int `json:"queueId"`
			ParticipantIdentities []struct {
				Player struct {
					PUUID string `json:"puuid"`
				} `json:"player"`
			} `json:"participantIdentities"`
		} `json:"match"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	if payload.Match.QueueID != mayhemQueueID {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_queue"})
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	participantLinked := false
	for _, pi := range payload.Match.ParticipantIdentities {
		if f.linkedPUUIDs[pi.Player.PUUID] == ownerID {
			participantLinked = true
			break
		}
	}
	if !participantLinked {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "account_not_linked"})
		return
	}

	key := fmt.Sprintf("%s:%d", payload.PlatformID, payload.GameID)
	if _, exists := f.ingested[key]; exists {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "duplicate"})
		return
	}
	f.ingested[key] = struct{}{}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "created"})
}

func randomCode() string {
	b := make([]byte, pairCodeLen)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = pairAlphabet[int(b[i])%len(pairAlphabet)]
	}
	return string(b)
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func authorizePairCode(t *testing.T, apiBase, authorizeURL string) error {
	t.Helper()
	parsed, err := url.Parse(authorizeURL)
	if err != nil {
		return err
	}
	code := parsed.Query().Get("code")
	if code == "" {
		return errors.New("missing code in authorizeUrl")
	}

	body, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, apiBase+"/api/mayhem/pair/authorize", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+testUserJWT)
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("authorize returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func TestContractPairingLinkAndIngest(t *testing.T) {
	rawMatch, err := os.ReadFile(filepath.Join("..", "..", "testdata", "mayhem_game.json"))
	if err != nil {
		t.Fatalf("read mayhem fixture: %v", err)
	}
	if !uploader.IsMayhem(rawMatch) {
		t.Fatal("fixture mayhem_game.json must have queueId 2400")
	}

	var fixture struct {
		GameID                int64 `json:"gameId"`
		ParticipantIdentities []struct {
			Player struct {
				PUUID      string `json:"puuid"`
				GameName   string `json:"gameName"`
				TagLine    string `json:"tagLine"`
				PlatformID string `json:"platformId"`
			} `json:"player"`
		} `json:"participantIdentities"`
	}
	if err := json.Unmarshal(rawMatch, &fixture); err != nil {
		t.Fatalf("parse mayhem fixture: %v", err)
	}
	player := fixture.ParticipantIdentities[0].Player
	identity := lcu.Identity{
		PUUID:      player.PUUID,
		GameName:   player.GameName,
		TagLine:    player.TagLine,
		PlatformID: player.PlatformID,
	}

	srv := newFakeInsightServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var pairCode string
	token, err := pairing.Pair(ctx, srv.url(), func(authorizeURL string) error {
		parsed, parseErr := url.Parse(authorizeURL)
		if parseErr != nil {
			return parseErr
		}
		pairCode = parsed.Query().Get("code")
		return authorizePairCode(t, srv.url(), authorizeURL)
	})
	if err != nil {
		t.Fatalf("pairing.Pair() error: %v", err)
	}
	if !strings.HasPrefix(token, tokenPrefix) || len(token) != expectedTokenLen {
		t.Fatalf("pairing.Pair() token format invalid: got len=%d", len(token))
	}

	// Token must be returned exactly once; a follow-up status check returns 410.
	statusResp, err := http.Get(srv.url() + "/api/mayhem/pair/status?code=" + url.QueryEscape(pairCode))
	if err != nil {
		t.Fatalf("follow-up status request failed: %v", err)
	}
	_ = statusResp.Body.Close()
	if statusResp.StatusCode != http.StatusGone {
		t.Fatalf("consumed code status = %d, want %d", statusResp.StatusCode, http.StatusGone)
	}

	up := uploader.New(srv.url(), token)

	// 403 not linked before link.Link is called.
	res, err := up.Send(ctx, identity.PlatformID, fixture.GameID, rawMatch)
	if err != nil || res != uploader.NotLinked {
		t.Fatalf("ingest before link = (%v, %v), want (%v, nil)", res, err, uploader.NotLinked)
	}

	// Link account, then verify idempotent already_linked.
	linkStatus, err := link.Link(ctx, srv.url(), token, identity)
	if err != nil || linkStatus != link.Linked {
		t.Fatalf("link.Link() = (%v, %v), want (%v, nil)", linkStatus, err, link.Linked)
	}
	linkStatus, err = link.Link(ctx, srv.url(), token, identity)
	if err != nil || linkStatus != link.AlreadyLinked {
		t.Fatalf("second link.Link() = (%v, %v), want (%v, nil)", linkStatus, err, link.AlreadyLinked)
	}

	// 201 created, then 200 duplicate.
	res, err = up.Send(ctx, identity.PlatformID, fixture.GameID, rawMatch)
	if err != nil || res != uploader.Created {
		t.Fatalf("first ingest = (%v, %v), want (%v, nil)", res, err, uploader.Created)
	}
	res, err = up.Send(ctx, identity.PlatformID, fixture.GameID, rawMatch)
	if err != nil || res != uploader.Duplicate {
		t.Fatalf("second ingest = (%v, %v), want (%v, nil)", res, err, uploader.Duplicate)
	}

	// 401 unauthorized with invalid token.
	badUp := uploader.New(srv.url(), "emt_invalid-token")
	res, err = badUp.Send(ctx, identity.PlatformID, fixture.GameID, rawMatch)
	if err != nil || res != uploader.Unauthorized {
		t.Fatalf("unauthorized ingest = (%v, %v), want (%v, nil)", res, err, uploader.Unauthorized)
	}

	// 422 invalid queue.
	var nonMayhem map[string]any
	if err := json.Unmarshal(rawMatch, &nonMayhem); err != nil {
		t.Fatalf("unmarshal fixture copy: %v", err)
	}
	nonMayhem["queueId"] = 420
	nonMayhemRaw, err := json.Marshal(nonMayhem)
	if err != nil {
		t.Fatalf("marshal non-mayhem payload: %v", err)
	}
	res, err = up.Send(ctx, identity.PlatformID, fixture.GameID, nonMayhemRaw)
	if err != nil || res != uploader.Rejected {
		t.Fatalf("invalid queue ingest = (%v, %v), want (%v, nil)", res, err, uploader.Rejected)
	}

	// 429 rate limited.
	srv.setRateLimit("5")
	res, err = up.Send(ctx, identity.PlatformID, fixture.GameID, rawMatch)
	var rateLimitErr *uploader.RateLimitError
	if res != uploader.Retry || !errors.As(err, &rateLimitErr) || rateLimitErr.RetryAfter != 5*time.Second {
		t.Fatalf("rate limited ingest = (%v, %v), want (%v, RateLimitError{5s})", res, err, uploader.Retry)
	}
}

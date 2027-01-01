package uploader

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	mayhemQueueID  = 2400
	ingestPath     = "/api/mayhem/ingest"
	requestTimeout = 15 * time.Second
)

// Result represents the outcome of uploading a match to the ingest endpoint.
type Result int

const (
	Created Result = iota
	Duplicate
	Retry
	Unauthorized
	Rejected
	NotLinked
)

// RateLimitError is returned when the ingest endpoint responds with HTTP 429.
// RetryAfter is zero when the Retry-After header is absent or invalid.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("uploader: ingest returned HTTP 429 (retry after %s)", e.RetryAfter)
	}
	return "uploader: ingest returned HTTP 429"
}

// Uploader sends ARAM Mayhem matches to the backend ingest endpoint.
type Uploader struct {
	apiBase string
	token   string
	client  http.Client
}

type ingestPayload struct {
	PlatformID string          `json:"platformId"`
	GameID     int64           `json:"gameId"`
	Match      json.RawMessage `json:"match"`
}

// New creates an Uploader targeting apiBase with the given bearer token.
func New(apiBase, token string) *Uploader {
	return &Uploader{
		apiBase: strings.TrimRight(apiBase, "/"),
		token:   token,
		client: http.Client{
			Timeout: requestTimeout,
		},
	}
}

// IsMayhem reports whether match is a JSON object with top-level "queueId" equal to 2400.
func IsMayhem(match json.RawMessage) bool {
	var header struct {
		QueueID int `json:"queueId"`
	}
	return json.Unmarshal(match, &header) == nil && header.QueueID == mayhemQueueID
}

// Send posts a match payload to POST /api/mayhem/ingest and maps the response to a Result.
func (u *Uploader) Send(ctx context.Context, platformID string, gameID int64, match json.RawMessage) (Result, error) {
	body, err := json.Marshal(ingestPayload{
		PlatformID: platformID,
		GameID:     gameID,
		Match:      match,
	})
	if err != nil {
		return Rejected, fmt.Errorf("uploader: marshal payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.apiBase+ingestPath, bytes.NewReader(body))
	if err != nil {
		return Rejected, fmt.Errorf("uploader: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+u.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := u.client.Do(req)
	if err != nil {
		return Retry, fmt.Errorf("uploader: request failed: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusCreated:
		return Created, nil
	case http.StatusOK:
		return Duplicate, nil
	case http.StatusUnauthorized:
		return Unauthorized, nil
	case http.StatusForbidden:
		return NotLinked, nil
	case http.StatusRequestEntityTooLarge:
		return Rejected, fmt.Errorf("uploader: ingest returned HTTP %d", resp.StatusCode)
	case http.StatusUnprocessableEntity:
		return Rejected, nil
	case http.StatusTooManyRequests:
		return Retry, &RateLimitError{RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
	default:
		if resp.StatusCode >= http.StatusInternalServerError {
			return Retry, fmt.Errorf("uploader: ingest returned HTTP %d", resp.StatusCode)
		}
		return Rejected, fmt.Errorf("uploader: ingest returned unexpected HTTP %d", resp.StatusCode)
	}
}

func parseRetryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(header); err == nil {
		if secs > 0 {
			return time.Duration(secs) * time.Second
		}
		return 0
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

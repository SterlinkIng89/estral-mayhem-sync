package link

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
)

const (
	linkPath       = "/api/mayhem/link"
	requestTimeout = 15 * time.Second
)

// Status represents the outcome of reporting a Riot account to the link endpoint.
type Status int

const (
	Linked Status = iota
	AlreadyLinked
	ConflictOtherUser
	Unauthorized
	Retry
)

type linkPayload struct {
	PUUID      string `json:"puuid"`
	GameName   string `json:"gameName"`
	TagLine    string `json:"tagLine"`
	PlatformID string `json:"platformId"`
}

type linkResponse struct {
	Status string `json:"status"`
}

// Link reports the given Riot account identity to POST /api/mayhem/link using the bearer token.
func Link(ctx context.Context, apiBase, token string, id lcu.Identity) (Status, error) {
	body, err := json.Marshal(linkPayload{
		PUUID:      id.PUUID,
		GameName:   id.GameName,
		TagLine:    id.TagLine,
		PlatformID: id.PlatformID,
	})
	if err != nil {
		return Retry, fmt.Errorf("link: marshal payload: %w", err)
	}

	url := strings.TrimRight(apiBase, "/") + linkPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Retry, fmt.Errorf("link: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := http.Client{Timeout: requestTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return Retry, fmt.Errorf("link: request failed: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	switch {
	case resp.StatusCode == http.StatusOK:
		var parsed linkResponse
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			return Retry, fmt.Errorf("link: decode response: %w", err)
		}
		switch parsed.Status {
		case "linked":
			return Linked, nil
		case "already_linked":
			return AlreadyLinked, nil
		default:
			return Retry, fmt.Errorf("link: unexpected status %q", parsed.Status)
		}
	case resp.StatusCode == http.StatusConflict:
		return ConflictOtherUser, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return Unauthorized, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError:
		return Retry, fmt.Errorf("link: returned HTTP %d", resp.StatusCode)
	default:
		return Retry, fmt.Errorf("link: returned unexpected HTTP %d", resp.StatusCode)
	}
}

package pairing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

const (
	pairStartPath  = "/api/mayhem/pair/start"
	pairStatusPath = "/api/mayhem/pair/status"
	requestTimeout = 15 * time.Second
)

var (
	// ErrExpired is returned when the pairing code has expired or is no longer active.
	ErrExpired = errors.New("pairing code expired")

	pollInterval = 2 * time.Second
)

type startResponse struct {
	Code         string `json:"code"`
	AuthorizeURL string `json:"authorizeUrl"`
}

type statusResponse struct {
	Status string `json:"status"`
	Token  string `json:"token"`
}

// Pair calls POST /api/mayhem/pair/start, opens authorizeUrl in the default browser,
// polls GET /api/mayhem/pair/status?code= every 2s until authorized or expired,
// and returns the token.
func Pair(ctx context.Context, apiBase string, open func(url string) error) (string, error) {
	return PairWithCode(ctx, apiBase, open, nil)
}

// PairWithCode behaves like Pair and invokes onCode with the pairing code
// before opening the authorization URL so callers can display it to the user.
func PairWithCode(ctx context.Context, apiBase string, open func(url string) error, onCode func(code string)) (string, error) {
	base := strings.TrimRight(apiBase, "/")
	client := &http.Client{Timeout: requestTimeout}

	start, err := startPairing(ctx, client, base+pairStartPath)
	if err != nil {
		return "", err
	}
	if !isAllowedURL(start.AuthorizeURL) {
		return "", errors.New("pairing: disallowed authorize URL")
	}
	if onCode != nil {
		onCode(start.Code)
	}
	if open != nil {
		if err := open(start.AuthorizeURL); err != nil {
			return "", fmt.Errorf("pairing: open browser: %w", err)
		}
	}

	statusURL := base + pairStatusPath + "?" + url.Values{"code": {start.Code}}.Encode()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
			token, done, err := pollStatus(ctx, client, statusURL)
			if err != nil {
				if isRetryablePollError(err) && ctx.Err() == nil {
					continue
				}
				return "", err
			}
			if done {
				return token, nil
			}
		}
	}
}

// OpenBrowser opens an allowed URL in the user's default browser on Windows.
func OpenBrowser(rawURL string) error {
	if !isAllowedURL(rawURL) {
		return errors.New("pairing: disallowed URL")
	}
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL).Start()
}

func startPairing(ctx context.Context, client *http.Client, endpoint string) (startResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return startResponse{}, fmt.Errorf("pairing: build start request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return startResponse{}, fmt.Errorf("pairing: start request failed: %w", err)
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return startResponse{}, fmt.Errorf("pairing: start returned HTTP %d", resp.StatusCode)
	}

	var start startResponse
	if err := json.NewDecoder(resp.Body).Decode(&start); err != nil {
		return startResponse{}, fmt.Errorf("pairing: decode start response: %w", err)
	}
	if start.Code == "" {
		return startResponse{}, errors.New("pairing: start response missing code")
	}
	if start.AuthorizeURL == "" {
		return startResponse{}, errors.New("pairing: start response missing authorizeUrl")
	}
	return start, nil
}

type retryablePollError struct {
	err error
}

func (e retryablePollError) Error() string { return e.err.Error() }
func (e retryablePollError) Unwrap() error { return e.err }

func isRetryablePollError(err error) bool {
	var target retryablePollError
	return errors.As(err, &target)
}

func pollStatus(ctx context.Context, client *http.Client, endpoint string) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", false, fmt.Errorf("pairing: build status request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		pollErr := fmt.Errorf("pairing: status request failed: %w", err)
		if ctx.Err() == nil {
			return "", false, retryablePollError{err: pollErr}
		}
		return "", false, pollErr
	}
	defer drainAndClose(resp.Body)

	if resp.StatusCode == http.StatusGone {
		return "", false, ErrExpired
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError {
		return "", false, retryablePollError{err: fmt.Errorf("pairing: status returned HTTP %d", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("pairing: status returned HTTP %d", resp.StatusCode)
	}

	var status statusResponse
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return "", false, fmt.Errorf("pairing: decode status response: %w", err)
	}

	switch status.Status {
	case "pending":
		return "", false, nil
	case "expired":
		return "", false, ErrExpired
	case "authorized":
		if status.Token == "" {
			return "", false, errors.New("pairing: authorized response missing token")
		}
		return status.Token, true, nil
	default:
		return "", false, fmt.Errorf("pairing: unexpected status %q", status.Status)
	}
}

func isAllowedURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	if strings.EqualFold(u.Scheme, "https") {
		return true
	}
	if strings.EqualFold(u.Scheme, "http") {
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return true
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return true
		}
	}
	return false
}

func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}

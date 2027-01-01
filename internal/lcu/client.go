package lcu

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrEmptyPlatformID is returned when the LCU region-locale endpoint returns an empty region.
var ErrEmptyPlatformID = errors.New("lcu: empty platform id")

const (
	loopbackHost   = "127.0.0.1"
	lcuAuthUser    = "riot"
	requestTimeout = 10 * time.Second
)

// Client is a typed HTTP client for the local League Client Update (LCU) REST API.
type Client struct {
	baseURL    string
	password   string
	httpClient *http.Client
}

// Summoner contains the current summoner's identifiers from the LCU API.
type Summoner struct {
	PUUID    string `json:"puuid"`
	GameName string `json:"gameName"`
	TagLine  string `json:"tagLine"`
}

// Identity contains the signed-in player's Riot ID and platform identifiers from the LCU API.
type Identity struct {
	PUUID      string
	GameName   string
	TagLine    string
	PlatformID string
}

type regionLocaleResponse struct {
	Region string `json:"region"`
}

// MatchSummary contains summary metadata for a match returned by the LCU match history API.
type MatchSummary struct {
	GameID     int64  `json:"gameId"`
	QueueID    int    `json:"queueId"`
	PlatformID string `json:"platformId"`
}

type matchListResponse struct {
	Games struct {
		Games []MatchSummary `json:"games"`
	} `json:"games"`
}

// NewClient constructs a loopback-only LCU HTTP client from a discovered Lockfile.
func NewClient(lf Lockfile) *Client {
	protocol := lf.Protocol
	if protocol == "" {
		protocol = defaultProtocol
	}

	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // Local LCU uses a self-signed cert; DialContext restricts connections to 127.0.0.1.
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("lcu: invalid dial address %q: %w", addr, err)
			}
			if host != loopbackHost {
				return nil, fmt.Errorf("lcu: refusing non-loopback host %q (only %s is allowed)", host, loopbackHost)
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}

	return &Client{
		baseURL:  fmt.Sprintf("%s://%s:%d", protocol, loopbackHost, lf.Port),
		password: lf.Password,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// CurrentSummoner fetches the signed-in summoner from GET /lol-summoner/v1/current-summoner.
func (c *Client) CurrentSummoner(ctx context.Context) (Summoner, error) {
	body, err := c.get(ctx, "/lol-summoner/v1/current-summoner")
	if err != nil {
		return Summoner{}, err
	}

	var summoner Summoner
	if err := json.Unmarshal(body, &summoner); err != nil {
		return Summoner{}, fmt.Errorf("lcu: decode current summoner: %w", err)
	}
	return summoner, nil
}

// PlatformID fetches the client region identifier from GET /riotclient/region-locale.
func (c *Client) PlatformID(ctx context.Context) (string, error) {
	body, err := c.get(ctx, "/riotclient/region-locale")
	if err != nil {
		return "", err
	}

	var payload regionLocaleResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("lcu: decode region locale: %w", err)
	}
	region := strings.TrimSpace(payload.Region)
	if region == "" {
		return "", ErrEmptyPlatformID
	}
	return region, nil
}

// Identity fetches the signed-in summoner and platform ID from the LCU API.
func (c *Client) Identity(ctx context.Context) (Identity, error) {
	summoner, err := c.CurrentSummoner(ctx)
	if err != nil {
		return Identity{}, err
	}
	platformID, err := c.PlatformID(ctx)
	if err != nil {
		return Identity{}, err
	}
	return Identity{
		PUUID:      summoner.PUUID,
		GameName:   summoner.GameName,
		TagLine:    summoner.TagLine,
		PlatformID: platformID,
	}, nil
}

// MatchList fetches match summaries from GET /lol-match-history/v1/products/lol/{puuid}/matches.
func (c *Client) MatchList(ctx context.Context, puuid string, begin, end int) ([]MatchSummary, error) {
	if puuid == "" {
		return nil, errors.New("lcu: puuid is required")
	}

	query := url.Values{}
	query.Set("begIndex", strconv.Itoa(begin))
	query.Set("endIndex", strconv.Itoa(end))
	path := fmt.Sprintf("/lol-match-history/v1/products/lol/%s/matches?%s", url.PathEscape(puuid), query.Encode())

	body, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}

	var payload matchListResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("lcu: decode match list: %w", err)
	}
	if payload.Games.Games == nil {
		return []MatchSummary{}, nil
	}
	return payload.Games.Games, nil
}

// Game fetches the untouched raw match JSON from GET /lol-match-history/v1/games/{gameId}.
func (c *Client) Game(ctx context.Context, gameID int64) (json.RawMessage, error) {
	path := fmt.Sprintf("/lol-match-history/v1/games/%d", gameID)
	body, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("lcu: invalid JSON response from %s", path)
	}
	return json.RawMessage(body), nil
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("lcu: build request for %s: %w", path, err)
	}
	req.SetBasicAuth(lcuAuthUser, c.password)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("lcu: request %s failed: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("lcu: read response from %s: %w", path, err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("lcu: %s returned HTTP %d", path, resp.StatusCode)
	}
	return body, nil
}

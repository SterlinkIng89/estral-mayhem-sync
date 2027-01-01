package lcu

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

const (
	gameflowPhaseEvent   = "OnJsonApiEvent_lol-gameflow_v1_gameflow-phase"
	gameflowSubscribeMsg = `[5,"` + gameflowPhaseEvent + `"]`
	wampMessageTypeEvent = 8
)

// PhaseEvent represents a gameflow phase update received from the LCU WebSocket API.
type PhaseEvent struct {
	Phase string
}

type gameflowEventPayload struct {
	Data string `json:"data"`
}

// IsGameEnd reports whether phase indicates a match has ended.
func IsGameEnd(phase string) bool {
	return phase == "EndOfGame" || phase == "PreEndOfGame"
}

// Listen connects to wss://127.0.0.1:<port>/, sends [5,"OnJsonApiEvent_lol-gameflow_v1_gameflow-phase"],
// emits a PhaseEvent per update, and returns when ctx is cancelled or the socket closes.
func Listen(ctx context.Context, lf Lockfile, out chan<- PhaseEvent) error {
	endpoint := fmt.Sprintf("wss://%s:%d/", loopbackHost, lf.Port)
	auth := base64.StdEncoding.EncodeToString([]byte(lcuAuthUser + ":" + lf.Password))

	opts := &websocket.DialOptions{
		HTTPClient: newLoopbackHTTPClient(),
		HTTPHeader: http.Header{
			"Authorization": {"Basic " + auth},
		},
	}

	conn, _, err := websocket.Dial(ctx, endpoint, opts)
	if err != nil {
		return fmt.Errorf("lcu: websocket dial %s failed: %w", endpoint, err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageText, []byte(gameflowSubscribeMsg)); err != nil {
		return fmt.Errorf("lcu: subscribe to %s failed: %w", gameflowPhaseEvent, err)
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("lcu: websocket read failed: %w", err)
		}

		phase, ok := parseGameflowPhase(data)
		if !ok {
			continue
		}

		select {
		case out <- PhaseEvent{Phase: phase}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func newLoopbackHTTPClient() *http.Client {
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

	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func parseGameflowPhase(raw []byte) (string, bool) {
	var frame []json.RawMessage
	if err := json.Unmarshal(raw, &frame); err != nil || len(frame) < 3 {
		return "", false
	}

	var msgType int
	if err := json.Unmarshal(frame[0], &msgType); err != nil || msgType != wampMessageTypeEvent {
		return "", false
	}

	var eventName string
	if err := json.Unmarshal(frame[1], &eventName); err != nil || eventName != gameflowPhaseEvent {
		return "", false
	}

	var payload gameflowEventPayload
	if err := json.Unmarshal(frame[2], &payload); err != nil || payload.Data == "" {
		return "", false
	}

	return payload.Data, true
}

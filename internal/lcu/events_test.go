package lcu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestIsGameEnd(t *testing.T) {
	tests := []struct {
		phase string
		want  bool
	}{
		{phase: "EndOfGame", want: true},
		{phase: "PreEndOfGame", want: true},
		{phase: "InProgress", want: false},
		{phase: "ChampSelect", want: false},
		{phase: "ReadyCheck", want: false},
		{phase: "Matchmaking", want: false},
		{phase: "Lobby", want: false},
		{phase: "None", want: false},
		{phase: "", want: false},
		{phase: "endofgame", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.phase, func(t *testing.T) {
			if got := IsGameEnd(tc.phase); got != tc.want {
				t.Fatalf("IsGameEnd(%q) = %v, want %v", tc.phase, got, tc.want)
			}
		})
	}
}

func TestListenEmitsPhaseEvents(t *testing.T) {
	const password = "ws-test-password"

	subCh := make(chan string, 1)
	authCh := make(chan struct {
		user string
		pass string
		ok   bool
	}, 1)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		authCh <- struct {
			user string
			pass string
			ok   bool
		}{user: user, pass: pass, ok: ok}

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()

		_, data, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		subCh <- string(data)

		frames := []string{
			``,
			`[0,"ignored"]`,
			`[8,"OnJsonApiEvent_other_event",{"data":"Lobby","eventType":"Update","uri":"/other"}]`,
			`[8,"OnJsonApiEvent_lol-gameflow_v1_gameflow-phase",{"data":"InProgress","eventType":"Update","uri":"/lol-gameflow/v1/gameflow-phase"}]`,
			`[8,"OnJsonApiEvent_lol-gameflow_v1_gameflow-phase",{"data":"PreEndOfGame","eventType":"Update","uri":"/lol-gameflow/v1/gameflow-phase"}]`,
			`[8,"OnJsonApiEvent_lol-gameflow_v1_gameflow-phase",{"data":"EndOfGame","eventType":"Update","uri":"/lol-gameflow/v1/gameflow-phase"}]`,
		}
		for _, frame := range frames {
			if err := conn.Write(r.Context(), websocket.MessageText, []byte(frame)); err != nil {
				return
			}
		}

		<-r.Context().Done()
	}))
	defer srv.Close()

	lf := lockfileFromServer(t, srv, password)
	out := make(chan PhaseEvent, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Listen(ctx, lf, out)
	}()

	wantPhases := []string{"InProgress", "PreEndOfGame", "EndOfGame"}
	for _, want := range wantPhases {
		select {
		case got := <-out:
			if got.Phase != want {
				t.Fatalf("received PhaseEvent %q, want %q", got.Phase, want)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for PhaseEvent %q", want)
		}
	}

	gotAuth := <-authCh
	if !gotAuth.ok || gotAuth.user != "riot" || gotAuth.pass != password {
		t.Fatalf("BasicAuth = (%q, %q, %v), want (%q, %q, true)", gotAuth.user, gotAuth.pass, gotAuth.ok, "riot", password)
	}

	wantSub := `[5,"OnJsonApiEvent_lol-gameflow_v1_gameflow-phase"]`
	if gotSub := <-subCh; gotSub != wantSub {
		t.Fatalf("subscribe frame = %q, want %q", gotSub, wantSub)
	}

	cancel()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Listen() returned nil after context cancellation, want error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Listen() did not return after context cancellation")
	}
}

func TestListenReturnsErrorOnConnectionClose(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_, _, _ = conn.Read(r.Context())
		_ = conn.Close(websocket.StatusNormalClosure, "client shutting down")
	}))
	defer srv.Close()

	lf := lockfileFromServer(t, srv, "pw")
	out := make(chan PhaseEvent, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err := Listen(ctx, lf, out)
	if err == nil {
		t.Fatal("Listen() expected error on connection close, got nil")
	}
}

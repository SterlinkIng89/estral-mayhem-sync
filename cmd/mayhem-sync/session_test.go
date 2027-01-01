package main

import (
	"context"
	"errors"
	"testing"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/link"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
)

func TestEvaluateLinkOutcome(t *testing.T) {
	tests := []struct {
		name       string
		status     link.Status
		err        error
		wantAction linkAction
		wantState  tray.State
		wantText   string
	}{
		{
			name:       "linked proceeds to sync",
			status:     link.Linked,
			wantAction: linkActionSync,
		},
		{
			name:       "already linked proceeds to sync",
			status:     link.AlreadyLinked,
			wantAction: linkActionSync,
		},
		{
			name:       "conflict sets error state and distinct message",
			status:     link.ConflictOtherUser,
			wantAction: linkActionConflict,
			wantState:  tray.StateError,
			wantText:   "Riot account linked to another Estral user",
		},
		{
			name:       "unauthorized triggers unpaired flow",
			status:     link.Unauthorized,
			wantAction: linkActionUnauthorized,
		},
		{
			name:       "retry sets retry error message",
			status:     link.Retry,
			err:        errors.New("temporary failure"),
			wantAction: linkActionRetry,
			wantState:  tray.StateError,
			wantText:   "Link error - retrying...",
		},
		{
			name:       "unknown status falls back to retry",
			status:     link.Status(99),
			wantAction: linkActionRetry,
			wantState:  tray.StateError,
			wantText:   "Link error - retrying...",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evaluateLinkOutcome(tc.status, tc.err)
			if got.action != tc.wantAction {
				t.Fatalf("action = %v, want %v", got.action, tc.wantAction)
			}
			if got.state != tc.wantState {
				t.Fatalf("state = %v, want %v", got.state, tc.wantState)
			}
			if got.text != tc.wantText {
				t.Fatalf("text = %q, want %q", got.text, tc.wantText)
			}
		})
	}
}

func TestRunLinkedSession(t *testing.T) {
	testID := lcu.Identity{
		PUUID:      "puuid-1",
		GameName:   "Player",
		TagLine:    "LAN",
		PlatformID: "LA1",
	}

	t.Run("starts sync after Linked", func(t *testing.T) {
		var synced bool
		var gotID lcu.Identity
		unauthorized := runLinkedSession(context.Background(), sessionDeps{
			identity: func(context.Context) (lcu.Identity, error) { return testID, nil },
			link: func(_ context.Context, id lcu.Identity) (link.Status, error) {
				gotID = id
				return link.Linked, nil
			},
			setStatus: func(tray.State, string) {},
			logf:      func(string, ...any) {},
			runSync:   func(lcu.Identity) { synced = true },
		})

		if unauthorized {
			t.Fatal("unauthorized = true, want false")
		}
		if gotID != testID {
			t.Fatalf("link identity = %+v, want %+v", gotID, testID)
		}
		if !synced {
			t.Fatal("expected sync to run after Linked")
		}
	})

	t.Run("starts sync after AlreadyLinked", func(t *testing.T) {
		var synced bool
		unauthorized := runLinkedSession(context.Background(), sessionDeps{
			identity:  func(context.Context) (lcu.Identity, error) { return testID, nil },
			link:      func(context.Context, lcu.Identity) (link.Status, error) { return link.AlreadyLinked, nil },
			setStatus: func(tray.State, string) {},
			logf:      func(string, ...any) {},
			runSync:   func(lcu.Identity) { synced = true },
		})

		if unauthorized {
			t.Fatal("unauthorized = true, want false")
		}
		if !synced {
			t.Fatal("expected sync to run after AlreadyLinked")
		}
	})

	t.Run("conflict sets error status, logs, waits reconnect, and never syncs", func(t *testing.T) {
		var synced, waited, logged bool
		var gotState tray.State
		var gotText string

		unauthorized := runLinkedSession(context.Background(), sessionDeps{
			identity: func(context.Context) (lcu.Identity, error) { return testID, nil },
			link:     func(context.Context, lcu.Identity) (link.Status, error) { return link.ConflictOtherUser, nil },
			setStatus: func(s tray.State, text string) {
				gotState = s
				gotText = text
			},
			logf:          func(string, ...any) { logged = true },
			runSync:       func(lcu.Identity) { synced = true },
			waitReconnect: func() { waited = true },
		})

		if unauthorized {
			t.Fatal("unauthorized = true, want false")
		}
		if synced {
			t.Fatal("sync must not run on conflict")
		}
		if !waited {
			t.Fatal("expected conflict to wait for client reconnect")
		}
		if !logged {
			t.Fatal("expected conflict to be logged")
		}
		if gotState != tray.StateError || gotText != "Riot account linked to another Estral user" {
			t.Fatalf("status = (%v, %q), want (%v, %q)", gotState, gotText, tray.StateError, "Riot account linked to another Estral user")
		}
	})

	t.Run("unauthorized returns true without syncing", func(t *testing.T) {
		var synced bool
		unauthorized := runLinkedSession(context.Background(), sessionDeps{
			identity:  func(context.Context) (lcu.Identity, error) { return testID, nil },
			link:      func(context.Context, lcu.Identity) (link.Status, error) { return link.Unauthorized, nil },
			setStatus: func(tray.State, string) {},
			logf:      func(string, ...any) {},
			runSync:   func(lcu.Identity) { synced = true },
		})

		if !unauthorized {
			t.Fatal("unauthorized = false, want true")
		}
		if synced {
			t.Fatal("sync must not run on unauthorized")
		}
	})

	t.Run("retry sets retry message and does not sync or wait reconnect", func(t *testing.T) {
		var synced, waited, logged bool
		var gotState tray.State
		var gotText string

		unauthorized := runLinkedSession(context.Background(), sessionDeps{
			identity: func(context.Context) (lcu.Identity, error) { return testID, nil },
			link:     func(context.Context, lcu.Identity) (link.Status, error) { return link.Retry, errors.New("boom") },
			setStatus: func(s tray.State, text string) {
				gotState = s
				gotText = text
			},
			logf:          func(string, ...any) { logged = true },
			runSync:       func(lcu.Identity) { synced = true },
			waitReconnect: func() { waited = true },
		})

		if unauthorized {
			t.Fatal("unauthorized = true, want false")
		}
		if synced {
			t.Fatal("sync must not run on retry")
		}
		if waited {
			t.Fatal("retry must not block waiting for reconnect")
		}
		if !logged {
			t.Fatal("expected retry error to be logged")
		}
		if gotState != tray.StateError || gotText != "Link error - retrying..." {
			t.Fatalf("status = (%v, %q), want (%v, %q)", gotState, gotText, tray.StateError, "Link error - retrying...")
		}
	})

	t.Run("identity error sets retry message and does not sync", func(t *testing.T) {
		var synced, logged bool
		var gotState tray.State
		var gotText string

		unauthorized := runLinkedSession(context.Background(), sessionDeps{
			identity: func(context.Context) (lcu.Identity, error) { return lcu.Identity{}, errors.New("lcu down") },
			link: func(context.Context, lcu.Identity) (link.Status, error) {
				t.Fatal("link must not be called when identity fails")
				return link.Retry, nil
			},
			setStatus: func(s tray.State, text string) {
				gotState = s
				gotText = text
			},
			logf:    func(string, ...any) { logged = true },
			runSync: func(lcu.Identity) { synced = true },
		})

		if unauthorized {
			t.Fatal("unauthorized = true, want false")
		}
		if synced {
			t.Fatal("sync must not run when identity fails")
		}
		if !logged {
			t.Fatal("expected identity error to be logged")
		}
		if gotState != tray.StateError || gotText != "Link error - retrying..." {
			t.Fatalf("status = (%v, %q), want (%v, %q)", gotState, gotText, tray.StateError, "Link error - retrying...")
		}
	})

	t.Run("canceled context stops without syncing or setting error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		var synced, statusSet bool
		unauthorized := runLinkedSession(ctx, sessionDeps{
			identity: func(context.Context) (lcu.Identity, error) { return testID, nil },
			link: func(context.Context, lcu.Identity) (link.Status, error) {
				return link.Retry, context.Canceled
			},
			setStatus: func(tray.State, string) { statusSet = true },
			logf:      func(string, ...any) {},
			runSync:   func(lcu.Identity) { synced = true },
		})

		if unauthorized || synced || statusSet {
			t.Fatalf("got unauthorized=%v synced=%v statusSet=%v, want all false", unauthorized, synced, statusSet)
		}
	})
}

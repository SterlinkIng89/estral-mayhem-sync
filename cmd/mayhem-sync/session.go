package main

import (
	"context"
	"errors"

	"github.com/SterlinkIng89/estral-mayhem-sync/internal/lcu"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/link"
	"github.com/SterlinkIng89/estral-mayhem-sync/internal/tray"
)

const (
	linkConflictText = "Riot account linked to another Estral user"
	linkRetryText    = "Link error - retrying..."
)

type linkAction int

const (
	linkActionSync linkAction = iota
	linkActionRetry
	linkActionConflict
	linkActionUnauthorized
)

type linkOutcome struct {
	action linkAction
	state  tray.State
	text   string
	logMsg string
}

func evaluateLinkOutcome(status link.Status, err error) linkOutcome {
	switch status {
	case link.Linked, link.AlreadyLinked:
		return linkOutcome{action: linkActionSync}
	case link.ConflictOtherUser:
		return linkOutcome{
			action: linkActionConflict,
			state:  tray.StateError,
			text:   linkConflictText,
			logMsg: linkConflictText,
		}
	case link.Unauthorized:
		return linkOutcome{action: linkActionUnauthorized}
	default:
		msg := "link error"
		if err != nil {
			msg = "link error: " + err.Error()
		}
		return linkOutcome{
			action: linkActionRetry,
			state:  tray.StateError,
			text:   linkRetryText,
			logMsg: msg,
		}
	}
}

type sessionDeps struct {
	identity      func(context.Context) (lcu.Identity, error)
	link          func(context.Context, lcu.Identity) (link.Status, error)
	setStatus     func(tray.State, string)
	logf          func(string, ...any)
	runSync       func(lcu.Identity)
	waitReconnect func()
}

func runLinkedSession(ctx context.Context, deps sessionDeps) (unauthorized bool) {
	id, err := deps.identity(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		deps.logf("failed to read Riot identity: %v", err)
		deps.setStatus(tray.StateError, linkRetryText)
		return false
	}

	status, err := deps.link(ctx, id)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false
	}

	outcome := evaluateLinkOutcome(status, err)
	switch outcome.action {
	case linkActionSync:
		deps.runSync(id)
		return false
	case linkActionConflict:
		deps.logf("%s", outcome.logMsg)
		deps.setStatus(outcome.state, outcome.text)
		if deps.waitReconnect != nil {
			deps.waitReconnect()
		}
		return false
	case linkActionUnauthorized:
		return true
	default:
		deps.logf("%s", outcome.logMsg)
		deps.setStatus(outcome.state, outcome.text)
		return false
	}
}

func drainEvents(ctx, connCtx context.Context, events <-chan lcu.PhaseEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-connCtx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
		}
	}
}

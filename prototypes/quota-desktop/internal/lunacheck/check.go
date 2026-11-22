// Package lunacheck verifies model access through a dedicated Codex connection.
package lunacheck

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"time"
)

const (
	model   = "gpt-6-luna"
	scope   = "chatgpt.tokens.use.direct"
	probe   = "This is a fictional connection check. Reply with READY."
	timeout = 20 * time.Second
)

var ErrUnverified = errors.New("Luna connection unverified")

// Model is a row from the selected ChatGPT account's current catalog.
type Model struct {
	Slug       string `json:"slug"`
	Visibility string `json:"visibility"`
}

// Thread is the server's acknowledgement of opening a fresh thread.
type Thread struct {
	ID, Model string
	Ephemeral bool
}

// Turn describes the server's acknowledged turn.
// Closing Notifications must return promptly and interrupt an outstanding read.
type Turn struct {
	ID            string
	Notifications io.ReadCloser
}

// Connection is bound to one authorized registration and account.
// GrantedScopes reads the local verified grant. ModelCatalog uses the current
// account-scoped provider endpoint with that grant. The dedicated Codex
// app-server uses the isolated custom provider with request and stream retries
// disabled. OpenEphemeralThread explicitly requests a new ephemeral thread.
// StartTurn submits once and delivers notifications in wire order without retry,
// including any received before the turn acknowledgement.
// Calls honor cancellation. The caller closes the process after verification.
type Connection interface {
	GrantedScopes() []string
	ModelCatalog(context.Context) ([]Model, error)
	OpenEphemeralThread(ctx context.Context, model string) (Thread, error)
	StartTurn(ctx context.Context, threadID, text string) (Turn, error)
}

// Verify checks the plan grant and current account catalog, then starts exactly
// one fictional turn. The caller owns the verified grant and must discard the
// result when that registration or account changes.
func Verify(ctx context.Context, conn Connection) error {
	if ctx.Err() != nil || conn == nil || !slices.Contains(conn.GrantedScopes(), scope) {
		return ErrUnverified
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	catalog, err := conn.ModelCatalog(ctx)
	if err != nil || ctx.Err() != nil || !slices.Contains(catalog, Model{Slug: model, Visibility: "list"}) {
		return ErrUnverified
	}
	thread, err := conn.OpenEphemeralThread(ctx, model)
	if err != nil || ctx.Err() != nil || !thread.Ephemeral || thread.Model != model || thread.ID == "" {
		return ErrUnverified
	}
	turn, err := conn.StartTurn(ctx, thread.ID, probe)
	if turn.Notifications != nil {
		closeStream := sync.OnceFunc(func() { _ = turn.Notifications.Close() })
		stopClose := context.AfterFunc(ctx, closeStream)
		defer func() {
			stopClose()
			closeStream()
		}()
	}
	if err != nil || turn.Notifications == nil || turn.ID == "" {
		return ErrUnverified
	}
	if waitForCompletedTurn(ctx, turn.Notifications, thread.ID, turn.ID) != nil || ctx.Err() != nil {
		return ErrUnverified
	}
	return nil
}

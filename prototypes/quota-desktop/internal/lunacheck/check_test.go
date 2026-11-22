package lunacheck

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

const completedProbe = `{"method":"turn/completed","params":{"threadId":"thread-a","turn":{"id":"turn-a","status":"completed","error":null}}}` + "\n"

type probeConnection struct {
	trace   []string
	scopes  []string
	catalog []Model
	open    func(context.Context, string) (Thread, error)
	start   func(context.Context, string, string) (Turn, error)
}

func (c *probeConnection) GrantedScopes() []string {
	c.trace = append(c.trace, "grant")
	return c.scopes
}

func (c *probeConnection) ModelCatalog(context.Context) ([]Model, error) {
	c.trace = append(c.trace, "catalog")
	return c.catalog, nil
}

func (c *probeConnection) OpenEphemeralThread(ctx context.Context, model string) (Thread, error) {
	c.trace = append(c.trace, "thread")
	return c.open(ctx, model)
}

func (c *probeConnection) StartTurn(ctx context.Context, threadID, text string) (Turn, error) {
	c.trace = append(c.trace, "turn")
	return c.start(ctx, threadID, text)
}

type witnessedStream struct {
	io.Reader
	closed int
}

func (s *witnessedStream) Close() error { s.closed++; return nil }

func TestVerifyConnection(t *testing.T) {
	for _, tc := range []struct {
		name, granted, visibility, resolved string
		persistent, wantOK                  bool
		wantTrace                           []string
	}{
		{name: "matching plan and completed turn", granted: scope, visibility: "list", resolved: model, wantOK: true, wantTrace: []string{"grant", "catalog", "thread", "turn"}},
		{name: "different scope", granted: scope + ".other", visibility: "list", resolved: model, wantTrace: []string{"grant"}},
		{name: "hidden model", granted: scope, visibility: "hide", resolved: model, wantTrace: []string{"grant", "catalog"}},
		{name: "another resolved model", granted: scope, visibility: "list", resolved: "another-model", wantTrace: []string{"grant", "catalog", "thread"}},
		{name: "persistent thread", granted: scope, visibility: "list", resolved: model, persistent: true, wantTrace: []string{"grant", "catalog", "thread"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := &witnessedStream{Reader: strings.NewReader(completedProbe)}
			conn := probeConnection{
				scopes:  []string{tc.granted},
				catalog: []Model{{Slug: model, Visibility: tc.visibility}},
				open: func(_ context.Context, slug string) (Thread, error) {
					if slug != "gpt-6-luna" {
						t.Fatalf("probe opened unexpected model: %q", slug)
					}
					return Thread{ID: "thread-a", Model: tc.resolved, Ephemeral: !tc.persistent}, nil
				},
				start: func(_ context.Context, threadID, text string) (Turn, error) {
					if threadID != "thread-a" || text != "This is a fictional connection check. Reply with READY." {
						t.Fatalf("probe used unexpected thread or input: %q %q", threadID, text)
					}
					return Turn{ID: "turn-a", Notifications: stream}, nil
				},
			}
			err := Verify(t.Context(), &conn)
			if tc.wantOK && err != nil || !tc.wantOK && !errors.Is(err, ErrUnverified) {
				t.Fatalf("verification error = %v, accepted want %t", err, tc.wantOK)
			}
			if !slices.Equal(conn.trace, tc.wantTrace) || (stream.closed == 1) != tc.wantOK || stream.closed > 1 {
				t.Fatalf("probe calls = %v (want %v), stream closes = %d", conn.trace, tc.wantTrace, stream.closed)
			}
		})
	}
}

func TestVerifyCancellationClosesTurnStream(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	conn := probeConnection{
		scopes:  []string{scope},
		catalog: []Model{{Slug: model, Visibility: "list"}},
		open: func(context.Context, string) (Thread, error) {
			return Thread{ID: "thread-a", Model: model, Ephemeral: true}, nil
		},
		start: func(context.Context, string, string) (Turn, error) {
			close(started)
			return Turn{ID: "turn-a", Notifications: reader}, nil
		},
	}
	result := make(chan error, 1)
	go func() { result <- Verify(ctx, &conn) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not start")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, ErrUnverified) {
			t.Fatalf("cancelled probe returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("probe waited for notifications after cancellation")
	}
}

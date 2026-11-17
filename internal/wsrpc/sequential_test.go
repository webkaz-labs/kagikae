package wsrpc

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSequentialBoundsWholeIncomingStream(t *testing.T) {
	for _, tc := range []struct {
		name          string
		maxMsg, total int
		frames        [][]byte
	}{
		{"message", 64, 1024, [][]byte{text(`{"method":"notice","params":"` + strings.Repeat("x", 80) + `"}`)}},
		{"cumulative", 128, 200, [][]byte{text(`{"method":"notice","params":"` + strings.Repeat("x", 60) + `"}`), text(`{"method":"notice","params":"` + strings.Repeat("x", 60) + `"}`), text(`{"method":"notice","params":"` + strings.Repeat("x", 60) + `"}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, done := startServer(t, func(s *srv) error {
				if err := s.Upgrade(); err != nil {
					return err
				}
				if _, err := s.ReadFrame(); err != nil {
					return err
				}
				_ = s.Send(tc.frames...)
				return nil
			})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := Sequential(ctx, (&net.Dialer{}).DialContext, socket, tc.maxMsg, tc.total, func(e *Exchange) error { _, err := e.Call([][]byte{testReqs[0]}, 1); return err })
			if !errors.Is(err, ErrMessageTooLarge) {
				t.Fatalf("got %v", err)
			}
			serverErr(t, done)
		})
	}
}

func TestSequentialCancellationUnblocksSilentPeer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket, done := startServer(t, func(s *srv) error {
		if err := s.Upgrade(); err != nil {
			return err
		}
		if _, err := s.ReadFrame(); err != nil {
			return err
		}
		cancel()
		_, _ = s.ReadFrame()
		return nil
	})
	start := time.Now()
	err := Sequential(ctx, (&net.Dialer{}).DialContext, socket, 1024, 2048, func(e *Exchange) error { _, err := e.Call([][]byte{testReqs[0]}, 1); return err })
	if !errors.Is(err, context.Canceled) || time.Since(start) > time.Second {
		t.Fatalf("cancel: %v", err)
	}
	serverErr(t, done)
}

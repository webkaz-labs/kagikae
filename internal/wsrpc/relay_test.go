package wsrpc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

func TestRelayForwardsAndDisconnects(t *testing.T) {
	for _, peerCloses := range []bool{false, true} {
		t.Run(fmt.Sprintf("upstream-closes=%t", peerCloses), func(t *testing.T) {
			socket, server := wsrpctest.Serve(t, func(p *wsrpctest.Peer) error {
				if err := p.Upgrade(); err != nil {
					return err
				}
				got, err := p.ReadFrame()
				if err != nil || string(got.Payload) != "rewritten" {
					return fmt.Errorf("upstream message = %q, error = %v", got.Payload, err)
				}
				if _, err := p.Conn.Write(wsrpctest.RawFrame(true, wsrpctest.OpText, []byte("suppressed"))); err != nil {
					return err
				}
				if _, err := p.Conn.Write(wsrpctest.RawFrame(true, wsrpctest.OpText, []byte("echo"))); err != nil {
					return err
				}
				if !peerCloses {
					if _, err := p.ReadFrame(); err == nil {
						return errors.New("upstream remained open after client disconnect")
					}
				}
				return nil
			})

			local, relay := net.Pipe()
			defer local.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			complete := make(chan error, 1)
			go func() {
				complete <- Relay(ctx, relay, socket, 1024, func(msg []byte) ([]byte, []byte, error) {
					switch string(msg) {
					case "forbidden":
						return nil, []byte("denied"), nil
					case "original":
						return []byte("rewritten"), nil, nil
					default:
						return nil, nil, errors.New("unexpected downstream message")
					}
				}, func(msg []byte) (bool, error) { return string(msg) != "suppressed", nil })
			}()
			c := &client{conn: local, br: bufio.NewReader(local)}
			deadline, _ := ctx.Deadline()
			_ = local.SetDeadline(deadline)
			if err := c.handshake(); err != nil {
				t.Fatal(err)
			}
			for _, pair := range [][2]string{{"forbidden", "denied"}, {"original", "echo"}} {
				if err := c.writeFrame(opText, []byte(pair[0])); err != nil {
					t.Fatal(err)
				}
				got, err := c.readMessage(1024)
				if err != nil || string(got) != pair[1] {
					t.Fatalf("response to %s = %q, error = %v", pair[0], got, err)
				}
			}
			if !peerCloses {
				_ = local.Close()
			}
			select {
			case err := <-complete:
				if !errors.Is(err, ErrClosed) || errors.Is(err, ErrClientClosed) == peerCloses {
					t.Fatalf("relay shutdown = %v", err)
				}
			case <-ctx.Done():
				t.Fatal("relay did not terminate")
			}
			if err := <-server; err != nil {
				t.Fatal(err)
			}
		})
	}
}

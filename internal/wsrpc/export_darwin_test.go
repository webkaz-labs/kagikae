package wsrpc

import (
	"bufio"
	"math"
	"net"
	"testing"
	"time"
)

// An external test drives both sides of a local connection. Keep the frame
// operations out of the application API.
type FixturePeer struct{ *client }

func OpenFixturePeer(t *testing.T, conn net.Conn, server bool) FixturePeer {
	t.Helper()
	t.Cleanup(func() { _ = conn.Close() })
	c := &client{conn: conn, lim: &limitReader{r: conn, n: handshakeLimit}, serverSide: server}
	c.br = bufio.NewReader(c.lim)
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	upgrade := c.handshake
	if server {
		upgrade = c.accept
	}
	if err := upgrade(); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Time{})
	c.lim.n = math.MaxInt64
	c.writeTimeout = 10 * time.Second
	return FixturePeer{c}
}

func (p FixturePeer) Receive() ([]byte, error) { return p.readMessage(8 << 20) }
func (p FixturePeer) Send(data []byte) error   { return p.writeFrame(opText, data) }

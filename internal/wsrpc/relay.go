package wsrpc

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"time"
)

// Relay serves one local WebSocket connection backed by the named Unix socket.
// edit returns either an upstream request or a response for the local client.
func Relay(ctx context.Context, downstream net.Conn, upstreamSocket string, maxMessage int, edit func([]byte) (request, response []byte, err error), observe func([]byte) (bool, error)) error {
	defer downstream.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	upstream, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", upstreamSocket)
	if err != nil {
		return err
	}
	defer upstream.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = downstream.Close()
		_ = upstream.Close()
	})
	defer stop()

	local := &client{conn: downstream, lim: &limitReader{r: downstream, n: handshakeLimit}, serverSide: true}
	engine := &client{conn: upstream, lim: &limitReader{r: upstream, n: handshakeLimit}}
	for _, peer := range []*client{local, engine} {
		peer.br = bufio.NewReader(peer.lim)
		_ = peer.conn.SetDeadline(time.Now().Add(5 * time.Second))
	}
	if err := engine.handshake(); err != nil {
		return err
	}
	if err := local.accept(); err != nil {
		return err
	}
	for _, peer := range []*client{local, engine} {
		peer.lim.n = math.MaxInt64
		_ = peer.conn.SetDeadline(time.Time{})
		peer.writeTimeout = 10 * time.Second
	}

	result := make(chan error, 2)
	go func() {
		for {
			message, err := engine.readMessage(maxMessage)
			var forward bool
			if err == nil {
				forward, err = observe(message)
			}
			if err == nil && forward {
				err = local.writeFrame(opText, message)
			}
			if err != nil {
				result <- err
				return
			}
		}
	}()
	go func() {
		for {
			message, err := local.readMessage(maxMessage)
			if errors.Is(err, ErrClosed) {
				err = errors.Join(ErrClientClosed, err)
			}
			if err == nil {
				var request, response []byte
				request, response, err = edit(message)
				if err == nil && request != nil {
					err = engine.writeFrame(opText, request)
				}
				if err == nil && response != nil {
					err = local.writeFrame(opText, response)
				}
			}
			if err != nil {
				result <- err
				return
			}
		}
	}()
	err = <-result
	cancel()
	<-result
	return err
}

func (c *client) accept() error {
	req, err := http.ReadRequest(c.br)
	if err != nil {
		return ErrHandshake
	}
	key := req.Header.Get("Sec-WebSocket-Key")
	decoded, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(decoded) != 16 || req.Method != http.MethodGet ||
		(req.URL.Path != "/" && req.URL.Path != "/rpc") || req.URL.RawQuery != "" ||
		req.ContentLength != 0 || len(req.TransferEncoding) != 0 ||
		!strings.EqualFold(req.Header.Get("Upgrade"), "websocket") ||
		!headerHasToken(req.Header, "Connection", "Upgrade") ||
		req.Header.Get("Sec-WebSocket-Version") != "13" {
		return ErrHandshake
	}
	_, err = io.WriteString(c.conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"+
		"Connection: Upgrade\r\nSec-WebSocket-Accept: "+acceptKey(key)+"\r\n\r\n")
	return err
}

//go:build !darwin

package runner

import (
	"context"
	"net"
)

func ConfirmOwnedTCPPeer(context.Context, int, net.Conn) bool { return false }

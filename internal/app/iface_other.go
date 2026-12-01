//go:build !windows

package app

import (
	"context"
	"net"
)

func physicalInterface([]net.IP) string { return "" }

func directDialer() func(ctx context.Context, network, addr string) (net.Conn, error) { return nil }

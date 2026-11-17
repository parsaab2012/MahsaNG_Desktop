package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"mahsang/internal/hysteria"
)

// StartTunnelHysteria2 runs the official Hysteria 2 client for a hysteria2://
// or hy2:// share link and returns a Tunnel whose SOCKS5 listener is
// 127.0.0.1:socksPort. Close stops the client process.
//
// Unlike the Xray tunnel there is no HTTP inbound, so HTTPPort is 0. The
// client is a separate process that can die on its own; watch Tunnel.Done.
func StartTunnelHysteria2(ctx context.Context, link string, socksPort int) (*Tunnel, error) {
	opts, err := hysteria.ParseURI(link)
	if err != nil {
		return nil, err
	}
	r, err := hysteria.Start(ctx, hysteria.RunnerConfig{
		Options:   opts,
		SocksPort: socksPort,
		Log:       stdLogWriter{},
	})
	if err != nil {
		if errors.Is(err, hysteria.ErrBinaryNotFound) {
			return nil, fmt.Errorf("hysteria client not found: put the hysteria executable next to the program or in PATH: %w", err)
		}
		return nil, fmt.Errorf("start hysteria2: %w", err)
	}
	return &Tunnel{closer: r, SocksPort: socksPort}, nil
}

// Done returns a channel that is closed when the process behind the tunnel
// exits. For tunnels that run in-process (Xray) it returns nil, and receiving
// from a nil channel blocks forever, so callers can select on it either way.
// A closed channel after a deliberate Close is expected; compare against your
// own "I asked for the stop" state before treating it as a failure.
func (t *Tunnel) Done() <-chan struct{} {
	if t == nil {
		return nil
	}
	if d, ok := t.closer.(interface{ Done() <-chan struct{} }); ok {
		return d.Done()
	}
	return nil
}

// stdLogWriter sends each line of child-process output to the standard
// logger, which the application points at its log file.
type stdLogWriter struct{}

func (stdLogWriter) Write(p []byte) (int, error) {
	log.Print(strings.TrimRight(string(p), "\r\n"))
	return len(p), nil
}

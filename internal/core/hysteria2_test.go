package core

import (
	"context"
	"errors"
	"testing"

	"mahsang/internal/hysteria"
)

type hy2TestCloser struct{}

func (hy2TestCloser) Close() error { return nil }

type hy2TestDoneCloser struct{ ch chan struct{} }

func (hy2TestDoneCloser) Close() error { return nil }

func (d hy2TestDoneCloser) Done() <-chan struct{} { return d.ch }

func TestTunnel_Done_FollowsCloser(t *testing.T) {
	var nilTunnel *Tunnel
	if nilTunnel.Done() != nil {
		t.Error("nil Tunnel: Done() should be nil")
	}
	if (&Tunnel{}).Done() != nil {
		t.Error("Tunnel without closer: Done() should be nil")
	}
	if (&Tunnel{closer: hy2TestCloser{}}).Done() != nil {
		t.Error("closer without Done: Done() should be nil")
	}

	ch := make(chan struct{})
	tun := &Tunnel{closer: hy2TestDoneCloser{ch: ch}}
	if tun.Done() != ch {
		t.Fatal("Done() does not return the closer's channel")
	}
	select {
	case <-tun.Done():
		t.Fatal("Done() is closed too early")
	default:
	}
	close(ch)
	select {
	case <-tun.Done():
	default:
		t.Error("Done() is not closed after the closer's channel closed")
	}
}

func TestStartTunnelHysteria2_BadLink(t *testing.T) {
	if _, err := StartTunnelHysteria2(context.Background(), "vless://x@example.com:443", 10809); err == nil {
		t.Error("non-hysteria link: want error")
	}
	if _, err := StartTunnelHysteria2(context.Background(), "hy2://k@example.com:99999/", 10809); err == nil {
		t.Error("invalid port: want error")
	}
}

func TestStartTunnelHysteria2_BinaryMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no hysteria executable anywhere in PATH
	_, err := StartTunnelHysteria2(context.Background(), "hy2://secret@example.com:443/", 10809)
	if !errors.Is(err, hysteria.ErrBinaryNotFound) {
		t.Fatalf("error = %v, want hysteria.ErrBinaryNotFound", err)
	}
}

package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"mahsang/internal/hysteria"
	"mahsang/internal/model"
)

// hy2FakeSocks5 serves a no-auth SOCKS5 CONNECT proxy. It stands in for the
// local listener of the real Hysteria client.
func hy2FakeSocks5(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go hy2FakeSocks5Conn(c)
	}
}

func hy2FakeSocks5Conn(c net.Conn) {
	defer c.Close()
	buf := make([]byte, 300)

	if _, err := io.ReadFull(c, buf[:2]); err != nil || buf[0] != 5 {
		return
	}
	if _, err := io.ReadFull(c, buf[:int(buf[1])]); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}

	if _, err := io.ReadFull(c, buf[:4]); err != nil || buf[1] != 1 {
		return
	}
	var host string
	switch buf[3] {
	case 1:
		if _, err := io.ReadFull(c, buf[:4]); err != nil {
			return
		}
		host = net.IP(buf[:4]).String()
	case 3:
		if _, err := io.ReadFull(c, buf[:1]); err != nil {
			return
		}
		n := int(buf[0])
		if _, err := io.ReadFull(c, buf[:n]); err != nil {
			return
		}
		host = string(buf[:n])
	case 4:
		if _, err := io.ReadFull(c, buf[:16]); err != nil {
			return
		}
		host = net.IP(buf[:16]).String()
	default:
		return
	}
	if _, err := io.ReadFull(c, buf[:2]); err != nil {
		return
	}
	port := int(buf[0])<<8 | int(buf[1])

	up, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	go func() { _, _ = io.Copy(up, c) }()
	_, _ = io.Copy(c, up)
}

// hy2ProbeEnv points the probe at a local HTTP server that answers with body,
// and swaps the real client for an in-process SOCKS5 proxy. The returned
// pointer receives the options the probe started the client with.
func hy2ProbeEnv(t *testing.T, body string) *hysteria.Options {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	oldURL, oldStart := measureURL, startHy2
	t.Cleanup(func() { measureURL, startHy2 = oldURL, oldStart })
	measureURL = srv.URL + "/"

	got := &hysteria.Options{}
	startHy2 = func(ctx context.Context, opts hysteria.Options, port int, ready time.Duration) (io.Closer, error) {
		*got = opts
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return nil, err
		}
		go hy2FakeSocks5(ln)
		return ln, nil
	}
	return got
}

func TestProbeHysteria2_OK(t *testing.T) {
	got := hy2ProbeEnv(t, strings.Repeat("youtube ", 10000))
	res := ProbeHysteria2(context.Background(), "hy2://secret@example.com:443/", 5*time.Second)
	if res.Verdict != model.VerdictOK || res.PingMs < 0 {
		t.Fatalf("result = %+v, want OK with a ping", res)
	}
	if got.Host != "example.com" || got.Auth != "secret" {
		t.Errorf("client was started with %+v", *got)
	}
}

func TestProbeHysteria2_BlockPage(t *testing.T) {
	hy2ProbeEnv(t, "access denied")
	res := ProbeHysteria2(context.Background(), "hy2://secret@example.com:443/", 5*time.Second)
	if res.Verdict != model.VerdictBlockPage || res.PingMs != model.PingFailed {
		t.Errorf("result = %+v, want a block page failure", res)
	}
}

func TestProbeHysteria2_StartFailures(t *testing.T) {
	oldStart := startHy2
	defer func() { startHy2 = oldStart }()

	tests := []struct {
		name string
		err  error
		want model.Verdict
	}{
		{
			"unreachable server",
			fmt.Errorf("%w (exit status 1): FATAL failed to initialize client {\"error\": \"connect error: timeout: no recent network activity\"}", hysteria.ErrExitedEarly),
			model.VerdictTimeout,
		},
		{"ready timeout", hysteria.ErrStartTimeout, model.VerdictTimeout},
		{
			"bad password",
			fmt.Errorf("%w (exit status 1): FATAL failed to initialize client {\"error\": \"authentication error, HTTP status code: 404\"}", hysteria.ErrExitedEarly),
			model.VerdictProxyError,
		},
		{
			"bad certificate",
			fmt.Errorf("%w (exit status 1): x509: certificate signed by unknown authority", hysteria.ErrExitedEarly),
			model.VerdictProxyError,
		},
		{"missing executable", hysteria.ErrBinaryNotFound, model.VerdictProxyError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			startHy2 = func(context.Context, hysteria.Options, int, time.Duration) (io.Closer, error) {
				return nil, tt.err
			}
			res := ProbeHysteria2(context.Background(), "hy2://k@example.com:443/", time.Second)
			if res.Verdict != tt.want || res.PingMs != model.PingFailed {
				t.Errorf("result = %+v, want verdict %v", res, tt.want)
			}
			if res.Detail == "" {
				t.Error("Detail is empty")
			}
		})
	}
}

func TestProbeHysteria2_BadLink(t *testing.T) {
	oldStart := startHy2
	defer func() { startHy2 = oldStart }()
	called := false
	startHy2 = func(context.Context, hysteria.Options, int, time.Duration) (io.Closer, error) {
		called = true
		return nil, nil
	}
	res := ProbeHysteria2(context.Background(), "vless://x@example.com:443", time.Second)
	if res.Verdict != model.VerdictProxyError || called {
		t.Errorf("result = %+v, client started = %v", res, called)
	}
}

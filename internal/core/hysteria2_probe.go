package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mahsang/internal/hysteria"
	"mahsang/internal/model"
)

// startHy2 launches the Hysteria client for one probe. A variable so tests can
// replace the real process with an in-process fake.
var startHy2 = func(ctx context.Context, opts hysteria.Options, port int, ready time.Duration) (io.Closer, error) {
	return hysteria.Start(ctx, hysteria.RunnerConfig{
		Options:      opts,
		SocksPort:    port,
		ReadyTimeout: ready,
	})
}

// ProbeHysteria2 is ProbeDelay for a hysteria2:// link. It starts the official
// client on a free loopback port, sends the same YouTube probe through its
// SOCKS5 listener and stops the client again. Failures to start are classified
// from the client's own error text: an unreachable or UDP-blocked server is a
// timeout, while a bad password, a bad certificate or a missing executable is
// a problem with the config or installation (VerdictProxyError).
func ProbeHysteria2(ctx context.Context, link string, timeout time.Duration) model.ProbeResult {
	opts, err := hysteria.ParseURI(link)
	if err != nil {
		return hy2Failure(model.VerdictProxyError, err)
	}
	port, err := freeLoopbackPort()
	if err != nil {
		return hy2Failure(model.VerdictProxyError, err)
	}
	proc, err := startHy2(ctx, opts, port, timeout)
	if err != nil {
		return hy2Failure(classifyHy2StartErr(err), err)
	}
	defer proc.Close()

	proxyURL := &url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyURL(proxyURL)},
		Timeout:   timeout,
	}

	ms, verdict, detail := sampleDelay(ctx, client, true)
	if verdict != model.VerdictOK {
		return model.ProbeResult{Verdict: verdict, PingMs: model.PingFailed, Detail: detail}
	}
	samples := []int64{ms}
	for i := 1; i < latencySamples && ctx.Err() == nil; i++ {
		if m, v, _ := sampleDelay(ctx, client, false); v == model.VerdictOK {
			samples = append(samples, m)
		}
	}
	return model.ProbeResult{Verdict: model.VerdictOK, PingMs: medianMs(samples)}
}

func hy2Failure(v model.Verdict, err error) model.ProbeResult {
	return model.ProbeResult{Verdict: v, PingMs: model.PingFailed, Detail: err.Error()}
}

func classifyHy2StartErr(err error) model.Verdict {
	if errors.Is(err, hysteria.ErrBinaryNotFound) || errors.Is(err, hysteria.ErrPortInUse) {
		return model.VerdictProxyError
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "authentication") || strings.Contains(msg, "certificate") || strings.Contains(msg, "x509") {
		return model.VerdictProxyError
	}
	return model.VerdictTimeout
}

func freeLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

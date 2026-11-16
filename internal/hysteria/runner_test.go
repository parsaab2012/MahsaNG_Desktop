package hysteria

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The tests below start this very test binary as a fake "hysteria" process.
// When fakeEnv is set, TestMain behaves like the real client instead of
// running tests, so no real executable or server is needed.
const fakeEnv = "MAHSANG_FAKE_HYSTERIA"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		runFakeHysteria(mode)
		return
	}
	os.Exit(m.Run())
}

// runFakeHysteria never returns. Modes:
//
//	ok    listen immediately and stay alive
//	late  listen after 400 ms
//	hang  never listen
//	fail  exit with an error like an unreachable server
//	dies  listen, then exit with an error after 1.5 s
func runFakeHysteria(mode string) {
	args := os.Args[1:]
	if len(args) != 3 || args[0] != "client" || args[1] != "-c" {
		fmt.Fprintln(os.Stderr, "FATAL unexpected arguments:", strings.Join(args, " "))
		os.Exit(2)
	}
	raw, err := os.ReadFile(args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "FATAL cannot read config:", err)
		os.Exit(3)
	}
	var cfg struct {
		SOCKS5 struct {
			Listen string `json:"listen"`
		} `json:"socks5"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg.SOCKS5.Listen == "" {
		fmt.Fprintln(os.Stderr, "FATAL invalid config")
		os.Exit(3)
	}
	fmt.Fprintln(os.Stderr, "INFO client mode")

	switch mode {
	case "fail":
		fmt.Fprintln(os.Stderr, "FATAL failed to initialize client")
		os.Exit(1)
	case "hang":
		time.Sleep(time.Hour)
		os.Exit(0)
	case "late":
		time.Sleep(400 * time.Millisecond)
	}

	ln, err := net.Listen("tcp", cfg.SOCKS5.Listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "FATAL cannot listen:", err)
		os.Exit(4)
	}
	fmt.Fprintln(os.Stderr, "INFO SOCKS5 server listening")
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	if mode == "dies" {
		time.Sleep(1500 * time.Millisecond)
		fmt.Fprintln(os.Stderr, "ERROR connection lost")
		os.Exit(1)
	}
	time.Sleep(time.Hour)
	os.Exit(0)
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func testOptions() Options {
	return Options{Host: "example.com", PortSpec: "443", Auth: "secret"}
}

// fakeConfig prepares a RunnerConfig that runs the fake process in the given
// mode. t.Setenv makes the child inherit the mode.
func fakeConfig(t *testing.T, mode string) (RunnerConfig, string, *bytes.Buffer) {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var log bytes.Buffer
	return RunnerConfig{
		Binary:       exe,
		Options:      testOptions(),
		SocksPort:    freePort(t),
		DataDir:      dir,
		Log:          &log,
		ReadyTimeout: 10 * time.Second,
	}, dir, &log
}

// leftoverConfigs counts temporary config files still present in dir.
func leftoverConfigs(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "hy2-") && strings.HasSuffix(e.Name(), ".json") {
			n++
		}
	}
	return n
}

func TestRunner_Ready(t *testing.T) {
	cfg, dir, log := fakeConfig(t, "ok")
	r, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer r.Close()

	if r.SocksPort() != cfg.SocksPort || r.Addr() != LoopbackAddr(cfg.SocksPort) {
		t.Errorf("Addr/SocksPort = %q/%d", r.Addr(), r.SocksPort())
	}
	conn, err := net.DialTimeout("tcp", r.Addr(), time.Second)
	if err != nil {
		t.Fatalf("SOCKS port not reachable: %v", err)
	}
	_ = conn.Close()

	if n := leftoverConfigs(t, dir); n != 0 {
		t.Errorf("%d config file(s) still on disk after the client became ready", n)
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-r.Done():
	default:
		t.Error("Done is not closed after Close")
	}
	if err := r.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if !strings.Contains(log.String(), "[hysteria2] INFO client mode") {
		t.Errorf("process output was not forwarded to Log: %q", log.String())
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", r.Addr(), 200*time.Millisecond)
		if err != nil {
			break
		}
		_ = c.Close()
		if time.Now().After(deadline) {
			t.Error("port still open after Close")
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunner_ExitsEarly(t *testing.T) {
	cfg, dir, _ := fakeConfig(t, "fail")
	start := time.Now()
	r, err := Start(context.Background(), cfg)
	if err == nil {
		_ = r.Close()
		t.Fatal("Start succeeded, want error")
	}
	if !errors.Is(err, ErrExitedEarly) {
		t.Errorf("error = %v, want ErrExitedEarly", err)
	}
	if !strings.Contains(err.Error(), "failed to initialize client") {
		t.Errorf("error does not carry the process output: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("Start took %s, an early exit should be detected quickly", time.Since(start))
	}
	if n := leftoverConfigs(t, dir); n != 0 {
		t.Errorf("%d config file(s) left behind after failure", n)
	}
}

func TestRunner_Timeout(t *testing.T) {
	cfg, dir, _ := fakeConfig(t, "hang")
	cfg.ReadyTimeout = 600 * time.Millisecond
	r, err := Start(context.Background(), cfg)
	if err == nil {
		_ = r.Close()
		t.Fatal("Start succeeded, want error")
	}
	if !errors.Is(err, ErrStartTimeout) {
		t.Errorf("error = %v, want ErrStartTimeout", err)
	}
	if n := leftoverConfigs(t, dir); n != 0 {
		t.Errorf("%d config file(s) left behind after timeout", n)
	}
}

func TestRunner_LateListener(t *testing.T) {
	cfg, _, _ := fakeConfig(t, "late")
	start := time.Now()
	r, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer r.Close()
	if time.Since(start) < 300*time.Millisecond {
		t.Errorf("Start returned after %s, before the listener existed", time.Since(start))
	}
}

func TestRunner_ContextCancel(t *testing.T) {
	cfg, dir, _ := fakeConfig(t, "hang")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(200*time.Millisecond, cancel)

	r, err := Start(ctx, cfg)
	if err == nil {
		_ = r.Close()
		t.Fatal("Start succeeded, want error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if n := leftoverConfigs(t, dir); n != 0 {
		t.Errorf("%d config file(s) left behind after cancel", n)
	}
}

func TestRunner_PortInUse(t *testing.T) {
	cfg, _, _ := fakeConfig(t, "ok")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg.SocksPort = ln.Addr().(*net.TCPAddr).Port

	r, err := Start(context.Background(), cfg)
	if err == nil {
		_ = r.Close()
		t.Fatal("Start succeeded, want error")
	}
	if !errors.Is(err, ErrPortInUse) {
		t.Errorf("error = %v, want ErrPortInUse", err)
	}
}

func TestRunner_UnexpectedDeath(t *testing.T) {
	cfg, _, log := fakeConfig(t, "dies")
	r, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer r.Close()

	if r.Err() != nil {
		t.Errorf("Err() = %v before the process exited, want nil", r.Err())
	}
	select {
	case <-r.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done was not closed after the process died")
	}
	if r.Err() == nil {
		t.Error("Err() is nil after the process exited with an error")
	}
	if err := r.Close(); err != nil {
		t.Errorf("Close after death: %v", err)
	}
	if !strings.Contains(log.String(), "ERROR connection lost") {
		t.Errorf("last output line was not forwarded: %q", log.String())
	}
	if !strings.Contains(r.Tail(), "connection lost") {
		t.Errorf("Tail() = %q", r.Tail())
	}
}

func TestRunner_BadInput(t *testing.T) {
	cfg, _, _ := fakeConfig(t, "ok")

	bad := cfg
	bad.SocksPort = 0
	if _, err := Start(context.Background(), bad); err == nil {
		t.Error("SocksPort 0: want error")
	}

	bad = cfg
	bad.SocksPort = 70000
	if _, err := Start(context.Background(), bad); err == nil {
		t.Error("SocksPort 70000: want error")
	}

	bad = cfg
	bad.Options = Options{}
	if _, err := Start(context.Background(), bad); err == nil {
		t.Error("empty Options: want error")
	}

	bad = cfg
	bad.Binary = filepath.Join(t.TempDir(), "missing")
	if _, err := Start(context.Background(), bad); !errors.Is(err, ErrBinaryNotFound) {
		t.Errorf("missing binary: error = %v, want ErrBinaryNotFound", err)
	}
}

func TestRunner_CloseNil(t *testing.T) {
	var r *Runner
	if err := r.Close(); err != nil {
		t.Errorf("nil Close = %v", err)
	}
}

func TestFindBinary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := FindBinary(); !errors.Is(err, ErrBinaryNotFound) {
		t.Fatalf("empty PATH: error = %v, want ErrBinaryNotFound", err)
	}

	name := "hysteria"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := FindBinary()
	if err != nil {
		t.Fatalf("FindBinary: %v", err)
	}
	want, _ := os.Stat(p)
	have, err := os.Stat(got)
	if err != nil || !os.SameFile(want, have) {
		t.Errorf("FindBinary = %q, want %q", got, p)
	}
}

func TestCleanStale(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"hy2-a.json", "hy2-b.json", "other.txt", "hy2-notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	CleanStale(dir)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if got := strings.Join(left, ","); got != "hy2-notes.txt,other.txt" {
		t.Errorf("files left = %q", got)
	}
	CleanStale(filepath.Join(dir, "does-not-exist")) // must not panic
}

func TestLineSink(t *testing.T) {
	var out bytes.Buffer
	s := &lineSink{out: &out}
	_, _ = s.Write([]byte("abc\r\nde"))
	_, _ = s.Write([]byte("f\n\nlast"))
	s.flush()

	if got := s.last(10); got != "abc | def | last" {
		t.Errorf("last = %q", got)
	}
	want := "[hysteria2] abc\n[hysteria2] def\n[hysteria2] last\n"
	if out.String() != want {
		t.Errorf("forwarded = %q, want %q", out.String(), want)
	}

	s2 := &lineSink{}
	for i := 0; i < 30; i++ {
		_, _ = fmt.Fprintf(s2, "line%d\n", i)
	}
	got := s2.last(100)
	if strings.Count(got, " | ") != tailLines-1 || !strings.HasPrefix(got, "line10 | ") {
		t.Errorf("tail was not capped to the last %d lines: %q", tailLines, got)
	}
}

// TestRunner_RealBinaryUnreachableServer runs the real executable against a
// server that does not exist. It is skipped unless HYSTERIA_BIN is set:
//
//	$env:HYSTERIA_BIN = "D:\path\to\hysteria.exe"
//	go test ./internal/hysteria/ -run RealBinary -v
func TestRunner_RealBinaryUnreachableServer(t *testing.T) {
	bin := os.Getenv("HYSTERIA_BIN")
	if bin == "" {
		t.Skip("set HYSTERIA_BIN to run against the real hysteria executable")
	}
	opts := Options{Host: "127.0.0.1", PortSpec: "9", Auth: "x", Insecure: true}
	dir := t.TempDir()
	r, err := Start(context.Background(), RunnerConfig{
		Binary:       bin,
		Options:      opts,
		SocksPort:    freePort(t),
		DataDir:      dir,
		ReadyTimeout: 30 * time.Second,
	})
	if err == nil {
		_ = r.Close()
		t.Fatal("Start succeeded against an unreachable server")
	}
	if !errors.Is(err, ErrExitedEarly) {
		t.Errorf("error = %v, want ErrExitedEarly", err)
	}
	if !strings.Contains(err.Error(), "failed to initialize client") {
		t.Errorf("unexpected error text: %v", err)
	}
	t.Logf("real binary error: %v", err)
	if n := leftoverConfigs(t, dir); n != 0 {
		t.Errorf("%d config file(s) left behind", n)
	}
}

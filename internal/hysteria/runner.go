package hysteria

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// DefaultReadyTimeout is how long Start waits for the SOCKS5 listener.
// The official client only opens it after the server connection succeeds, and
// an unreachable server needs about 5 seconds to fail, so this leaves room
// for slow links.
const DefaultReadyTimeout = 15 * time.Second

var (
	ErrBinaryNotFound = errors.New("hysteria: executable not found")
	ErrPortInUse      = errors.New("hysteria: local SOCKS port is already in use")
	ErrExitedEarly    = errors.New("hysteria: process exited before it was ready")
	ErrStartTimeout   = errors.New("hysteria: process was not ready in time")
)

// RunnerConfig describes one client process.
type RunnerConfig struct {
	// Binary is the path to the hysteria executable. Empty means FindBinary().
	Binary string

	// Options describes the server to connect to.
	Options Options

	// SocksPort is the local 127.0.0.1 port for the SOCKS5 listener.
	SocksPort int

	// DataDir holds the short-lived config file (it contains the auth
	// secret). Empty means the system temp directory.
	DataDir string

	// Log receives every output line of the process, prefixed with
	// "[hysteria2] ". It may be nil.
	Log io.Writer

	// ReadyTimeout defaults to DefaultReadyTimeout.
	ReadyTimeout time.Duration
}

// Runner supervises one hysteria client process.
type Runner struct {
	cmd  *exec.Cmd
	addr string
	port int
	sink *lineSink
	done chan struct{}

	waitErr error // valid once done is closed

	cfgMu   sync.Mutex
	cfgPath string

	closeOnce sync.Once
	closeErr  error
}

var _ io.Closer = (*Runner)(nil)

// FindBinary looks for the hysteria executable next to the running program
// first and in PATH second.
func FindBinary() (string, error) {
	name := "hysteria"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", ErrBinaryNotFound
}

// CleanStale removes config files left behind by a crashed run. Call it once
// at program start, before any Runner exists.
func CleanStale(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasPrefix(n, "hy2-") && strings.HasSuffix(n, ".json") {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

// Start launches the client and returns once its SOCKS5 listener accepts
// connections. On any failure the process is stopped and the config file is
// removed before Start returns.
func Start(ctx context.Context, cfg RunnerConfig) (*Runner, error) {
	if cfg.SocksPort < 1 || cfg.SocksPort > 65535 {
		return nil, fmt.Errorf("hysteria: invalid SOCKS port %d", cfg.SocksPort)
	}
	addr := LoopbackAddr(cfg.SocksPort)

	data, err := cfg.Options.ClientConfigJSON(addr)
	if err != nil {
		return nil, err
	}

	binary := cfg.Binary
	if binary == "" {
		if binary, err = FindBinary(); err != nil {
			return nil, err
		}
	} else if _, err := os.Stat(binary); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrBinaryNotFound, binary)
	}

	// A foreign listener on the port would look like a ready client.
	if err := portFree(addr); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrPortInUse, addr)
	}

	dir := cfg.DataDir
	if dir == "" {
		dir = os.TempDir()
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("hysteria: create data dir: %w", err)
	}

	f, err := os.CreateTemp(dir, "hy2-*.json")
	if err != nil {
		return nil, fmt.Errorf("hysteria: create config file: %w", err)
	}
	cfgPath := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("hysteria: write config file: %w", errors.Join(werr, cerr))
	}

	sink := &lineSink{out: cfg.Log}
	cmd := exec.Command(binary, "client", "-c", cfgPath)
	cmd.Stdout = sink
	cmd.Stderr = sink
	hideWindow(cmd)

	if err := cmd.Start(); err != nil {
		_ = os.Remove(cfgPath)
		return nil, fmt.Errorf("hysteria: start %s: %w", binary, err)
	}

	r := &Runner{
		cmd:     cmd,
		addr:    addr,
		port:    cfg.SocksPort,
		sink:    sink,
		done:    make(chan struct{}),
		cfgPath: cfgPath,
	}
	go func() {
		r.waitErr = cmd.Wait()
		sink.flush()
		close(r.done)
	}()

	timeout := cfg.ReadyTimeout
	if timeout <= 0 {
		timeout = DefaultReadyTimeout
	}
	if err := r.waitReady(ctx, timeout); err != nil {
		_ = r.Close()
		return nil, err
	}

	// The process has read its config by now; do not leave the secret on disk.
	r.removeConfig()
	return r, nil
}

// Addr returns the SOCKS5 listener address, for example "127.0.0.1:10808".
func (r *Runner) Addr() string { return r.addr }

// SocksPort returns the local SOCKS5 port.
func (r *Runner) SocksPort() int { return r.port }

// Done is closed when the process has exited, whatever the reason.
func (r *Runner) Done() <-chan struct{} { return r.done }

// Err returns the exit error once Done is closed, and nil before that. After
// a deliberate Close it normally reports the kill, so callers should remember
// that they asked for the stop.
func (r *Runner) Err() error {
	select {
	case <-r.done:
		return r.waitErr
	default:
		return nil
	}
}

// Tail returns the most recent output lines, joined with " | ".
func (r *Runner) Tail() string { return r.sink.last(tailLines) }

// Close stops the process and removes the config file. It is safe to call
// more than once and on a nil Runner.
func (r *Runner) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		select {
		case <-r.done:
		default:
			_ = r.cmd.Process.Kill()
		}
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			r.closeErr = errors.New("hysteria: process did not exit after kill")
		}
		r.removeConfig()
	})
	return r.closeErr
}

func (r *Runner) waitReady(ctx context.Context, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	for {
		select {
		case <-r.done:
			return r.earlyExitError()
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return r.timeoutError(timeout)
		case <-tick.C:
			conn, err := net.DialTimeout("tcp", r.addr, 200*time.Millisecond)
			if err != nil {
				continue
			}
			_ = conn.Close()
			select {
			case <-r.done:
				return r.earlyExitError()
			default:
				return nil
			}
		}
	}
}

// earlyExitError must only be called after done is closed.
func (r *Runner) earlyExitError() error {
	status := "exit status 0"
	if r.waitErr != nil {
		status = r.waitErr.Error()
	}
	if last := r.sink.last(3); last != "" {
		return fmt.Errorf("%w (%s): %s", ErrExitedEarly, status, last)
	}
	return fmt.Errorf("%w (%s)", ErrExitedEarly, status)
}

func (r *Runner) timeoutError(d time.Duration) error {
	if last := r.sink.last(3); last != "" {
		return fmt.Errorf("%w (%s): %s", ErrStartTimeout, d, last)
	}
	return fmt.Errorf("%w (%s)", ErrStartTimeout, d)
}

func (r *Runner) removeConfig() {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()

	if r.cfgPath == "" {
		return
	}
	if err := os.Remove(r.cfgPath); err == nil || errors.Is(err, os.ErrNotExist) {
		r.cfgPath = ""
	}
}

func portFree(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}

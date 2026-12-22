// Package hostengine runs native inference servers on the Mac only while they are needed. The machine
// has 16 GB, so an engine starts with its first request and stops when it has been idle for a while.
package hostengine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	pollEvery   = 100 * time.Millisecond
	stopTimeout = 5 * time.Second
	maxTail     = 2 << 10
)

// ErrNotInstalled means that a program or model file of the engine is missing.
var ErrNotInstalled = errors.New("engine is not installed")

// Spec describes one engine. Nothing in it ever comes from a request.
type Spec struct {
	Command string
	Args    []string
	Files   []string // model files that must exist besides Command
	Port    int      // loopback port the engine listens on
	Allow   []string // "METHOD /path" of the only calls that are passed on; a trailing * matches any rest
	Idle    time.Duration
	Startup time.Duration
}

// Engine owns at most one process.
type Engine struct {
	spec  Spec
	proxy *httputil.ReverseProxy

	mu     sync.Mutex // held while starting, so that parallel requests wait for the same process
	cmd    *exec.Cmd
	exited chan struct{}
	active int
	idle   *time.Timer
}

// New prepares an engine without starting it.
func New(spec Spec) *Engine {
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(spec.Port))}
	return &Engine{spec: spec, proxy: &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = target.Host
			r.Out.Header.Del("Authorization") // the bridge token is not for the engine
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "the engine stopped responding", http.StatusBadGateway)
		},
	}}
}

// Installed reports whether the program and all of its fixed files exist.
func (e *Engine) Installed() bool {
	for _, f := range append([]string{e.spec.Command}, e.spec.Files...) {
		if info, err := os.Stat(f); err != nil || info.IsDir() {
			return false
		}
	}
	return true
}

// Running reports whether the process is alive.
func (e *Engine) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.alive()
}

func (e *Engine) alive() bool {
	if e.cmd == nil {
		return false
	}
	select {
	case <-e.exited:
		return false
	default:
		return true
	}
}

// ServeHTTP starts the engine when necessary and passes an allowed request on to it.
func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !e.allowed(r.Method, r.URL.Path) {
		http.Error(w, "not an allowed engine call", http.StatusNotFound)
		return
	}
	if err := e.acquire(r.Context()); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, ErrNotInstalled) {
			status = http.StatusServiceUnavailable
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer e.release()
	e.proxy.ServeHTTP(w, r)
}

func (e *Engine) allowed(method, path string) bool {
	if strings.Contains(path, "..") {
		return false
	}
	for _, a := range e.spec.Allow {
		m, p, _ := strings.Cut(a, " ")
		prefix, wild := strings.CutSuffix(p, "*")
		if m == method && (path == p || wild && strings.HasPrefix(path, prefix)) {
			return true
		}
	}
	return false
}

func (e *Engine) acquire(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.alive() {
		if err := e.start(ctx); err != nil {
			return err
		}
	}
	if e.idle != nil {
		e.idle.Stop()
	}
	e.active++
	return nil
}

func (e *Engine) release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.active--
	if e.active == 0 {
		e.idle = time.AfterFunc(e.spec.Idle, func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.active == 0 { // a request may have arrived as the timer fired
				e.stop()
			}
		})
	}
}

// start launches the process and waits until it listens. The caller holds mu.
func (e *Engine) start(ctx context.Context) error {
	if !e.Installed() {
		return ErrNotInstalled
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(e.spec.Port))
	if reachable(addr) {
		return fmt.Errorf("port %d is used by another program", e.spec.Port)
	}
	cmd := exec.Command(e.spec.Command, e.spec.Args...)
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=/usr/bin:/bin", "TMPDIR=" + os.TempDir()}
	out := &tail{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start engine: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	e.cmd, e.exited = cmd, exited

	ctx, cancel := context.WithTimeout(ctx, e.spec.Startup)
	defer cancel()
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-exited:
			e.cmd = nil
			return fmt.Errorf("the engine stopped while starting: %s", out)
		case <-ctx.Done():
			e.stop()
			return errors.New("the engine did not start in time")
		case <-ticker.C:
			if reachable(addr) {
				out.close() // later output can hold prompts, so it is never kept
				return nil
			}
		}
	}
}

// Stop ends the process and returns once its memory is free.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stop()
}

func (e *Engine) stop() {
	if e.idle != nil {
		e.idle.Stop()
	}
	if e.cmd == nil {
		return
	}
	_ = e.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-e.exited:
	case <-time.After(stopTimeout):
		_ = e.cmd.Process.Kill()
		<-e.exited
	}
	e.cmd = nil
}

func reachable(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// tail keeps the last output of a starting process, for the error when it fails.
type tail struct {
	mu     sync.Mutex
	buf    []byte
	closed bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.buf = append(t.buf, p...)
		if over := len(t.buf) - maxTail; over > 0 {
			t.buf = append([]byte(nil), t.buf[over:]...)
		}
	}
	return len(p), nil
}

func (t *tail) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed, t.buf = true, nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.buf), ""))
}

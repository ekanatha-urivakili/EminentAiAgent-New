package hostengine

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain lets the test binary act as the engine process.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "fake-engine" {
		if os.Args[2] == "crash" {
			fmt.Println("model file is damaged")
			os.Exit(1)
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "pid=%d path=%s auth=%q token=%q", os.Getpid(), r.URL.Path, r.Header.Get("Authorization"), os.Getenv("BRIDGE_TOKEN"))
		})
		_ = http.ListenAndServe(os.Args[2], mux)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeEngine(t *testing.T, idle time.Duration) *Engine {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	e := New(Spec{
		Command: os.Args[0], Args: []string{"fake-engine", l.Addr().String()}, Port: port,
		Allow: []string{"POST /run", "GET /jobs/*"}, Idle: idle, Startup: 10 * time.Second,
	})
	t.Cleanup(e.Stop)
	return e
}

func call(e *Engine, method, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer secret")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	return w
}

func TestEngine_StartsOnceOnDemandAndStopsWhenIdle(t *testing.T) {
	t.Setenv("BRIDGE_TOKEN", "secret")
	e := fakeEngine(t, 150*time.Millisecond)
	if e.Running() {
		t.Fatal("started without a request")
	}
	bodies := make([]string, 4)
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Go(func() { bodies[i] = call(e, "POST", "/run").Body.String() })
	}
	wg.Wait()
	for _, b := range bodies {
		if b != bodies[0] || !strings.Contains(b, "path=/run") {
			t.Fatalf("requests reached different processes or failed: %q", bodies)
		}
	}
	if !strings.Contains(bodies[0], `auth=""`) || !strings.Contains(bodies[0], `token=""`) {
		t.Errorf("the bridge token reached the engine: %s", bodies[0])
	}
	for deadline := time.Now().Add(5 * time.Second); e.Running(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still running after the idle time")
		}
	}
	if w := call(e, "GET", "/jobs/1"); w.Code != http.StatusOK || w.Body.String() == bodies[0] {
		t.Errorf("did not start again: %d %s", w.Code, w.Body)
	}
}

func TestEngine_RefusesOtherCallsWithoutStarting(t *testing.T) {
	e := fakeEngine(t, time.Minute)
	for _, c := range [][2]string{{"GET", "/run"}, {"POST", "/run/more"}, {"POST", "/jobs/1"}, {"GET", "/jobs/../admin"}, {"GET", "/"}} {
		if w := call(e, c[0], c[1]); w.Code != http.StatusNotFound {
			t.Errorf("%v got %d", c, w.Code)
		}
	}
	if e.Running() {
		t.Error("a refused call started the engine")
	}
}

func TestEngine_ReportsWhyItCannotStart(t *testing.T) {
	missing := New(Spec{Command: "/does/not/exist", Allow: []string{"GET /"}})
	if w := call(missing, "GET", "/"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("missing program got %d", w.Code)
	}
	crash := New(Spec{Command: os.Args[0], Args: []string{"fake-engine", "crash"}, Port: 1, Allow: []string{"GET /"}, Startup: 5 * time.Second})
	if w := call(crash, "GET", "/"); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "damaged") {
		t.Errorf("crash got %d %s", w.Code, w.Body)
	}
	e := fakeEngine(t, time.Minute)
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", e.spec.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if w := call(e, "POST", "/run"); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "another program") {
		t.Errorf("busy port got %d %s", w.Code, w.Body)
	}
}

package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

const linesType = "application/x-ndjson"

var lineKeepAlive = 15 * time.Second // changed in tests

// lineStream answers a long request with one JSON value per line, so that the page can show progress. An
// empty line is sent now and then, because browsers give up on a response that stays silent.
type lineStream struct {
	mu   sync.Mutex
	w    http.ResponseWriter
	rc   *http.ResponseController
	stop chan struct{}
	done chan struct{}
}

func wantsLines(r *http.Request) bool { return strings.Contains(r.Header.Get("Accept"), linesType) }

// startLines sends the headers. The caller must call close before its handler returns.
func startLines(w http.ResponseWriter) *lineStream {
	w.Header().Set("Content-Type", linesType)
	w.Header().Set("Cache-Control", "no-store")
	s := &lineStream{w: w, rc: http.NewResponseController(w), stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(lineKeepAlive)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
				s.write([]byte("\n"))
			}
		}
	}()
	return s
}

func (s *lineStream) send(v any) {
	if raw, err := json.Marshal(v); err == nil {
		s.write(append(raw, '\n'))
	}
}

// write ignores errors: a failed write means that the page went away, which also ends the request's context.
func (s *lineStream) write(line []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	_, _ = s.w.Write(line)
	_ = s.rc.Flush()
}

func (s *lineStream) close() {
	close(s.stop)
	<-s.done
}

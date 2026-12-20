package chat

import (
	"encoding/json"
	"sync"
)

// Event is a single typed SSE envelope emitted by a generation.
type Event struct {
	Version    int             `json:"v"`
	Seq        int64           `json:"seq"`
	Type       string          `json:"type"`
	ResourceID string          `json:"resource_id"`
	Data       json.RawMessage `json:"data"`
}

// ReplayRing stores a bounded ordered tail of events and fans out live events
// to subscribers without gaps or duplicates.
type ReplayRing struct {
	mu       sync.Mutex
	capacity int
	events   []Event
	nextSeq  int64
	closed   bool
	subs     map[chan Event]struct{}
}

// NewReplayRing creates a bounded ring buffer for one generation stream.
func NewReplayRing(capacity int) *ReplayRing {
	if capacity <= 0 {
		capacity = 2048
	}
	return &ReplayRing{
		capacity: capacity,
		events:   make([]Event, 0, min(capacity, 64)),
		subs:     make(map[chan Event]struct{}),
	}
}

// Publish appends an event with a monotonic sequence number and broadcasts it
// to all live subscribers without blocking the upstream Ollama reader.
func (r *ReplayRing) Publish(resourceID, eventType string, payload any) (Event, bool) {
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte(`{}`)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return Event{}, false
	}

	r.nextSeq++
	ev := Event{
		Version:    1,
		Seq:        r.nextSeq,
		Type:       eventType,
		ResourceID: resourceID,
		Data:       raw,
	}

	if len(r.events) >= r.capacity {
		copy(r.events, r.events[1:])
		r.events[len(r.events)-1] = ev
	} else {
		r.events = append(r.events, ev)
	}

	for ch := range r.subs {
		select {
		case ch <- ev:
		default:
			// Slow subscriber: drop live channel so it reconnects cleanly from snapshot/ring
			// without stalling the upstream Ollama reader.
			delete(r.subs, ch)
			close(ch)
		}
	}
	return ev, true
}

// Subscribe atomically captures the replay slice after lastSeq and registers a live channel.
// Returns (replayEvents, gapDetected, liveChannel, unsubscribeFn).
func (r *ReplayRing) Subscribe(lastSeq int64) ([]Event, bool, <-chan Event, func()) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var replay []Event
	gap := false
	if len(r.events) > 0 {
		earliest := r.events[0].Seq
		if lastSeq > 0 && lastSeq < earliest-1 {
			gap = true
		}
		for _, ev := range r.events {
			if ev.Seq > lastSeq {
				replay = append(replay, ev)
			}
		}
	}

	if r.closed {
		ch := make(chan Event)
		close(ch)
		return replay, gap, ch, func() {}
	}

	ch := make(chan Event, 128)
	r.subs[ch] = struct{}{}
	unsub := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if _, ok := r.subs[ch]; ok {
			delete(r.subs, ch)
			close(ch)
		}
	}
	return replay, gap, ch, unsub
}

// Close marks the stream terminal and closes all active subscriber channels.
func (r *ReplayRing) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	for ch := range r.subs {
		delete(r.subs, ch)
		close(ch)
	}
}

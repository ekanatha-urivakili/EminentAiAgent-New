package admission

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Priority defines the GPU admission lane priority (lower value = higher priority).
type Priority int

const (
	PriorityInteractive Priority = 0 // Chat and interactive voice turns
	PriorityAgent       Priority = 1 // Plan mode and agent steps
	PriorityImage       Priority = 2 // Exclusive image generation
	PriorityBackground  Priority = 3 // Auto-title, compaction, CV scoring
)

var (
	// ErrQueueFull is returned when the bounded admission queue is saturated.
	ErrQueueFull = errors.New("inference admission queue is full")
)

type waiter struct {
	priority   Priority
	enqueuedAt time.Time
	grant      chan struct{}
}

// Lease represents ownership of an inference lane. There is one lane unless SetLanes was called.
type Lease struct {
	ctrl   *Controller
	once   sync.Once
	waited time.Duration
}

// Release returns the GPU lane to the next highest-priority waiter.
func (l *Lease) Release() {
	l.once.Do(func() {
		l.ctrl.release()
	})
}

// WaitDuration returns how long this lease waited in the queue before acquisition.
func (l *Lease) WaitDuration() time.Duration {
	return l.waited
}

// Controller serializes GPU-heavy operations through a single bounded priority lane.
type Controller struct {
	mu       sync.Mutex
	lanes    int
	active   int
	maxQueue int
	waiters  []*waiter
}

// NewController creates a single-lane admission controller with a bounded queue.
func NewController(maxQueue int) *Controller {
	if maxQueue <= 0 {
		maxQueue = 8
	}
	return &Controller{
		lanes:    1,
		maxQueue: maxQueue,
	}
}

// SetLanes allows n operations at once. More than one is only right when every model runs elsewhere.
// Call it before the controller is used.
func (c *Controller) SetLanes(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lanes = max(n, 1)
}

// Acquire blocks until the GPU lane is granted, ctx is cancelled, or the queue is full.
func (c *Controller) Acquire(ctx context.Context, priority Priority) (*Lease, error) {
	c.mu.Lock()
	if c.active < c.lanes {
		c.active++
		c.mu.Unlock()
		return &Lease{ctrl: c}, nil
	}
	if len(c.waiters) >= c.maxQueue {
		c.mu.Unlock()
		return nil, ErrQueueFull
	}

	w := &waiter{
		priority:   priority,
		enqueuedAt: time.Now(),
		grant:      make(chan struct{}),
	}
	c.waiters = append(c.waiters, w)
	c.mu.Unlock()

	select {
	case <-w.grant:
		return &Lease{ctrl: c, waited: time.Since(w.enqueuedAt)}, nil
	case <-ctx.Done():
		c.mu.Lock()
		// Remove waiter if still queued; if already granted, release the lane immediately.
		removed := false
		for i, cur := range c.waiters {
			if cur == w {
				c.waiters = append(c.waiters[:i], c.waiters[i+1:]...)
				removed = true
				break
			}
		}
		c.mu.Unlock()
		if !removed {
			// Grant raced with cancellation; consume grant and release lane safely.
			select {
			case <-w.grant:
				c.release()
			default:
			}
		}
		return nil, ctx.Err()
	}
}

// QueueDepth returns the current number of waiting requests.
func (c *Controller) QueueDepth() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

func (c *Controller) release() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.waiters) == 0 {
		c.active--
		return
	}

	// Select highest-priority waiter (with anti-starvation promotion after 30s for PriorityAgent).
	now := time.Now()
	bestIdx := 0
	bestEff := effectivePriority(c.waiters[0], now)
	for i := 1; i < len(c.waiters); i++ {
		eff := effectivePriority(c.waiters[i], now)
		if eff < bestEff || (eff == bestEff && c.waiters[i].enqueuedAt.Before(c.waiters[bestIdx].enqueuedAt)) {
			bestIdx = i
			bestEff = eff
		}
	}

	next := c.waiters[bestIdx]
	c.waiters = append(c.waiters[:bestIdx], c.waiters[bestIdx+1:]...)
	close(next.grant)
}

func effectivePriority(w *waiter, now time.Time) Priority {
	if w.priority == PriorityAgent && now.Sub(w.enqueuedAt) > 30*time.Second {
		return PriorityInteractive
	}
	return w.priority
}

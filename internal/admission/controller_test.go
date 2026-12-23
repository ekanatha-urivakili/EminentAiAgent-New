package admission

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestController_PriorityAndBoundedQueue(t *testing.T) {
	ctrl := NewController(2)
	ctx := context.Background()

	// Hold the single GPU lane.
	first, err := ctrl.Acquire(ctx, PriorityInteractive)
	if err != nil {
		t.Fatalf("acquire first: %v", err)
	}

	order := make(chan string, 2)
	var wg sync.WaitGroup
	wg.Add(2)

	// Enqueue background first, then interactive.
	go func() {
		defer wg.Done()
		l, err := ctrl.Acquire(ctx, PriorityBackground)
		if err != nil {
			t.Errorf("bg acquire: %v", err)
			return
		}
		order <- "background"
		l.Release()
	}()

	time.Sleep(15 * time.Millisecond)

	go func() {
		defer wg.Done()
		l, err := ctrl.Acquire(ctx, PriorityInteractive)
		if err != nil {
			t.Errorf("interactive acquire: %v", err)
			return
		}
		order <- "interactive"
		l.Release()
	}()

	time.Sleep(15 * time.Millisecond)

	// Queue depth is 2; a 3rd waiter must fail with ErrQueueFull.
	if _, err := ctrl.Acquire(ctx, PriorityBackground); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("expected ErrQueueFull, got %v", err)
	}

	first.Release()
	wg.Wait()
	close(order)

	got1 := <-order
	got2 := <-order
	if got1 != "interactive" || got2 != "background" {
		t.Fatalf("expected interactive before background, got %q then %q", got1, got2)
	}
}

func TestController_CancelWhileQueuedDoesNotLeakLane(t *testing.T) {
	ctrl := NewController(4)
	first, err := ctrl.Acquire(context.Background(), PriorityInteractive)
	if err != nil {
		t.Fatalf("acquire first: %v", err)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Acquire(cancelCtx, PriorityAgent)
		done <- err
	}()

	time.Sleep(15 * time.Millisecond)
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	first.Release()

	// Lane must be immediately available.
	next, err := ctrl.Acquire(context.Background(), PriorityInteractive)
	if err != nil {
		t.Fatalf("lane leaked after cancel: %v", err)
	}
	next.Release()
}

func TestController_SeveralLanes(t *testing.T) {
	ctrl := NewController(2)
	ctrl.SetLanes(2)
	ctx := context.Background()
	first, err1 := ctrl.Acquire(ctx, PriorityInteractive)
	second, err2 := ctrl.Acquire(ctx, PriorityInteractive)
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := ctrl.Acquire(short, PriorityInteractive); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a third lane was granted: %v", err)
	}
	first.Release()
	third, err := ctrl.Acquire(ctx, PriorityInteractive)
	if err != nil {
		t.Fatal(err)
	}
	second.Release()
	third.Release()
	if ctrl.active != 0 {
		t.Errorf("%d lanes leaked", ctrl.active)
	}
}

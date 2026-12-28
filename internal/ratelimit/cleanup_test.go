package ratelimit_test

import (
	"testing"
	"time"

	"github.com/exiguus/fedimatch/internal/ratelimit"
)

const (
	// fastRPS refills one token every 10ms, so a used limiter holds a full
	// burst again after the refill wait below.
	fastRPS = 100.0
	// slowRPS refills one token every 1000s, far beyond any test duration,
	// so an exhausted limiter stays exhausted during the whole test.
	slowRPS = 0.001
	// idleBurst is the burst of the idle case: the first Allow consumes one
	// of two tokens and the refill wait tops the limiter up again.
	idleBurst = 2
	// busyBurst is the burst of the exhausted case: the first Allow consumes
	// the only token.
	busyBurst = 1

	// cleanupInterval is the tick interval of the Cleanup loop under test.
	cleanupInterval = 10 * time.Millisecond
	// neverTickInterval is so long that the Cleanup ticker never fires
	// during a test, leaving the stop channel as the only ready case.
	neverTickInterval = time.Hour
	// refillWait lets the fast limiter refill to a full burst. One token
	// takes 10ms at fastRPS, so this is a 10x margin; refill follows the
	// wall clock, so the limiter is guaranteed to be full afterwards.
	refillWait = 100 * time.Millisecond
	// cleanupWindow is how long Cleanup runs before it is stopped. It covers
	// several ticks at cleanupInterval.
	cleanupWindow = 100 * time.Millisecond
	// stopTimeout bounds the wait for the Cleanup goroutine to return.
	stopTimeout = 5 * time.Second

	// testRemote is a documentation IP (RFC 5737) with a port, so getIP has
	// to strip the port before looking up the limiter.
	testRemote = "192.0.2.1:1234"
)

// TestCleanupExpiry verifies the expiry behavior of Cleanup: a limiter that
// permits a full burst is treated as idle and removed, while an exhausted
// limiter stays tracked. The refill rates make both outcomes independent of
// goroutine scheduling: refill follows the wall clock, and the slow rate
// cannot refill a token within any test duration.
func TestCleanupExpiry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		rps           float64
		burst         int
		wantRemaining int
		wantAllowed   bool
	}{
		{
			name:          "idle limiter with a full burst is removed",
			rps:           fastRPS,
			burst:         idleBurst,
			wantRemaining: 0,
			wantAllowed:   true,
		},
		{
			name:          "exhausted limiter without tokens is kept",
			rps:           slowRPS,
			burst:         busyBurst,
			wantRemaining: 1,
			wantAllowed:   false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			manager := ratelimit.NewManager(test.rps, test.burst)
			if !manager.Allow(testRemote) {
				t.Fatal("first request should be allowed")
			}
			if count := manager.LimiterCountForTest(); count != 1 {
				t.Fatalf("expected one tracked limiter, got %d", count)
			}
			// The fast limiter refills to a full burst during this wait; the
			// slow one stays exhausted (one token per 1000s).
			time.Sleep(refillWait)

			stop := make(chan struct{})
			done := make(chan struct{})
			go func() {
				manager.Cleanup(cleanupInterval, stop)
				close(done)
			}()
			time.Sleep(cleanupWindow)
			close(stop)
			select {
			case <-done:
			case <-time.After(stopTimeout):
				t.Fatal("Cleanup did not return after stop was closed")
			}

			if count := manager.LimiterCountForTest(); count != test.wantRemaining {
				t.Errorf("expected %d remaining limiters, got %d", test.wantRemaining, count)
			}
			// A removed limiter is recreated full on the next request, a
			// kept exhausted limiter still denies it.
			if allowed := manager.Allow(testRemote); allowed != test.wantAllowed {
				t.Errorf("expected Allow after cleanup to be %v, got %v", test.wantAllowed, allowed)
			}
		})
	}
}

// TestCleanupReturnsWhenStopClosed verifies that Cleanup returns promptly
// when the stop channel is already closed, without waiting for a tick.
func TestCleanupReturnsWhenStopClosed(t *testing.T) {
	t.Parallel()
	manager := ratelimit.NewManager(fastRPS, idleBurst)
	stop := make(chan struct{})
	close(stop)

	done := make(chan struct{})
	go func() {
		manager.Cleanup(neverTickInterval, stop)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stopTimeout):
		t.Fatal("Cleanup did not return for an already closed stop channel")
	}
}

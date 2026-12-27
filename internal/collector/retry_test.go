package collector

import (
	"context"
	"errors"
	"io"
	"log"
	"testing"
	"time"
)

type stubCollector struct {
	name     string
	interval time.Duration
}

func (s stubCollector) Name() string                         { return s.name }
func (s stubCollector) Interval() time.Duration              { return s.interval }
func (s stubCollector) Collect(context.Context, int64) error { return nil }

var errStub = errors.New("boom")

type retryHarness struct {
	c     *Coordinator
	start time.Time
}

func newRetryHarness() *retryHarness {
	return &retryHarness{
		c:     NewCoordinator(CoordinatorConfig{Logger: log.New(io.Discard, "", 0)}),
		start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// cycle records a finished cycle at the given offset; failed names the
// attempted collectors that failed.
func (h *retryHarness) cycle(ctx context.Context, at time.Duration, attempted []Collector, failed ...string) {
	res := &CollectionResult{StartedAt: h.start.Add(at), Errors: map[string]error{}}
	for _, name := range failed {
		res.Errors[name] = errStub
	}
	h.c.recordOutcomes(ctx, attempted, res)
}

func (h *retryHarness) due(c Collector, at time.Duration) bool {
	return len(h.c.getDueCollectors([]Collector{c}, h.start.Add(at))) == 1
}

func TestFailingCollectorBacksOff(t *testing.T) {
	ctx := context.Background()
	slow := stubCollector{"slow", time.Hour}
	fast := stubCollector{"fast", 30 * time.Second}
	h := newRetryHarness()

	// Count attempts over a day of 30s ticks with slow always failing.
	var attempts []time.Duration
	for at := time.Duration(0); at < 24*time.Hour; at += 30 * time.Second {
		due := h.c.getDueCollectors([]Collector{fast, slow}, h.start.Add(at))
		if len(due) == 2 {
			attempts = append(attempts, at)
		}
		h.cycle(ctx, at, due, "slow")
	}
	want := []time.Duration{0, 30 * time.Second, 90 * time.Second, 210 * time.Second, 450 * time.Second}
	for i, w := range want {
		if attempts[i] != w {
			t.Fatalf("attempts = %v, want to start with %v", attempts[:len(want)], want)
		}
	}
	if len(attempts) > 32 {
		t.Errorf("%d attempts in a day, want about one an hour once backed off", len(attempts))
	}

	health := h.c.Health()
	if len(health.Failing) != 1 || health.Failing[0].Name != "slow" || !health.Failing[0].Since.Equal(h.start) {
		t.Errorf("Failing = %+v, want slow since the first failure", health.Failing)
	}

	// Success restores the normal interval.
	h.cycle(ctx, 24*time.Hour, []Collector{slow})
	if h.due(slow, 24*time.Hour+59*time.Minute) || !h.due(slow, 25*time.Hour) {
		t.Error("a recovered collector should be due after its interval")
	}
	if f := h.c.Health().Failing; len(f) != 0 {
		t.Errorf("Failing = %+v after recovery", f)
	}
}

func TestBackoffNeverExceedsInterval(t *testing.T) {
	fast := stubCollector{"fast", 30 * time.Second}
	h := newRetryHarness()
	for i := range 100 {
		at := time.Duration(i) * 30 * time.Second
		if !h.due(fast, at) {
			t.Fatalf("not due at %v", at)
		}
		h.cycle(context.Background(), at, []Collector{fast}, "fast")
	}
}

func TestBackoffResetsAfterSharedOutage(t *testing.T) {
	ctx := context.Background()
	slow := stubCollector{"slow", time.Hour}
	fast := stubCollector{"fast", 30 * time.Second}
	both := []Collector{fast, slow}
	fail := func(h *retryHarness) {
		for i := range 6 { // slow is now backed off for 16 minutes
			h.cycle(ctx, time.Duration(i+1)*time.Minute, both, "fast", "slow")
		}
	}

	h := newRetryHarness()
	h.cycle(ctx, 0, []Collector{fast})
	fail(h)
	h.cycle(ctx, 7*time.Minute, []Collector{fast})
	if !h.due(slow, 7*time.Minute+30*time.Second) {
		t.Error("slow should be retried right after a shared outage ends")
	}
	if f := h.c.Health().Failing; len(f) != 0 {
		t.Errorf("Failing = %+v, want none until slow fails again", f)
	}

	// If something else kept working, slow's failures are its own.
	h = newRetryHarness()
	fail(h)
	h.cycle(ctx, 6*time.Minute+30*time.Second, []Collector{stubCollector{"other", time.Minute}})
	h.cycle(ctx, 7*time.Minute, []Collector{fast})
	if h.due(slow, 7*time.Minute+30*time.Second) {
		t.Error("slow should stay backed off when the failure was not shared")
	}
}

func TestCancelledCycleIsNotAFailure(t *testing.T) {
	slow := stubCollector{"slow", time.Hour}
	h := newRetryHarness()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.cycle(ctx, 0, []Collector{slow}, "slow")
	if f := h.c.Health().Failing; len(f) != 0 {
		t.Errorf("Failing = %+v, want none after cancellation", f)
	}

	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	h.cycle(ctx, 0, []Collector{slow}, "slow")
	if f := h.c.Health().Failing; len(f) != 1 {
		t.Errorf("Failing = %+v, want slow after a timeout", f)
	}
}

func TestWorkContextReservesTime(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	work, cancelWork := WorkContext(parent)
	defer cancelWork()
	deadline, ok := work.Deadline()
	if left := time.Until(deadline); !ok || left > 20*time.Second || left < 19*time.Second {
		t.Errorf("work deadline in %v, want about 20s", left)
	}

	work, cancelWork = WorkContext(context.Background())
	defer cancelWork()
	if _, ok := work.Deadline(); ok {
		t.Error("no deadline expected without one on the parent")
	}
}

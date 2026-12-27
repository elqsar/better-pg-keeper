package collector

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/elqsar/pganalyzer/internal/metrics"
	"github.com/elqsar/pganalyzer/internal/models"
	"github.com/elqsar/pganalyzer/internal/postgres"
	"github.com/elqsar/pganalyzer/internal/storage/sqlite"
)

// Coordinator manages the lifecycle of snapshots and coordinates collector execution.
type Coordinator struct {
	pgClient       postgres.Client
	storage        sqlite.Storage
	instanceID     int64
	collectors     []Collector
	logger         *log.Logger
	mu             sync.RWMutex
	cycle          chan struct{} // Serializes complete collection cycles.
	snapshotWindow time.Duration

	// states tracks each collector's outcomes by name.
	states map[string]*collectorState
	// lastSuccess is the start of the latest cycle in which any collector succeeded.
	lastSuccess time.Time
}

// firstRetryDelay is how soon a collector is retried after its first failure.
// The delay doubles with each further failure, up to the collector's interval.
const firstRetryDelay = 30 * time.Second

// collectorState is what scheduling needs to know about one collector. Times
// are cycle start times.
type collectorState struct {
	lastRun      time.Time // latest success; zero if never
	lastAttempt  time.Time
	failures     int // consecutive failures; 0 when healthy
	failingSince time.Time
	lastErr      string
}

// wait returns how long after which time the collector is due again.
func (s *collectorState) wait(interval time.Duration) (since time.Time, wait time.Duration) {
	if s.failures == 0 {
		return s.lastRun, interval
	}
	wait = firstRetryDelay
	for i := 1; i < s.failures && wait < interval; i++ {
		wait *= 2
	}
	return s.lastAttempt, min(wait, interval)
}

// CoordinatorConfig holds configuration for creating a Coordinator.
type CoordinatorConfig struct {
	PGClient       postgres.Client
	Storage        sqlite.Storage
	InstanceID     int64
	Logger         *log.Logger
	SnapshotWindow time.Duration
}

// ErrCollectionInProgress means a manual collection could not start immediately.
var ErrCollectionInProgress = errors.New("collection already in progress")

// NewCoordinator creates a new Coordinator.
func NewCoordinator(cfg CoordinatorConfig) *Coordinator {
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}

	window := cfg.SnapshotWindow
	if window <= 0 {
		window = 5 * time.Minute
	}
	cycle := make(chan struct{}, 1)
	cycle <- struct{}{}
	return &Coordinator{
		pgClient:       cfg.PGClient,
		storage:        cfg.Storage,
		instanceID:     cfg.InstanceID,
		logger:         logger,
		states:         make(map[string]*collectorState),
		cycle:          cycle,
		snapshotWindow: window,
	}
}

// RegisterCollector adds a collector to the coordinator.
func (c *Coordinator) RegisterCollector(collector Collector) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.collectors = append(c.collectors, collector)
}

// RegisterCollectors adds multiple collectors to the coordinator.
func (c *Coordinator) RegisterCollectors(collectors ...Collector) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.collectors = append(c.collectors, collectors...)
}

// Collectors returns a copy of the registered collectors.
func (c *Coordinator) Collectors() []Collector {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]Collector, len(c.collectors))
	copy(result, c.collectors)
	return result
}

// CollectionResult represents the result of a collection cycle.
type CollectionResult struct {
	SnapshotID int64
	StartedAt  time.Time
	FinishedAt time.Time
	Errors     map[string]error // collector name -> error
}

// HasErrors returns true if any collector failed.
func (r *CollectionResult) HasErrors() bool {
	return len(r.Errors) > 0
}

// Error returns a combined error message if any collectors failed.
func (r *CollectionResult) Error() error {
	if !r.HasErrors() {
		return nil
	}

	var errMsgs []string
	for name, err := range r.Errors {
		errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", name, err))
	}
	return fmt.Errorf("collection errors: %v", errMsgs)
}

// runCollector runs one collector against a snapshot, recording both the outcome in
// the result and the snapshot coverage row that analysis relies on.
func (c *Coordinator) runCollector(ctx context.Context, collector Collector, snapshotID int64, result *CollectionResult, errorsMu *sync.Mutex) {
	start := time.Now()
	err := collector.Collect(ctx, snapshotID)
	duration := time.Since(start)

	metrics.RecordCollectionDuration(collector.Name(), duration.Seconds(), err == nil)
	c.recordCollectorRun(ctx, snapshotID, collector.Name(), err)

	if err != nil {
		c.logger.Printf("[coordinator] collector %s failed: %v", collector.Name(), err)
		errorsMu.Lock()
		result.Errors[collector.Name()] = err
		errorsMu.Unlock()
	}
}

// recordOutcomes updates the state of every collector attempted in a finished
// cycle. It uses the cycle's start time, not its completion time, so collectors
// running on the scheduler's MinInterval tick are not skipped every other tick.
func (c *Coordinator) recordOutcomes(ctx context.Context, attempted []Collector, result *CollectionResult) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state := func(name string) *collectorState {
		st, ok := c.states[name]
		if !ok {
			st = &collectorState{}
			c.states[name] = st
		}
		return st
	}

	// A collector recovering when nothing at all succeeded since it began
	// failing means the cause was shared, such as PostgreSQL being down. The
	// others then start afresh instead of waiting out a delay earned during
	// the outage.
	for _, coll := range attempted {
		st := state(coll.Name())
		if result.Errors[coll.Name()] == nil && st.failures > 0 && c.lastSuccess.Before(st.failingSince) {
			for _, other := range c.states {
				other.failures, other.failingSince, other.lastErr = 0, time.Time{}, ""
			}
			break
		}
	}

	// Shutdown, or a manual trigger whose client went away, says nothing about
	// whether a collector works. A timeout does.
	cancelled := errors.Is(ctx.Err(), context.Canceled)
	for _, coll := range attempted {
		st := state(coll.Name())
		err := result.Errors[coll.Name()]
		if err == nil {
			*st = collectorState{lastRun: result.StartedAt, lastAttempt: result.StartedAt}
			c.lastSuccess = result.StartedAt
			continue
		}
		if cancelled {
			continue
		}
		if st.failures == 0 {
			st.failingSince = result.StartedAt
		}
		st.failures++
		st.lastAttempt = result.StartedAt
		st.lastErr = err.Error()
	}
}

// Health reports when collection last worked and which collectors are failing.
func (c *Coordinator) Health() models.CollectionHealth {
	c.mu.RLock()
	defer c.mu.RUnlock()

	h := models.CollectionHealth{LastSuccess: c.lastSuccess}
	for name, st := range c.states {
		if st.failures > 0 {
			h.Failing = append(h.Failing, models.CollectorFailure{Name: name, Since: st.failingSince, Error: st.lastErr})
		}
	}
	sort.Slice(h.Failing, func(i, j int) bool { return h.Failing[i].Name < h.Failing[j].Name })
	return h
}

// recordCollectorRun persists a collector's outcome for a snapshot. A bookkeeping
// failure must not fail collection, so it is logged rather than propagated.
func (c *Coordinator) recordCollectorRun(ctx context.Context, snapshotID int64, name string, collectErr error) {
	status := models.CollectorStatusSuccess
	errMsg := ""
	if collectErr != nil {
		status = models.CollectorStatusError
		errMsg = collectErr.Error()
	}

	// Use a detached context: when collection was cancelled or timed out we still
	// want the coverage row written, otherwise the gap looks like "never collected".
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err := c.storage.RecordCollectorRun(recordCtx, snapshotID, name, status, time.Now(), errMsg); err != nil {
		c.logger.Printf("[coordinator] failed to record coverage for collector %s: %v", name, err)
	}
}

// Collect runs due collectors and returns the result.
// It reuses a recent snapshot or creates a new one, then passes it to all due collectors.
// Collectors are run concurrently and partial failures are tracked but don't stop others.
// A collector is "due" if enough time has passed since its last run based on its Interval().
func (c *Coordinator) Collect(ctx context.Context) (*CollectionResult, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.cycle:
	}
	defer func() { c.cycle <- struct{}{} }()
	c.mu.RLock()
	collectors := append([]Collector(nil), c.collectors...)
	c.mu.RUnlock()

	result := &CollectionResult{
		StartedAt: time.Now(),
		Errors:    make(map[string]error),
	}

	if len(collectors) == 0 {
		result.FinishedAt = time.Now()
		return result, nil
	}

	// Determine which collectors are due to run
	dueCollectors := c.getDueCollectors(collectors, result.StartedAt)

	if len(dueCollectors) == 0 {
		c.logger.Printf("[coordinator] no collectors due to run")
		result.FinishedAt = time.Now()
		return result, nil
	}

	c.logger.Printf("[coordinator] %d/%d collectors due to run", len(dueCollectors), len(collectors))

	// Reuse a snapshot within the configured grouping window to avoid fragmented data
	// This ensures all collectors contribute to the same snapshot instead of
	// creating separate snapshots that only have partial data
	snapshotID, err := c.GetOrCreateSnapshot(ctx, c.snapshotWindow)
	if err != nil {
		return nil, fmt.Errorf("getting or creating snapshot: %w", err)
	}
	result.SnapshotID = snapshotID
	c.logger.Printf("[coordinator] using snapshot %d for instance %d", snapshotID, c.instanceID)

	// Run due collectors concurrently
	var wg sync.WaitGroup
	var errorsMu sync.Mutex

	for _, coll := range dueCollectors {
		wg.Add(1)
		go func(collector Collector) {
			defer wg.Done()

			select {
			case <-ctx.Done():
				errorsMu.Lock()
				result.Errors[collector.Name()] = ctx.Err()
				errorsMu.Unlock()
				c.recordCollectorRun(ctx, snapshotID, collector.Name(), ctx.Err())
				return
			default:
			}

			c.runCollector(ctx, collector, snapshotID, result, &errorsMu)
		}(coll)
	}

	wg.Wait()
	c.recordOutcomes(ctx, dueCollectors, result)
	result.FinishedAt = time.Now()

	if result.HasErrors() {
		c.logger.Printf("[coordinator] collection completed with %d errors in %v",
			len(result.Errors), result.FinishedAt.Sub(result.StartedAt))
	} else {
		c.logger.Printf("[coordinator] collection completed successfully in %v",
			result.FinishedAt.Sub(result.StartedAt))
	}

	return result, nil
}

// getDueCollectors returns collectors that are due to run based on their intervals.
// A collector is due if it has never been attempted, or if its interval has elapsed
// since it last ran. After a failure it is retried sooner; see collectorState.wait.
func (c *Coordinator) getDueCollectors(collectors []Collector, now time.Time) []Collector {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var due []Collector
	for _, coll := range collectors {
		st := c.states[coll.Name()]
		if st == nil {
			st = &collectorState{}
		}
		since, wait := st.wait(coll.Interval())

		// Allow for tiny ticker wakeup jitter. A collector that never ran has a
		// zero time here and is always due.
		jitter := min(wait/100, 50*time.Millisecond)
		if now.Sub(since) >= wait-jitter {
			due = append(due, coll)
			c.logger.Printf("[coordinator] collector %s is due (interval=%v, last_run=%v, failures=%d)",
				coll.Name(), coll.Interval(), st.lastRun, st.failures)
		}
	}
	return due
}

// CollectWithTimeout runs collection with a timeout.
func (c *Coordinator) CollectWithTimeout(ctx context.Context, timeout time.Duration) (*CollectionResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.Collect(ctx)
}

// CollectAll runs ALL registered collectors regardless of their intervals.
// This is useful for manual triggers where the user explicitly wants a full snapshot.
// Collectors are run concurrently and partial failures are tracked.
func (c *Coordinator) CollectAll(ctx context.Context) (*CollectionResult, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.cycle:
		defer func() { c.cycle <- struct{}{} }()
	default:
		return nil, ErrCollectionInProgress
	}
	c.mu.RLock()
	collectors := append([]Collector(nil), c.collectors...)
	c.mu.RUnlock()

	result := &CollectionResult{
		StartedAt: time.Now(),
		Errors:    make(map[string]error),
	}

	if len(collectors) == 0 {
		result.FinishedAt = time.Now()
		return result, nil
	}

	c.logger.Printf("[coordinator] running all %d collectors (forced)", len(collectors))

	// Get PostgreSQL version for snapshot metadata
	pgVersion, err := c.pgClient.GetVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting PostgreSQL version: %w", err)
	}

	// Get stats reset time
	statsReset, _ := c.pgClient.GetStatsResetTime(ctx)

	// Create a new snapshot
	snapshot := &models.Snapshot{
		InstanceID: c.instanceID,
		CapturedAt: result.StartedAt,
		PGVersion:  pgVersion,
		StatsReset: statsReset,
	}

	snapshotID, err := c.storage.CreateSnapshot(ctx, snapshot)
	if err != nil {
		metrics.RecordSnapshot(false)
		return nil, fmt.Errorf("creating snapshot: %w", err)
	}
	metrics.RecordSnapshot(true)
	result.SnapshotID = snapshotID

	c.logger.Printf("[coordinator] created snapshot %d for instance %d", snapshotID, c.instanceID)

	// Run all collectors concurrently
	var wg sync.WaitGroup
	var errorsMu sync.Mutex

	for _, coll := range collectors {
		wg.Add(1)
		go func(collector Collector) {
			defer wg.Done()

			select {
			case <-ctx.Done():
				errorsMu.Lock()
				result.Errors[collector.Name()] = ctx.Err()
				errorsMu.Unlock()
				c.recordCollectorRun(ctx, snapshotID, collector.Name(), ctx.Err())
				return
			default:
			}

			c.runCollector(ctx, collector, snapshotID, result, &errorsMu)
		}(coll)
	}

	wg.Wait()
	c.recordOutcomes(ctx, collectors, result)
	result.FinishedAt = time.Now()

	if result.HasErrors() {
		c.logger.Printf("[coordinator] collection completed with %d errors in %v",
			len(result.Errors), result.FinishedAt.Sub(result.StartedAt))
	} else {
		c.logger.Printf("[coordinator] collection completed successfully in %v",
			result.FinishedAt.Sub(result.StartedAt))
	}

	return result, nil
}

// RunCollector runs a specific collector by name.
func (c *Coordinator) RunCollector(ctx context.Context, name string, snapshotID int64) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.cycle:
	}
	defer func() { c.cycle <- struct{}{} }()
	c.mu.RLock()
	var target Collector
	for _, collector := range c.collectors {
		if collector.Name() == name {
			target = collector
			break
		}
	}
	c.mu.RUnlock()
	if target == nil {
		return fmt.Errorf("collector not found: %s", name)
	}
	result := &CollectionResult{StartedAt: time.Now(), Errors: make(map[string]error)}
	var errorsMu sync.Mutex
	c.runCollector(ctx, target, snapshotID, result, &errorsMu)
	c.recordOutcomes(ctx, []Collector{target}, result)
	return result.Errors[name]
}

// GetLatestSnapshot returns the most recent snapshot for the instance.
func (c *Coordinator) GetLatestSnapshot(ctx context.Context) (*models.Snapshot, error) {
	return c.storage.GetLatestSnapshot(ctx, c.instanceID)
}

// GetOrCreateSnapshot gets the latest snapshot or creates a new one if none exists
// or if the latest is older than maxAge.
func (c *Coordinator) GetOrCreateSnapshot(ctx context.Context, maxAge time.Duration) (int64, error) {
	latest, err := c.storage.GetLatestSnapshot(ctx, c.instanceID)
	if err != nil {
		return 0, fmt.Errorf("getting latest snapshot: %w", err)
	}

	// If we have a recent snapshot, return its ID
	if latest != nil && time.Since(latest.CapturedAt) < maxAge {
		return latest.ID, nil
	}

	// Create a new snapshot
	pgVersion, _ := c.pgClient.GetVersion(ctx)
	statsReset, _ := c.pgClient.GetStatsResetTime(ctx)

	snapshot := &models.Snapshot{
		InstanceID: c.instanceID,
		CapturedAt: time.Now(),
		PGVersion:  pgVersion,
		StatsReset: statsReset,
	}

	id, err := c.storage.CreateSnapshot(ctx, snapshot)
	metrics.RecordSnapshot(err == nil)
	return id, err
}

// CollectorIntervals returns a map of collector names to their intervals.
func (c *Coordinator) CollectorIntervals() map[string]time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()

	intervals := make(map[string]time.Duration)
	for _, collector := range c.collectors {
		intervals[collector.Name()] = collector.Interval()
	}
	return intervals
}

// MinInterval returns the minimum interval among all registered collectors.
// This is useful for determining how often the scheduler should check for due collectors.
// Returns 0 if no collectors are registered.
func (c *Coordinator) MinInterval() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if len(c.collectors) == 0 {
		return 0
	}

	minInterval := c.collectors[0].Interval()
	for _, coll := range c.collectors[1:] {
		if interval := coll.Interval(); interval < minInterval {
			minInterval = interval
		}
	}
	return minInterval
}

// CollectError represents an error from a specific collector.
type CollectError struct {
	CollectorName string
	Err           error
}

func (e *CollectError) Error() string {
	return fmt.Sprintf("collector %s: %v", e.CollectorName, e.Err)
}

func (e *CollectError) Unwrap() error {
	return e.Err
}

// MultiError represents multiple collection errors.
type MultiError struct {
	Errors []error
}

func (e *MultiError) Error() string {
	if len(e.Errors) == 0 {
		return "no errors"
	}
	if len(e.Errors) == 1 {
		return e.Errors[0].Error()
	}
	return fmt.Sprintf("%d errors: %v", len(e.Errors), e.Errors)
}

func (e *MultiError) Unwrap() []error {
	return e.Errors
}

// Is reports whether any error in the chain matches target.
func (e *MultiError) Is(target error) bool {
	for _, err := range e.Errors {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

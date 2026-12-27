package scheduler_test

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elqsar/pganalyzer/internal/analyzer"
	"github.com/elqsar/pganalyzer/internal/collector"
	"github.com/elqsar/pganalyzer/internal/config"
	"github.com/elqsar/pganalyzer/internal/models"
	"github.com/elqsar/pganalyzer/internal/scheduler"
	"github.com/elqsar/pganalyzer/internal/suggester"
)

var errNotConnected = errors.New("not connected")

// mockStorage implements all storage interfaces needed for testing.
type mockStorage struct {
	mu               sync.RWMutex
	snapshots        []models.Snapshot
	queryStats       map[int64][]models.QueryStat
	suggestions      []models.Suggestion
	purgedCount      int64
	nextSnapshotID   int64
	nextSuggestionID int64
}

func (m *mockStorage) snapshotCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.snapshots)
}

func newMockStorage() *mockStorage {
	return &mockStorage{
		queryStats:       make(map[int64][]models.QueryStat),
		nextSnapshotID:   1,
		nextSuggestionID: 1,
	}
}

// Close implements sqlite.Storage
func (m *mockStorage) Close() error { return nil }

// Instance operations
func (m *mockStorage) GetInstance(ctx context.Context, id int64) (*models.Instance, error) {
	return nil, nil
}
func (m *mockStorage) GetInstanceByName(ctx context.Context, name string) (*models.Instance, error) {
	return nil, nil
}
func (m *mockStorage) CreateInstance(ctx context.Context, inst *models.Instance) (int64, error) {
	return 1, nil
}
func (m *mockStorage) GetOrCreateInstance(ctx context.Context, inst *models.Instance) (int64, error) {
	return 1, nil
}
func (m *mockStorage) ListInstances(ctx context.Context) ([]models.Instance, error) {
	return nil, nil
}

// Snapshot operations
func (m *mockStorage) CreateSnapshot(ctx context.Context, snap *models.Snapshot) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap.ID = m.nextSnapshotID
	m.nextSnapshotID++
	m.snapshots = append(m.snapshots, *snap)
	return snap.ID, nil
}

func (m *mockStorage) GetSnapshotByID(ctx context.Context, id int64) (*models.Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.snapshots {
		if m.snapshots[i].ID == id {
			copy := m.snapshots[i]
			return &copy, nil
		}
	}
	return nil, nil
}

func (m *mockStorage) GetLatestSnapshot(ctx context.Context, instanceID int64) (*models.Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.snapshots) == 0 {
		return nil, nil
	}
	copy := m.snapshots[len(m.snapshots)-1]
	return &copy, nil
}

func (m *mockStorage) GetLatestSnapshotWithCollector(ctx context.Context, instanceID int64, collector string, notAfter time.Time) (*models.Snapshot, error) {
	return m.GetLatestSnapshot(ctx, instanceID)
}

func (m *mockStorage) RecordCollectorRun(ctx context.Context, snapshotID int64, collector, status string, at time.Time, errMsg string) error {
	return nil
}

func (m *mockStorage) GetSnapshotCollectors(ctx context.Context, snapshotID int64) ([]models.SnapshotCollector, error) {
	return nil, nil
}

func (m *mockStorage) ListSnapshots(ctx context.Context, instanceID int64, limit int) ([]models.Snapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]models.Snapshot(nil), m.snapshots...), nil
}

func (m *mockStorage) UpdateSnapshotCacheHitRatio(ctx context.Context, snapshotID int64, ratio float64) error {
	return nil
}

// Query stats operations
func (m *mockStorage) SaveQueryStats(ctx context.Context, snapshotID int64, stats []models.QueryStat) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queryStats[snapshotID] = append([]models.QueryStat(nil), stats...)
	return nil
}

func (m *mockStorage) GetQueryStats(ctx context.Context, snapshotID int64) ([]models.QueryStat, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]models.QueryStat(nil), m.queryStats[snapshotID]...), nil
}

func (m *mockStorage) GetQueryStatsDelta(ctx context.Context, fromSnapshotID, toSnapshotID int64) ([]models.QueryStatDelta, error) {
	return nil, nil
}

// Table stats operations
func (m *mockStorage) SaveTableStats(ctx context.Context, snapshotID int64, stats []models.TableStat) error {
	return nil
}

func (m *mockStorage) GetTableStats(ctx context.Context, snapshotID int64) ([]models.TableStat, error) {
	return nil, nil
}

// Index stats operations
func (m *mockStorage) SaveIndexStats(ctx context.Context, snapshotID int64, stats []models.IndexStat) error {
	return nil
}

func (m *mockStorage) GetIndexStats(ctx context.Context, snapshotID int64) ([]models.IndexStat, error) {
	return nil, nil
}

// Bloat stats operations
func (m *mockStorage) SaveBloatStats(ctx context.Context, snapshotID int64, stats []models.BloatInfo) error {
	return nil
}

func (m *mockStorage) GetBloatStats(ctx context.Context, snapshotID int64) ([]models.BloatInfo, error) {
	return nil, nil
}

// Suggestion operations
func (m *mockStorage) UpsertSuggestion(ctx context.Context, sug *models.Suggestion) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	sug.ID = m.nextSuggestionID
	m.nextSuggestionID++
	sug.Status = models.StatusActive
	m.suggestions = append(m.suggestions, *sug)
	return nil
}

func (m *mockStorage) GetSuggestionsByStatus(ctx context.Context, instanceID int64, status string) ([]models.Suggestion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filtered []models.Suggestion
	for _, sug := range m.suggestions {
		if sug.Status == status {
			filtered = append(filtered, sug)
		}
	}
	return filtered, nil
}

func (m *mockStorage) GetSuggestionByID(ctx context.Context, id int64) (*models.Suggestion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.suggestions {
		if m.suggestions[i].ID == id {
			copy := m.suggestions[i]
			return &copy, nil
		}
	}
	return nil, nil
}

func (m *mockStorage) DismissSuggestion(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.suggestions {
		if m.suggestions[i].ID == id && m.suggestions[i].Status == models.StatusActive {
			m.suggestions[i].Status = models.StatusDismissed
		}
	}
	return nil
}

func (m *mockStorage) UndismissSuggestion(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.suggestions {
		if m.suggestions[i].ID == id && m.suggestions[i].Status == models.StatusDismissed {
			m.suggestions[i].Status = models.StatusActive
			m.suggestions[i].DismissedAt = nil
		}
	}
	return nil
}

func (m *mockStorage) ResolveSuggestion(ctx context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.suggestions {
		if m.suggestions[i].ID == id {
			m.suggestions[i].Status = models.StatusResolved
		}
	}
	return nil
}

func (m *mockStorage) PurgeOldSuggestions(ctx context.Context, retention time.Duration) (int64, error) {
	return 0, nil
}

// Explain plan operations
func (m *mockStorage) SaveExplainPlan(ctx context.Context, plan *models.ExplainPlan) (int64, error) {
	return 1, nil
}

func (m *mockStorage) GetExplainPlan(ctx context.Context, queryID int64) (*models.ExplainPlan, error) {
	return nil, nil
}

// Connection activity operations
func (m *mockStorage) SaveConnectionActivity(ctx context.Context, snapshotID int64, activity *models.ConnectionActivity) error {
	return nil
}

func (m *mockStorage) GetConnectionActivity(ctx context.Context, snapshotID int64) (*models.ConnectionActivity, error) {
	return nil, nil
}

// Long running queries operations
func (m *mockStorage) SaveLongRunningQueries(ctx context.Context, snapshotID int64, queries []models.LongRunningQuery) error {
	return nil
}

func (m *mockStorage) GetLongRunningQueries(ctx context.Context, snapshotID int64) ([]models.LongRunningQuery, error) {
	return nil, nil
}

// Idle in transaction operations
func (m *mockStorage) SaveIdleInTransaction(ctx context.Context, snapshotID int64, idle []models.IdleInTransaction) error {
	return nil
}

func (m *mockStorage) GetIdleInTransaction(ctx context.Context, snapshotID int64) ([]models.IdleInTransaction, error) {
	return nil, nil
}

// Lock stats operations
func (m *mockStorage) SaveLockStats(ctx context.Context, snapshotID int64, stats *models.LockStats) error {
	return nil
}

func (m *mockStorage) GetLockStats(ctx context.Context, snapshotID int64) (*models.LockStats, error) {
	return nil, nil
}

// Blocked queries operations
func (m *mockStorage) SaveBlockedQueries(ctx context.Context, snapshotID int64, queries []models.BlockedQuery) error {
	return nil
}

func (m *mockStorage) GetBlockedQueries(ctx context.Context, snapshotID int64) ([]models.BlockedQuery, error) {
	return nil, nil
}

// Extended database stats operations
func (m *mockStorage) SaveExtendedDatabaseStats(ctx context.Context, snapshotID int64, stats *models.ExtendedDatabaseStats) error {
	return nil
}

func (m *mockStorage) SaveQueryPlans(ctx context.Context, snapshotID int64, report *models.QueryPlanReport) error {
	return nil
}

func (m *mockStorage) GetQueryPlans(ctx context.Context, snapshotID int64) (*models.QueryPlanReport, error) {
	return nil, nil
}

func (m *mockStorage) PurgeOldExplainPlans(ctx context.Context, retention time.Duration) (int64, error) {
	return 0, nil
}

func (m *mockStorage) SaveOutageRisk(ctx context.Context, snapshotID int64, risk *models.OutageRisk) error {
	return nil
}

func (m *mockStorage) GetOutageRisk(ctx context.Context, snapshotID int64) (*models.OutageRisk, error) {
	return nil, nil
}

func (m *mockStorage) SaveServerSettings(ctx context.Context, snapshotID int64, settings *models.ServerSettings) error {
	return nil
}

func (m *mockStorage) GetServerSettings(ctx context.Context, snapshotID int64) (*models.ServerSettings, error) {
	return nil, nil
}

func (m *mockStorage) RecordSize(ctx context.Context, instanceID int64, at time.Time, clusterBytes int64) error {
	return nil
}

func (m *mockStorage) GetSizeHistory(ctx context.Context, instanceID int64, since time.Time) ([]models.SizeSample, error) {
	return nil, nil
}

func (m *mockStorage) PurgeOldSizeHistory(ctx context.Context, retention time.Duration) (int64, error) {
	return 0, nil
}

func (m *mockStorage) GetConnectionPeak(ctx context.Context, instanceID int64, since, until time.Time) (*models.ConnectionPeak, error) {
	return nil, nil
}

func (m *mockStorage) GetExtendedDatabaseStats(ctx context.Context, snapshotID int64) (*models.ExtendedDatabaseStats, error) {
	return nil, nil
}

// Maintenance operations
func (m *mockStorage) PurgeOldSnapshots(ctx context.Context, retention time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.purgedCount++
	return m.purgedCount, nil
}
func (m *mockStorage) PurgeOldQueryHistory(ctx context.Context, retention time.Duration) (int64, error) {
	return 0, nil
}
func (m *mockStorage) GetQueryHistory(ctx context.Context, instanceID, queryID int64, from, to time.Time, limit, offset int) ([]models.QueryHistorySample, error) {
	return nil, nil
}

// Current state operations (for dashboard)
func (m *mockStorage) SaveCurrentConnectionActivity(ctx context.Context, instanceID int64, activity *models.ConnectionActivity) error {
	return nil
}
func (m *mockStorage) GetCurrentConnectionActivity(ctx context.Context, instanceID int64) (*models.ConnectionActivity, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentLockStats(ctx context.Context, instanceID int64, stats *models.LockStats) error {
	return nil
}
func (m *mockStorage) GetCurrentLockStats(ctx context.Context, instanceID int64) (*models.LockStats, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentDatabaseStats(ctx context.Context, instanceID int64, stats *models.ExtendedDatabaseStats, cacheHitRatio *float64) error {
	return nil
}
func (m *mockStorage) GetCurrentDatabaseStats(ctx context.Context, instanceID int64) (*models.ExtendedDatabaseStats, *float64, error) {
	return nil, nil, nil
}
func (m *mockStorage) SaveCurrentLongRunningQueries(ctx context.Context, instanceID int64, queries []models.LongRunningQuery) error {
	return nil
}
func (m *mockStorage) GetCurrentLongRunningQueries(ctx context.Context, instanceID int64) ([]models.LongRunningQuery, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentIdleInTransaction(ctx context.Context, instanceID int64, idle []models.IdleInTransaction) error {
	return nil
}
func (m *mockStorage) GetCurrentIdleInTransaction(ctx context.Context, instanceID int64) ([]models.IdleInTransaction, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentBlockedQueries(ctx context.Context, instanceID int64, queries []models.BlockedQuery) error {
	return nil
}
func (m *mockStorage) GetCurrentBlockedQueries(ctx context.Context, instanceID int64) ([]models.BlockedQuery, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentQueryStats(ctx context.Context, instanceID int64, stats []models.QueryStat) error {
	return nil
}
func (m *mockStorage) GetCurrentQueryStats(ctx context.Context, instanceID int64) ([]models.QueryStat, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentTableStats(ctx context.Context, instanceID int64, stats []models.TableStat) error {
	return nil
}
func (m *mockStorage) GetCurrentTableStats(ctx context.Context, instanceID int64) ([]models.TableStat, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentIndexStats(ctx context.Context, instanceID int64, stats []models.IndexStat) error {
	return nil
}
func (m *mockStorage) GetCurrentIndexStats(ctx context.Context, instanceID int64) ([]models.IndexStat, error) {
	return nil, nil
}
func (m *mockStorage) SaveCurrentBloatStats(ctx context.Context, instanceID int64, stats []models.BloatInfo) error {
	return nil
}
func (m *mockStorage) GetCurrentBloatStats(ctx context.Context, instanceID int64) ([]models.BloatInfo, error) {
	return nil, nil
}

// mockPGClient implements the postgres.Client interface for testing.
type mockPGClient struct {
	connected    bool
	version      string
	statsReset   *time.Time
	queryStats   []models.QueryStat
	collectCount atomic.Int64
}

func newMockPGClient() *mockPGClient {
	return &mockPGClient{
		connected: true,
		version:   "PostgreSQL 16.0",
	}
}

func (m *mockPGClient) Connect(ctx context.Context) error {
	m.connected = true
	return nil
}

func (m *mockPGClient) Close() error {
	m.connected = false
	return nil
}

func (m *mockPGClient) Ping(ctx context.Context) error {
	if !m.connected {
		return errNotConnected
	}
	return nil
}

func (m *mockPGClient) GetVersion(ctx context.Context) (string, error) {
	return m.version, nil
}

func (m *mockPGClient) GetStatsResetTime(ctx context.Context) (*time.Time, error) {
	return m.statsReset, nil
}

func (m *mockPGClient) GetStatStatements(ctx context.Context) ([]models.QueryStat, error) {
	m.collectCount.Add(1)
	return m.queryStats, nil
}

func (m *mockPGClient) GetStatTables(ctx context.Context) ([]models.TableStat, error) {
	return nil, nil
}

func (m *mockPGClient) GetStatIndexes(ctx context.Context) ([]models.IndexStat, error) {
	return nil, nil
}

func (m *mockPGClient) GetDatabaseStats(ctx context.Context) (*models.DatabaseStats, error) {
	return &models.DatabaseStats{CacheHitRatio: 99.0}, nil
}

func (m *mockPGClient) GetTableBloat(ctx context.Context) ([]models.BloatInfo, error) {
	return nil, nil
}

func (m *mockPGClient) GetIndexDetails(ctx context.Context) ([]models.IndexDetail, error) {
	return nil, nil
}

func (m *mockPGClient) Explain(ctx context.Context, query string, analyze bool) (*models.ExplainPlan, error) {
	return nil, nil
}

func (m *mockPGClient) ExplainWithParams(ctx context.Context, query string, params []any, analyze bool) (*models.ExplainPlan, error) {
	return nil, nil
}

// Operational stats methods
func (m *mockPGClient) ExplainGeneric(ctx context.Context, query string) (*models.ExplainPlan, error) {
	return &models.ExplainPlan{}, nil
}

func (m *mockPGClient) GetOutageRisk(ctx context.Context) (*models.OutageRisk, error) {
	return &models.OutageRisk{}, nil
}

func (m *mockPGClient) GetServerSettings(ctx context.Context) (*models.ServerSettings, error) {
	return &models.ServerSettings{}, nil
}

func (m *mockPGClient) CheckSetup(ctx context.Context) (*models.SetupReport, error) {
	return &models.SetupReport{}, nil
}

func (m *mockPGClient) GetConnectionActivity(ctx context.Context) (*models.ConnectionActivity, error) {
	return nil, nil
}

func (m *mockPGClient) GetLongRunningQueries(ctx context.Context, thresholdSeconds float64) ([]models.LongRunningQuery, error) {
	return nil, nil
}

func (m *mockPGClient) GetIdleInTransaction(ctx context.Context, thresholdSeconds float64) ([]models.IdleInTransaction, error) {
	return nil, nil
}

func (m *mockPGClient) GetLockStats(ctx context.Context) (*models.LockStats, error) {
	return nil, nil
}

func (m *mockPGClient) GetBlockedQueries(ctx context.Context) ([]models.BlockedQuery, error) {
	return nil, nil
}

func (m *mockPGClient) GetExtendedDatabaseStats(ctx context.Context) (*models.ExtendedDatabaseStats, error) {
	return nil, nil
}

// mockCollector is a simple collector for testing.
type mockCollector struct {
	name         string
	interval     time.Duration
	collectCount atomic.Int64
	shouldFail   bool
	// block, when set, runs inside Collect.
	block func(ctx context.Context) error
}

func (m *mockCollector) Name() string {
	return m.name
}

func (m *mockCollector) Interval() time.Duration {
	return m.interval
}

func (m *mockCollector) Collect(ctx context.Context, snapshotID int64) error {
	m.collectCount.Add(1)
	if m.block != nil {
		return m.block(ctx)
	}
	if m.shouldFail {
		return context.DeadlineExceeded
	}
	return nil
}

// Test helper to create a scheduler with mocks
func createTestScheduler(t *testing.T) (*scheduler.Scheduler, *mockStorage) {
	t.Helper()
	return createTestSchedulerWith(t, &mockCollector{
		name:     "test_collector",
		interval: 100 * time.Millisecond, // short, for testing
	})
}

func createTestSchedulerWith(t *testing.T, coll *mockCollector) (*scheduler.Scheduler, *mockStorage) {
	t.Helper()

	storage := newMockStorage()
	pgClient := newMockPGClient()
	logger := log.New(os.Stdout, "[test] ", 0)

	coord := collector.NewCoordinator(collector.CoordinatorConfig{
		PGClient:   pgClient,
		Storage:    storage,
		InstanceID: 1,
		Logger:     logger,
	})

	coord.RegisterCollector(coll)

	analyzerInst := analyzer.NewMainAnalyzer(storage, nil)
	suggesterInst := suggester.NewSuggester(storage, nil, logger)

	schedConfig := &config.SchedulerConfig{
		SnapshotInterval: config.Duration(100 * time.Millisecond),
		AnalysisInterval: config.Duration(200 * time.Millisecond),
	}

	retentionConfig := &config.RetentionConfig{
		Snapshots: config.Duration(24 * time.Hour),
	}

	sched, err := scheduler.NewScheduler(scheduler.Config{
		SchedulerConfig: schedConfig,
		RetentionConfig: retentionConfig,
		Coordinator:     coord,
		Analyzer:        analyzerInst,
		Suggester:       suggesterInst,
		Storage:         storage,
		InstanceID:      1,
		Logger:          logger,
	})
	if err != nil {
		t.Fatalf("Failed to create scheduler: %v", err)
	}

	return sched, storage
}

func TestNewScheduler_RequiredFields(t *testing.T) {
	logger := log.New(os.Stdout, "", 0)
	storage := newMockStorage()
	pgClient := newMockPGClient()

	coord := collector.NewCoordinator(collector.CoordinatorConfig{
		PGClient:   pgClient,
		Storage:    storage,
		InstanceID: 1,
	})

	analyzerInst := analyzer.NewMainAnalyzer(storage, nil)
	suggesterInst := suggester.NewSuggester(storage, nil, logger)

	tests := []struct {
		name    string
		config  scheduler.Config
		wantErr bool
	}{
		{
			name:    "missing coordinator",
			config:  scheduler.Config{Analyzer: analyzerInst, Suggester: suggesterInst, Storage: storage},
			wantErr: true,
		},
		{
			name:    "missing analyzer",
			config:  scheduler.Config{Coordinator: coord, Suggester: suggesterInst, Storage: storage},
			wantErr: true,
		},
		{
			name:    "missing suggester",
			config:  scheduler.Config{Coordinator: coord, Analyzer: analyzerInst, Storage: storage},
			wantErr: true,
		},
		{
			name:    "missing storage",
			config:  scheduler.Config{Coordinator: coord, Analyzer: analyzerInst, Suggester: suggesterInst},
			wantErr: true,
		},
		{
			name: "all required fields",
			config: scheduler.Config{
				Coordinator: coord,
				Analyzer:    analyzerInst,
				Suggester:   suggesterInst,
				Storage:     storage,
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := scheduler.NewScheduler(tt.config)
			if (err != nil) != tt.wantErr {
				t.Errorf("NewScheduler() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestScheduler_StartStop(t *testing.T) {
	sched, _ := createTestScheduler(t)

	// Should not be running initially
	if sched.IsRunning() {
		t.Error("Scheduler should not be running initially")
	}

	// Start the scheduler
	ctx := context.Background()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	if !sched.IsRunning() {
		t.Error("Scheduler should be running after Start()")
	}

	// Starting again should fail
	if err := sched.Start(ctx); err == nil {
		t.Error("Start() should fail when already running")
	}

	// Give it a moment to run
	time.Sleep(50 * time.Millisecond)

	// Stop the scheduler
	if err := sched.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}

	if sched.IsRunning() {
		t.Error("Scheduler should not be running after Stop()")
	}

	// Stopping again should fail
	if err := sched.Stop(); err == nil {
		t.Error("Stop() should fail when not running")
	}
}

func TestScheduler_CollectionLoop(t *testing.T) {
	sched, storage := createTestScheduler(t)

	ctx := context.Background()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// Wait for a few collection cycles
	time.Sleep(350 * time.Millisecond)

	if err := sched.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}

	// Should have created at least 1 snapshot
	// Note: Multiple collection cycles may reuse the same snapshot (within 1 minute window)
	// which is the expected behavior to avoid fragmented data
	if storage.snapshotCount() < 1 {
		t.Errorf("Expected at least 1 snapshot, got %d", storage.snapshotCount())
	}
}

func TestScheduler_TriggerSnapshot(t *testing.T) {
	sched, storage := createTestScheduler(t)

	ctx := context.Background()

	// Trigger snapshot without starting scheduler
	result, err := sched.TriggerSnapshot(ctx)
	if err != nil {
		t.Fatalf("TriggerSnapshot() error = %v", err)
	}

	if result == nil {
		t.Fatal("TriggerSnapshot() result is nil")
	}

	if result.CollectionResult == nil {
		t.Error("CollectionResult is nil")
	}

	if result.CollectionResult.SnapshotID == 0 {
		t.Error("SnapshotID should not be 0")
	}

	if result.Duration == 0 {
		t.Error("Duration should not be 0")
	}

	// Verify snapshot was created
	if storage.snapshotCount() != 1 {
		t.Errorf("Expected 1 snapshot, got %d", storage.snapshotCount())
	}
}

type blockingCollector struct {
	name     string
	interval time.Duration
	started  chan struct{}
	canceled chan struct{}
}

func (b *blockingCollector) Name() string            { return b.name }
func (b *blockingCollector) Interval() time.Duration { return b.interval }
func (b *blockingCollector) Collect(ctx context.Context, snapshotID int64) error {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case b.canceled <- struct{}{}:
	default:
	}
	return ctx.Err()
}

func TestScheduler_StopCancelsInFlightJobsAndContextUpdatesIsRunning(t *testing.T) {
	logger := log.New(os.Stdout, "", 0)
	storage := newMockStorage()
	pgClient := newMockPGClient()
	coord := collector.NewCoordinator(collector.CoordinatorConfig{
		PGClient:   pgClient,
		Storage:    storage,
		InstanceID: 1,
		Logger:     logger,
	})
	bc := &blockingCollector{
		name:     "slow",
		interval: time.Hour,
		started:  make(chan struct{}, 1),
		canceled: make(chan struct{}, 1),
	}
	coord.RegisterCollector(bc)

	sched, err := scheduler.NewScheduler(scheduler.Config{
		SchedulerConfig: &config.SchedulerConfig{
			SnapshotInterval: config.Duration(time.Hour),
			AnalysisInterval: config.Duration(time.Hour),
		},
		Coordinator: coord,
		Analyzer:    analyzer.NewMainAnalyzer(storage, nil),
		Suggester:   suggester.NewSuggester(storage, nil, logger),
		Storage:     storage,
		InstanceID:  1,
		Logger:      logger,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Start with an uncancellable background context; Stop() must cancel the
	// child context so the blocking collector exits immediately.
	if err := sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-bc.started

	if err := sched.StopWithTimeout(2 * time.Second); err != nil {
		t.Fatalf("StopWithTimeout() failed (in-flight job not cancelled): %v", err)
	}
	select {
	case <-bc.canceled:
	default:
		t.Error("expected blocking collector context to be cancelled by Stop()")
	}
	if sched.IsRunning() {
		t.Error("IsRunning() should be false after Stop()")
	}
}

func TestScheduler_NoOpCollectionDoesNotMarkHealthy(t *testing.T) {
	logger := log.New(os.Stdout, "", 0)
	storage := newMockStorage()
	pgClient := newMockPGClient()
	// Coordinator with zero collectors -> Collect() returns SnapshotID=0, no error (no-op).
	coord := collector.NewCoordinator(collector.CoordinatorConfig{
		PGClient:   pgClient,
		Storage:    storage,
		InstanceID: 1,
		Logger:     logger,
	})
	sched, err := scheduler.NewScheduler(scheduler.Config{
		SchedulerConfig: &config.SchedulerConfig{
			SnapshotInterval: config.Duration(50 * time.Millisecond),
			AnalysisInterval: config.Duration(time.Hour),
		},
		Coordinator: coord,
		Analyzer:    analyzer.NewMainAnalyzer(storage, nil),
		Suggester:   suggester.NewSuggester(storage, nil, logger),
		Storage:     storage,
		InstanceID:  1,
		Logger:      logger,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	if err := sched.Stop(); err != nil {
		t.Fatal(err)
	}

	if status := sched.CollectionStatus(); !status.LastSuccess.IsZero() {
		t.Fatalf("no-op collection advanced LastSuccess to %v, want zero", status.LastSuccess)
	}
	if h := sched.GetHealth(); h.TotalCollections != 0 {
		t.Fatalf("TotalCollections = %d, want 0 for no-op ticks", h.TotalCollections)
	}
}

// A failing slow collector is not retried on every tick, and does not hide that
// the others work.
func TestScheduler_OneFailingCollector(t *testing.T) {
	logger := log.New(os.Stdout, "", 0)
	storage := newMockStorage()
	coord := collector.NewCoordinator(collector.CoordinatorConfig{
		PGClient: newMockPGClient(), Storage: storage, InstanceID: 1, Logger: logger,
	})
	good := &mockCollector{name: "good", interval: 50 * time.Millisecond}
	bad := &mockCollector{name: "bad", interval: time.Hour, shouldFail: true}
	coord.RegisterCollectors(good, bad)
	sched, err := scheduler.NewScheduler(scheduler.Config{
		SchedulerConfig: &config.SchedulerConfig{
			SnapshotInterval: config.Duration(50 * time.Millisecond),
			AnalysisInterval: config.Duration(time.Hour),
		},
		Coordinator: coord,
		Analyzer:    analyzer.NewMainAnalyzer(storage, nil),
		Suggester:   suggester.NewSuggester(storage, nil, logger),
		Storage:     storage,
		InstanceID:  1,
		Logger:      logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); good.collectCount.Load() < 4 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if err := sched.Stop(); err != nil {
		t.Fatal(err)
	}

	if n := good.collectCount.Load(); n < 4 {
		t.Fatalf("good collector ran %d times, want at least 4", n)
	}
	if n := bad.collectCount.Load(); n != 1 {
		t.Errorf("failing hourly collector ran %d times, want 1 before its first retry", n)
	}
	status := sched.CollectionStatus()
	if status.LastSuccess.IsZero() {
		t.Error("LastSuccess is zero although a collector succeeded")
	}
	if len(status.Failing) != 1 || status.Failing[0].Name != "bad" || status.Failing[0].Error == "" {
		t.Errorf("Failing = %+v, want only bad with its error", status.Failing)
	}
}

func TestScheduler_TriggerSnapshot_SequentialCalls(t *testing.T) {
	sched, storage := createTestScheduler(t)

	ctx := context.Background()

	// First trigger should succeed
	result1, err := sched.TriggerSnapshot(ctx)
	if err != nil {
		t.Fatalf("First TriggerSnapshot() error = %v", err)
	}
	if result1.CollectionResult.SnapshotID == 0 {
		t.Error("First trigger should create snapshot")
	}

	// Second trigger should also succeed (sequential, not concurrent)
	result2, err := sched.TriggerSnapshot(ctx)
	if err != nil {
		t.Fatalf("Second TriggerSnapshot() error = %v", err)
	}
	if result2.CollectionResult.SnapshotID == 0 {
		t.Error("Second trigger should create snapshot")
	}

	// Should have 2 snapshots
	if storage.snapshotCount() != 2 {
		t.Errorf("Expected 2 snapshots, got %d", storage.snapshotCount())
	}
}

func TestScheduler_GetHealth(t *testing.T) {
	sched, _ := createTestScheduler(t)

	// Initial health status
	health := sched.GetHealth()
	if health == nil {
		t.Fatal("GetHealth() returned nil")
	}

	if health.IsRunning {
		t.Error("IsRunning should be false initially")
	}

	if health.TotalCollections != 0 {
		t.Error("TotalCollections should be 0 initially")
	}

	// Start and let it run
	ctx := context.Background()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	time.Sleep(250 * time.Millisecond)

	health = sched.GetHealth()
	if !health.IsRunning {
		t.Error("IsRunning should be true after Start()")
	}

	if health.TotalCollections == 0 {
		t.Error("TotalCollections should be > 0 after running")
	}

	if health.LastCollectionTime.IsZero() {
		t.Error("LastCollectionTime should not be zero")
	}

	if err := sched.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestScheduler_GracefulShutdown(t *testing.T) {
	sched, _ := createTestScheduler(t)

	ctx := context.Background()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	// Stop should complete within timeout
	start := time.Now()
	if err := sched.StopWithTimeout(5 * time.Second); err != nil {
		t.Fatalf("StopWithTimeout() error = %v", err)
	}
	duration := time.Since(start)

	if duration > 2*time.Second {
		t.Errorf("Stop took too long: %v", duration)
	}
}

func TestScheduler_ContextCancellation(t *testing.T) {
	sched, _ := createTestScheduler(t)

	ctx, cancel := context.WithCancel(context.Background())

	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	// Cancel context
	cancel()

	// Give loops time to notice cancellation
	time.Sleep(100 * time.Millisecond)

	// Stop should still work
	if err := sched.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestScheduler_MaintenanceRuns(t *testing.T) {
	// This test uses a shorter maintenance interval for testing
	storage := newMockStorage()
	pgClient := newMockPGClient()
	logger := log.New(os.Stdout, "[test] ", 0)

	coord := collector.NewCoordinator(collector.CoordinatorConfig{
		PGClient:   pgClient,
		Storage:    storage,
		InstanceID: 1,
		Logger:     logger,
	})

	coord.RegisterCollector(&mockCollector{
		name:     "test_collector",
		interval: time.Minute,
	})

	analyzerInst := analyzer.NewMainAnalyzer(storage, nil)
	suggesterInst := suggester.NewSuggester(storage, nil, logger)

	schedConfig := &config.SchedulerConfig{
		SnapshotInterval: config.Duration(50 * time.Millisecond),
		AnalysisInterval: config.Duration(100 * time.Millisecond),
	}

	retentionConfig := &config.RetentionConfig{
		Snapshots: config.Duration(1 * time.Hour),
	}

	sched, err := scheduler.NewScheduler(scheduler.Config{
		SchedulerConfig: schedConfig,
		RetentionConfig: retentionConfig,
		Coordinator:     coord,
		Analyzer:        analyzerInst,
		Suggester:       suggesterInst,
		Storage:         storage,
		InstanceID:      1,
		Logger:          logger,
	})
	if err != nil {
		t.Fatalf("Failed to create scheduler: %v", err)
	}

	ctx := context.Background()
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// Just verify scheduler runs without panics
	time.Sleep(100 * time.Millisecond)

	if err := sched.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func TestHealthSnapshot_Fields(t *testing.T) {
	sched, _ := createTestScheduler(t)

	// Trigger a snapshot to populate health data
	ctx := context.Background()
	_, err := sched.TriggerSnapshot(ctx)
	if err != nil {
		t.Fatalf("TriggerSnapshot() error = %v", err)
	}

	health := sched.GetHealth()

	// Verify health fields are populated after trigger
	if health.TotalCollections != 1 {
		t.Errorf("TotalCollections = %d, want 1", health.TotalCollections)
	}

	if health.LastCollectionDuration == 0 {
		t.Error("LastCollectionDuration should not be 0")
	}
}

func TestScheduler_RestartAfterStop(t *testing.T) {
	sched, storage := createTestScheduler(t)
	ctx := context.Background()

	// Start scheduler
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("First Start() error = %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	// Stop scheduler
	if err := sched.Stop(); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}

	// Should have at least 1 snapshot after first run
	if storage.snapshotCount() < 1 {
		t.Errorf("Expected at least 1 snapshot after first run, got %d", storage.snapshotCount())
	}

	// Start again
	if err := sched.Start(ctx); err != nil {
		t.Fatalf("Second Start() error = %v", err)
	}

	time.Sleep(150 * time.Millisecond)

	// Stop again
	if err := sched.Stop(); err != nil {
		t.Fatalf("Second Stop() error = %v", err)
	}

	// Should still have at least 1 snapshot
	// Note: Snapshots may be reused within 1-minute window, so count might not increase
	if storage.snapshotCount() < 1 {
		t.Errorf("Expected at least 1 snapshot after restart, got %d", storage.snapshotCount())
	}
}

// The request that asked for a manual snapshot ends when the browser
// disconnects; the snapshot must finish anyway.
func TestScheduler_TriggerSnapshot_SurvivesCallerCancel(t *testing.T) {
	ctx, disconnect := context.WithCancel(context.Background())
	coll := &mockCollector{name: "slow", interval: time.Hour, block: func(collectCtx context.Context) error {
		disconnect()
		select {
		case <-collectCtx.Done():
			return collectCtx.Err()
		case <-time.After(100 * time.Millisecond):
			return nil
		}
	}}
	sched, _ := createTestSchedulerWith(t, coll)

	result, err := sched.TriggerSnapshot(ctx)
	if err != nil {
		t.Fatalf("TriggerSnapshot() error = %v", err)
	}
	if result.CollectionResult.HasErrors() || result.AnalysisError != "" || result.AnalysisResult == nil {
		t.Errorf("snapshot did not finish: collection errors %v, analysis error %q",
			result.CollectionResult.Errors, result.AnalysisError)
	}
}

func TestScheduler_TriggerSnapshot_EndsWithScheduler(t *testing.T) {
	type manualKey struct{}
	started := make(chan struct{})
	coll := &mockCollector{name: "stuck", interval: time.Hour, block: func(ctx context.Context) error {
		if ctx.Value(manualKey{}) == nil {
			return nil // a scheduled run
		}
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}
	sched, _ := createTestSchedulerWith(t, coll)
	runCtx, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	if err := sched.Start(runCtx); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			// A scheduled run may be in progress just after the start.
			_, err := sched.TriggerSnapshot(context.WithValue(context.Background(), manualKey{}, true))
			if !errors.Is(err, collector.ErrCollectionInProgress) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	<-started
	shutdown()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("manual snapshot kept running after the scheduler stopped")
	}
}

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elqsar/pganalyzer/internal/models"

	_ "modernc.org/sqlite"
)

func sqliteDSN(dbPath, params string) string {
	if strings.Contains(dbPath, "?") {
		return dbPath + "&" + params
	}
	return dbPath + "?" + params
}

// utcTime normalizes a timestamp to UTC and strips the monotonic clock reading
// so modernc.org/sqlite serializes consistent, lexicographically comparable text.
func utcTime(t time.Time) time.Time {
	return t.UTC().Round(0)
}

func utcTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return utcTime(*t)
}

// Storage defines the interface for pganalyzer storage operations.
type Storage interface {
	// Close closes the database connection.
	Close() error

	// Instance operations
	GetInstance(ctx context.Context, id int64) (*models.Instance, error)
	GetInstanceByName(ctx context.Context, name string) (*models.Instance, error)
	CreateInstance(ctx context.Context, inst *models.Instance) (int64, error)
	GetOrCreateInstance(ctx context.Context, inst *models.Instance) (int64, error)
	ListInstances(ctx context.Context) ([]models.Instance, error)

	// Snapshot operations
	CreateSnapshot(ctx context.Context, snap *models.Snapshot) (int64, error)
	GetSnapshotByID(ctx context.Context, id int64) (*models.Snapshot, error)
	GetLatestSnapshot(ctx context.Context, instanceID int64) (*models.Snapshot, error)
	ListSnapshots(ctx context.Context, instanceID int64, limit int) ([]models.Snapshot, error)
	UpdateSnapshotCacheHitRatio(ctx context.Context, snapshotID int64, ratio float64) error

	// Snapshot coverage operations
	RecordCollectorRun(ctx context.Context, snapshotID int64, collector, status string, at time.Time, errMsg string) error
	GetLatestSnapshotWithCollector(ctx context.Context, instanceID int64, collector string, notAfter time.Time) (*models.Snapshot, error)
	GetSnapshotCollectors(ctx context.Context, snapshotID int64) ([]models.SnapshotCollector, error)

	// Query stats operations
	SaveQueryStats(ctx context.Context, snapshotID int64, stats []models.QueryStat) error
	GetQueryStats(ctx context.Context, snapshotID int64) ([]models.QueryStat, error)
	GetQueryStatsDelta(ctx context.Context, fromSnapshotID, toSnapshotID int64) ([]models.QueryStatDelta, error)
	GetQueryHistory(ctx context.Context, instanceID, queryID int64, from, to time.Time, limit, offset int) ([]models.QueryHistorySample, error)
	PurgeOldQueryHistory(ctx context.Context, retention time.Duration) (int64, error)

	// Table stats operations
	SaveTableStats(ctx context.Context, snapshotID int64, stats []models.TableStat) error
	GetTableStats(ctx context.Context, snapshotID int64) ([]models.TableStat, error)

	// Index stats operations
	SaveIndexStats(ctx context.Context, snapshotID int64, stats []models.IndexStat) error
	GetIndexStats(ctx context.Context, snapshotID int64) ([]models.IndexStat, error)

	// Bloat stats operations
	SaveBloatStats(ctx context.Context, snapshotID int64, stats []models.BloatInfo) error
	GetBloatStats(ctx context.Context, snapshotID int64) ([]models.BloatInfo, error)

	// Connection activity operations
	SaveConnectionActivity(ctx context.Context, snapshotID int64, activity *models.ConnectionActivity) error
	GetConnectionActivity(ctx context.Context, snapshotID int64) (*models.ConnectionActivity, error)

	// Long running queries operations
	SaveLongRunningQueries(ctx context.Context, snapshotID int64, queries []models.LongRunningQuery) error
	GetLongRunningQueries(ctx context.Context, snapshotID int64) ([]models.LongRunningQuery, error)

	// Idle in transaction operations
	SaveIdleInTransaction(ctx context.Context, snapshotID int64, idle []models.IdleInTransaction) error
	GetIdleInTransaction(ctx context.Context, snapshotID int64) ([]models.IdleInTransaction, error)

	// Lock stats operations
	SaveLockStats(ctx context.Context, snapshotID int64, stats *models.LockStats) error
	GetLockStats(ctx context.Context, snapshotID int64) (*models.LockStats, error)

	// Blocked queries operations
	SaveBlockedQueries(ctx context.Context, snapshotID int64, queries []models.BlockedQuery) error
	GetBlockedQueries(ctx context.Context, snapshotID int64) ([]models.BlockedQuery, error)

	// Extended database stats operations
	SaveExtendedDatabaseStats(ctx context.Context, snapshotID int64, stats *models.ExtendedDatabaseStats) error
	GetExtendedDatabaseStats(ctx context.Context, snapshotID int64) (*models.ExtendedDatabaseStats, error)

	// Query plan operations
	SaveQueryPlans(ctx context.Context, snapshotID int64, report *models.QueryPlanReport) error
	GetQueryPlans(ctx context.Context, snapshotID int64) (*models.QueryPlanReport, error)
	PurgeOldExplainPlans(ctx context.Context, retention time.Duration) (int64, error)

	// Outage risk operations
	SaveOutageRisk(ctx context.Context, snapshotID int64, risk *models.OutageRisk) error
	GetOutageRisk(ctx context.Context, snapshotID int64) (*models.OutageRisk, error)
	RecordSize(ctx context.Context, instanceID int64, at time.Time, clusterBytes int64) error
	GetSizeHistory(ctx context.Context, instanceID int64, since time.Time) ([]models.SizeSample, error)
	PurgeOldSizeHistory(ctx context.Context, retention time.Duration) (int64, error)
	GetConnectionPeak(ctx context.Context, instanceID int64, since, until time.Time) (*models.ConnectionPeak, error)

	// Server settings operations
	SaveServerSettings(ctx context.Context, snapshotID int64, settings *models.ServerSettings) error
	GetServerSettings(ctx context.Context, snapshotID int64) (*models.ServerSettings, error)

	// Suggestion operations
	UpsertSuggestion(ctx context.Context, sug *models.Suggestion) error
	GetSuggestionsByStatus(ctx context.Context, instanceID int64, status string) ([]models.Suggestion, error)
	GetSuggestionByID(ctx context.Context, id int64) (*models.Suggestion, error)
	DismissSuggestion(ctx context.Context, id int64) error
	UndismissSuggestion(ctx context.Context, id int64) error
	ResolveSuggestion(ctx context.Context, id int64) error
	PurgeOldSuggestions(ctx context.Context, retention time.Duration) (int64, error)

	// Explain plan operations
	SaveExplainPlan(ctx context.Context, plan *models.ExplainPlan) (int64, error)
	GetExplainPlan(ctx context.Context, queryID int64) (*models.ExplainPlan, error)

	// Maintenance operations
	PurgeOldSnapshots(ctx context.Context, retention time.Duration) (int64, error)

	// Current state operations (for dashboard - always up-to-date)
	SaveCurrentConnectionActivity(ctx context.Context, instanceID int64, activity *models.ConnectionActivity) error
	GetCurrentConnectionActivity(ctx context.Context, instanceID int64) (*models.ConnectionActivity, error)

	SaveCurrentLockStats(ctx context.Context, instanceID int64, stats *models.LockStats) error
	GetCurrentLockStats(ctx context.Context, instanceID int64) (*models.LockStats, error)

	SaveCurrentDatabaseStats(ctx context.Context, instanceID int64, stats *models.ExtendedDatabaseStats, cacheHitRatio *float64) error
	GetCurrentDatabaseStats(ctx context.Context, instanceID int64) (*models.ExtendedDatabaseStats, *float64, error)

	SaveCurrentLongRunningQueries(ctx context.Context, instanceID int64, queries []models.LongRunningQuery) error
	GetCurrentLongRunningQueries(ctx context.Context, instanceID int64) ([]models.LongRunningQuery, error)

	SaveCurrentIdleInTransaction(ctx context.Context, instanceID int64, idle []models.IdleInTransaction) error
	GetCurrentIdleInTransaction(ctx context.Context, instanceID int64) ([]models.IdleInTransaction, error)

	SaveCurrentBlockedQueries(ctx context.Context, instanceID int64, queries []models.BlockedQuery) error
	GetCurrentBlockedQueries(ctx context.Context, instanceID int64) ([]models.BlockedQuery, error)

	SaveCurrentQueryStats(ctx context.Context, instanceID int64, stats []models.QueryStat) error
	GetCurrentQueryStats(ctx context.Context, instanceID int64) ([]models.QueryStat, error)

	SaveCurrentTableStats(ctx context.Context, instanceID int64, stats []models.TableStat) error
	GetCurrentTableStats(ctx context.Context, instanceID int64) ([]models.TableStat, error)

	SaveCurrentIndexStats(ctx context.Context, instanceID int64, stats []models.IndexStat) error
	GetCurrentIndexStats(ctx context.Context, instanceID int64) ([]models.IndexStat, error)

	SaveCurrentBloatStats(ctx context.Context, instanceID int64, stats []models.BloatInfo) error
	GetCurrentBloatStats(ctx context.Context, instanceID int64) ([]models.BloatInfo, error)
}

// SQLiteStorage implements Storage using SQLite.
// Uses separate connections for reads and writes to allow concurrent access in WAL mode.
type SQLiteStorage struct {
	writeDB *sql.DB // Single connection for writes
	readDB  *sql.DB // Multiple connections for concurrent reads
}

// NewStorage creates a new SQLite storage instance.
func NewStorage(dbPath string) (*SQLiteStorage, error) {
	// Handle in-memory database specially
	// Each :memory: connection creates a separate database, so we need shared cache
	// or use the same connection for both read and write
	isMemory := dbPath == ":memory:" || dbPath == ""

	if isMemory {
		return newMemoryStorage()
	}

	return newFileStorage(dbPath)
}

// newMemoryStorage creates an in-memory storage instance.
// Uses a single connection since :memory: databases are not shared between connections.
func newMemoryStorage() (*SQLiteStorage, error) {
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(ON)")
	if err != nil {
		return nil, fmt.Errorf("opening memory database: %w", err)
	}

	// Single connection for in-memory database
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("pinging memory database: %w", err)
	}

	ctx := context.Background()
	if err := Migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("running migrations: %w", err)
	}

	// Use same connection for both read and write in memory mode
	return &SQLiteStorage{writeDB: db, readDB: db}, nil
}

// newFileStorage creates a file-based storage instance with separate read/write connections.
func newFileStorage(dbPath string) (*SQLiteStorage, error) {
	// Ensure directory exists
	dir := filepath.Dir(dbPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("creating database directory: %w", err)
		}
	}

	// Open write connection (single connection for serialized writes with IMMEDIATE
	// transactions so read-then-write transactions respect busy_timeout).
	writeDB, err := sql.Open("sqlite", sqliteDSN(dbPath, "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_txlock=immediate"))
	if err != nil {
		return nil, fmt.Errorf("opening write database: %w", err)
	}

	// Configure write connection pool - single writer
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	writeDB.SetConnMaxLifetime(0)

	// Test write connection
	if err := writeDB.Ping(); err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("pinging write database: %w", err)
	}

	// Run migrations on write connection
	ctx := context.Background()
	if err := Migrate(ctx, writeDB); err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("running migrations: %w", err)
	}

	// Open read connection pool (multiple connections for concurrent reads).
	// WAL mode is persistent on the file after writeDB sets it; query_only(ON)
	// enforces read-only connections without taking WAL write locks on connect.
	readDB, err := sql.Open("sqlite", sqliteDSN(dbPath, "_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=query_only(ON)"))
	if err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("opening read database: %w", err)
	}

	// Configure read connection pool - allow concurrent readers
	readDB.SetMaxOpenConns(10)
	readDB.SetMaxIdleConns(5)
	readDB.SetConnMaxLifetime(0)

	// Test read connection
	if err := readDB.Ping(); err != nil {
		writeDB.Close()
		readDB.Close()
		return nil, fmt.Errorf("pinging read database: %w", err)
	}

	return &SQLiteStorage{writeDB: writeDB, readDB: readDB}, nil
}

// Close closes the database connections.
func (s *SQLiteStorage) Close() error {
	var errs []error

	// If readDB and writeDB are the same (in-memory mode), only close once
	if s.readDB == s.writeDB {
		if err := s.writeDB.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing db: %w", err))
		}
	} else {
		if err := s.readDB.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing read db: %w", err))
		}
		if err := s.writeDB.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing write db: %w", err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("close errors: %v", errs)
	}
	return nil
}

// DB returns the write database connection for advanced use cases.
func (s *SQLiteStorage) DB() *sql.DB {
	return s.writeDB
}

// ReadDB returns the read database connection for advanced use cases.
func (s *SQLiteStorage) ReadDB() *sql.DB {
	return s.readDB
}

// =============================================================================
// Instance Operations
// =============================================================================

// GetInstance retrieves an instance by ID.
func (s *SQLiteStorage) GetInstance(ctx context.Context, id int64) (*models.Instance, error) {
	var inst models.Instance
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, name, host, port, database, created_at
		FROM instances WHERE id = ?
	`, id).Scan(&inst.ID, &inst.Name, &inst.Host, &inst.Port, &inst.Database, &inst.CreatedAt)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting instance: %w", err)
	}

	return &inst, nil
}

// GetInstanceByName retrieves an instance by name.
func (s *SQLiteStorage) GetInstanceByName(ctx context.Context, name string) (*models.Instance, error) {
	var inst models.Instance
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, name, host, port, database, created_at
		FROM instances WHERE name = ?
	`, name).Scan(&inst.ID, &inst.Name, &inst.Host, &inst.Port, &inst.Database, &inst.CreatedAt)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting instance by name: %w", err)
	}

	return &inst, nil
}

// CreateInstance creates a new instance and returns its ID.
func (s *SQLiteStorage) CreateInstance(ctx context.Context, inst *models.Instance) (int64, error) {
	result, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO instances (name, host, port, database)
		VALUES (?, ?, ?, ?)
	`, inst.Name, inst.Host, inst.Port, inst.Database)

	if err != nil {
		return 0, fmt.Errorf("creating instance: %w", err)
	}

	return result.LastInsertId()
}

// GetOrCreateInstance gets an existing instance by host/port/database or creates a new one.
func (s *SQLiteStorage) GetOrCreateInstance(ctx context.Context, inst *models.Instance) (int64, error) {
	var id int64
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id FROM instances
		WHERE host = ? AND port = ? AND database = ?
	`, inst.Host, inst.Port, inst.Database).Scan(&id)

	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("checking existing instance: %w", err)
	}

	return s.CreateInstance(ctx, inst)
}

// ListInstances returns all instances.
func (s *SQLiteStorage) ListInstances(ctx context.Context) ([]models.Instance, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, name, host, port, database, created_at
		FROM instances ORDER BY name
	`)
	if err != nil {
		return nil, fmt.Errorf("listing instances: %w", err)
	}
	defer rows.Close()

	var instances []models.Instance
	for rows.Next() {
		var inst models.Instance
		if err := rows.Scan(&inst.ID, &inst.Name, &inst.Host, &inst.Port, &inst.Database, &inst.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning instance: %w", err)
		}
		instances = append(instances, inst)
	}

	return instances, rows.Err()
}

// =============================================================================
// Snapshot Operations
// =============================================================================

// CreateSnapshot creates a new snapshot and returns its ID.
func (s *SQLiteStorage) CreateSnapshot(ctx context.Context, snap *models.Snapshot) (int64, error) {
	// Normalize to UTC without monotonic suffix so TEXT comparisons remain valid
	// across timezones and DST transitions.
	capturedAt := utcTime(snap.CapturedAt)
	result, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO snapshots (instance_id, captured_at, pg_version, stats_reset, cache_hit_ratio)
		VALUES (?, ?, ?, ?, ?)
	`, snap.InstanceID, capturedAt, snap.PGVersion, utcTimePtr(snap.StatsReset), snap.CacheHitRatio)

	if err != nil {
		return 0, fmt.Errorf("creating snapshot: %w", err)
	}

	return result.LastInsertId()
}

// GetSnapshotByID retrieves a snapshot by ID.
func (s *SQLiteStorage) GetSnapshotByID(ctx context.Context, id int64) (*models.Snapshot, error) {
	var snap models.Snapshot
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, instance_id, captured_at, pg_version, stats_reset, cache_hit_ratio, created_at
		FROM snapshots WHERE id = ?
	`, id).Scan(&snap.ID, &snap.InstanceID, &snap.CapturedAt, &snap.PGVersion, &snap.StatsReset, &snap.CacheHitRatio, &snap.CreatedAt)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting snapshot: %w", err)
	}

	return &snap, nil
}

// GetLatestSnapshot retrieves the most recent snapshot for an instance.
func (s *SQLiteStorage) GetLatestSnapshot(ctx context.Context, instanceID int64) (*models.Snapshot, error) {
	var snap models.Snapshot
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, instance_id, captured_at, pg_version, stats_reset, cache_hit_ratio, created_at
		FROM snapshots
		WHERE instance_id = ?
		ORDER BY captured_at DESC
		LIMIT 1
	`, instanceID).Scan(&snap.ID, &snap.InstanceID, &snap.CapturedAt, &snap.PGVersion, &snap.StatsReset, &snap.CacheHitRatio, &snap.CreatedAt)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting latest snapshot: %w", err)
	}

	return &snap, nil
}

// RecordCollectorRun records the outcome of a single collector for a snapshot.
// This is what lets analysis tell "collected and clean" apart from "never collected":
// collectors run on intervals from 30s to 1h while snapshots are cut roughly every
// minute, so any given snapshot only carries the domains that were due at the time.
func (s *SQLiteStorage) RecordCollectorRun(ctx context.Context, snapshotID int64, collector, status string, at time.Time, errMsg string) error {
	var errValue any
	if errMsg != "" {
		errValue = errMsg
	}

	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO snapshot_collectors (snapshot_id, collector, status, collected_at, error)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(snapshot_id, collector) DO UPDATE SET
			status = excluded.status,
			collected_at = excluded.collected_at,
			error = excluded.error
	`, snapshotID, collector, status, utcTime(at), errValue)
	if err != nil {
		return fmt.Errorf("recording collector run: %w", err)
	}

	return nil
}

// GetLatestSnapshotWithCollector returns the most recent snapshot for the instance
// that the named collector successfully contributed to. A non-zero notAfter bounds
// the search, so analysing a historical snapshot does not pull in newer data.
// Returns nil (no error) when the collector has never succeeded for this instance.
func (s *SQLiteStorage) GetLatestSnapshotWithCollector(ctx context.Context, instanceID int64, collector string, notAfter time.Time) (*models.Snapshot, error) {
	query := `
		SELECT s.id, s.instance_id, s.captured_at, s.pg_version, s.stats_reset, s.cache_hit_ratio, s.created_at
		FROM snapshots s
		JOIN snapshot_collectors sc ON sc.snapshot_id = s.id
		WHERE s.instance_id = ? AND sc.collector = ? AND sc.status = ?
	`
	args := []any{instanceID, collector, models.CollectorStatusSuccess}
	if !notAfter.IsZero() {
		query += " AND s.captured_at <= ?"
		args = append(args, utcTime(notAfter))
	}
	query += " ORDER BY s.captured_at DESC LIMIT 1"

	var snap models.Snapshot
	err := s.readDB.QueryRowContext(ctx, query, args...).Scan(
		&snap.ID, &snap.InstanceID, &snap.CapturedAt, &snap.PGVersion,
		&snap.StatsReset, &snap.CacheHitRatio, &snap.CreatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting latest snapshot with collector %s: %w", collector, err)
	}

	return &snap, nil
}

// GetSnapshotCollectors returns the recorded collector outcomes for a snapshot.
func (s *SQLiteStorage) GetSnapshotCollectors(ctx context.Context, snapshotID int64) ([]models.SnapshotCollector, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT snapshot_id, collector, status, collected_at, COALESCE(error, '')
		FROM snapshot_collectors
		WHERE snapshot_id = ?
		ORDER BY collector
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying snapshot collectors: %w", err)
	}
	defer rows.Close()

	var result []models.SnapshotCollector
	for rows.Next() {
		var sc models.SnapshotCollector
		if err := rows.Scan(&sc.SnapshotID, &sc.Collector, &sc.Status, &sc.CollectedAt, &sc.Error); err != nil {
			return nil, fmt.Errorf("scanning snapshot collector: %w", err)
		}
		result = append(result, sc)
	}

	return result, rows.Err()
}

// ListSnapshots returns snapshots for an instance, ordered by capture time descending.
func (s *SQLiteStorage) ListSnapshots(ctx context.Context, instanceID int64, limit int) ([]models.Snapshot, error) {
	if limit <= 0 {
		limit = 100
	}

	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, instance_id, captured_at, pg_version, stats_reset, cache_hit_ratio, created_at
		FROM snapshots
		WHERE instance_id = ?
		ORDER BY captured_at DESC
		LIMIT ?
	`, instanceID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing snapshots: %w", err)
	}
	defer rows.Close()

	var snapshots []models.Snapshot
	for rows.Next() {
		var snap models.Snapshot
		if err := rows.Scan(&snap.ID, &snap.InstanceID, &snap.CapturedAt, &snap.PGVersion, &snap.StatsReset, &snap.CacheHitRatio, &snap.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning snapshot: %w", err)
		}
		snapshots = append(snapshots, snap)
	}

	return snapshots, rows.Err()
}

// UpdateSnapshotCacheHitRatio updates the cache hit ratio for a snapshot.
func (s *SQLiteStorage) UpdateSnapshotCacheHitRatio(ctx context.Context, snapshotID int64, ratio float64) error {
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE snapshots SET cache_hit_ratio = ? WHERE id = ?
	`, ratio, snapshotID)

	if err != nil {
		return fmt.Errorf("updating snapshot cache hit ratio: %w", err)
	}

	return nil
}

// =============================================================================
// Query Stats Operations
// =============================================================================

// SaveQueryStats saves query statistics for a snapshot.
func (s *SQLiteStorage) SaveQueryStats(ctx context.Context, snapshotID int64, stats []models.QueryStat) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	var instanceID int64
	if err := tx.QueryRowContext(ctx, `SELECT instance_id FROM snapshots WHERE id = ?`, snapshotID).Scan(&instanceID); err != nil {
		return fmt.Errorf("getting query snapshot instance: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM query_stats WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing query stats: %w", err)
	}
	sampledAt := utcTime(time.Now())

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO query_stats (
			snapshot_id, queryid, query, calls, total_exec_time, mean_exec_time,
			min_exec_time, max_exec_time, rows, shared_blks_hit, shared_blks_read,
			plans, total_plan_time
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()
	history, err := newHistoryWriter(ctx, tx, instanceID, sampledAt)
	if err != nil {
		return err
	}
	defer history.close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			snapshotID, stat.QueryID, stat.Query, stat.Calls, stat.TotalExecTime, stat.MeanExecTime,
			stat.MinExecTime, stat.MaxExecTime, stat.Rows, stat.SharedBlksHit, stat.SharedBlksRead,
			stat.Plans, stat.TotalPlanTime,
		)
		if err != nil {
			return fmt.Errorf("inserting query stat: %w", err)
		}
		if err := history.add(ctx, &stat); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// GetQueryStats retrieves query statistics for a snapshot.
func (s *SQLiteStorage) GetQueryStats(ctx context.Context, snapshotID int64) ([]models.QueryStat, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, snapshot_id, queryid, query, calls, total_exec_time, mean_exec_time,
			min_exec_time, max_exec_time, rows, shared_blks_hit, shared_blks_read,
			plans, total_plan_time
		FROM query_stats
		WHERE snapshot_id = ?
		ORDER BY total_exec_time DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying stats: %w", err)
	}
	defer rows.Close()

	var stats []models.QueryStat
	for rows.Next() {
		var stat models.QueryStat
		err := rows.Scan(
			&stat.ID, &stat.SnapshotID, &stat.QueryID, &stat.Query, &stat.Calls,
			&stat.TotalExecTime, &stat.MeanExecTime, &stat.MinExecTime, &stat.MaxExecTime,
			&stat.Rows, &stat.SharedBlksHit, &stat.SharedBlksRead, &stat.Plans, &stat.TotalPlanTime,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning query stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// GetQueryStatsDelta calculates the difference in query statistics between two snapshots.
// If pg_stat_statements was reset between the snapshots (snapshots.stats_reset changed)
// or any monotonic counter for a query decreased (eviction + re-entry), all five delta
// columns use the post-reset current values together rather than mixing reset and
// non-reset columns.
func (s *SQLiteStorage) GetQueryStatsDelta(ctx context.Context, fromSnapshotID, toSnapshotID int64) ([]models.QueryStatDelta, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		WITH reset_flags AS (
			SELECT
				t.queryid,
				t.query,
				t.calls AS t_calls,
				t.total_exec_time AS t_total,
				COALESCE(t.rows, 0) AS t_rows,
				COALESCE(t.shared_blks_hit, 0) AS t_hit,
				COALESCE(t.shared_blks_read, 0) AS t_read,
				COALESCE(f.calls, 0) AS f_calls,
				COALESCE(f.total_exec_time, 0) AS f_total,
				COALESCE(f.rows, 0) AS f_rows,
				COALESCE(f.shared_blks_hit, 0) AS f_hit,
				COALESCE(f.shared_blks_read, 0) AS f_read,
				(
					(s_to.stats_reset IS NOT NULL AND (s_from.stats_reset IS NULL OR s_to.stats_reset != s_from.stats_reset))
					OR t.calls < COALESCE(f.calls, 0)
					OR t.total_exec_time < COALESCE(f.total_exec_time, 0)
					OR COALESCE(t.rows, 0) < COALESCE(f.rows, 0)
					OR COALESCE(t.shared_blks_hit, 0) < COALESCE(f.shared_blks_hit, 0)
					OR COALESCE(t.shared_blks_read, 0) < COALESCE(f.shared_blks_read, 0)
				) AS was_reset
			FROM query_stats t
			JOIN snapshots s_to ON s_to.id = t.snapshot_id
			LEFT JOIN snapshots s_from ON s_from.id = ?
			LEFT JOIN query_stats f ON t.queryid = f.queryid AND f.snapshot_id = ?
			WHERE t.snapshot_id = ?
		)
		SELECT
			queryid,
			query,
			CASE WHEN was_reset THEN t_calls ELSE t_calls - f_calls END AS delta_calls,
			CASE WHEN was_reset THEN t_total ELSE t_total - f_total END AS delta_total_time,
			CASE WHEN was_reset THEN t_rows ELSE t_rows - f_rows END AS delta_rows,
			CASE WHEN was_reset THEN t_hit ELSE t_hit - f_hit END AS delta_blks_hit,
			CASE WHEN was_reset THEN t_read ELSE t_read - f_read END AS delta_blks_read
		FROM reset_flags
		ORDER BY delta_total_time DESC
	`, fromSnapshotID, fromSnapshotID, toSnapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying delta stats: %w", err)
	}
	defer rows.Close()

	var deltas []models.QueryStatDelta
	for rows.Next() {
		var d models.QueryStatDelta
		var deltaBlksHit, deltaBlksRead int64
		err := rows.Scan(
			&d.QueryID, &d.Query, &d.DeltaCalls, &d.DeltaTotalTime,
			&d.DeltaRows, &deltaBlksHit, &deltaBlksRead,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning delta stat: %w", err)
		}

		d.DeltaBlksHit = deltaBlksHit
		d.DeltaBlksRead = deltaBlksRead
		d.FromSnapshotID = fromSnapshotID
		d.ToSnapshotID = toSnapshotID

		// Calculate derived metrics
		if d.DeltaCalls > 0 {
			d.MeanExecTime = d.DeltaTotalTime / float64(d.DeltaCalls)
			d.AvgRowsPerCall = float64(d.DeltaRows) / float64(d.DeltaCalls)
		}

		totalBlks := deltaBlksHit + deltaBlksRead
		if totalBlks > 0 {
			d.CacheHitRatio = float64(deltaBlksHit) / float64(totalBlks)
		}

		deltas = append(deltas, d)
	}

	return deltas, rows.Err()
}

// =============================================================================
// Table Stats Operations
// =============================================================================

// SaveTableStats saves table statistics for a snapshot.
func (s *SQLiteStorage) SaveTableStats(ctx context.Context, snapshotID int64, stats []models.TableStat) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM table_stats WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing table stats: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO table_stats (
			snapshot_id, schemaname, relname, seq_scan, seq_tup_read, idx_scan,
			idx_tup_fetch, n_live_tup, n_dead_tup, last_vacuum, last_autovacuum,
			last_analyze, table_size, index_size, last_autoanalyze, heap_bytes,
			rel_tuples, n_mod_since_analyze, vacuum_count, autovacuum_count,
			analyze_count, autoanalyze_count, vacuum_trigger, analyze_trigger,
			vacuum_scale_factor, autovacuum_disabled
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			snapshotID, stat.SchemaName, stat.RelName, stat.SeqScan, stat.SeqTupRead,
			stat.IdxScan, stat.IdxTupFetch, stat.NLiveTup, stat.NDeadTup,
			stat.LastVacuum, stat.LastAutovacuum, stat.LastAnalyze,
			stat.TableSize, stat.IndexSize, stat.LastAutoanalyze, stat.HeapBytes,
			stat.RelTuples, stat.NModSinceAnalyze, stat.VacuumCount, stat.AutovacuumCount,
			stat.AnalyzeCount, stat.AutoanalyzeCount, stat.VacuumTrigger, stat.AnalyzeTrigger,
			stat.VacuumScaleFactor, stat.AutovacuumDisabled,
		)
		if err != nil {
			return fmt.Errorf("inserting table stat: %w", err)
		}
	}

	return tx.Commit()
}

// GetTableStats retrieves table statistics for a snapshot.
func (s *SQLiteStorage) GetTableStats(ctx context.Context, snapshotID int64) ([]models.TableStat, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, snapshot_id, schemaname, relname, seq_scan, seq_tup_read, idx_scan,
			idx_tup_fetch, n_live_tup, n_dead_tup, last_vacuum, last_autovacuum,
			last_analyze, table_size, index_size, last_autoanalyze, heap_bytes,
			rel_tuples, n_mod_since_analyze, vacuum_count, autovacuum_count,
			analyze_count, autoanalyze_count, vacuum_trigger, analyze_trigger,
			vacuum_scale_factor, autovacuum_disabled
		FROM table_stats
		WHERE snapshot_id = ?
		ORDER BY table_size DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying table stats: %w", err)
	}
	defer rows.Close()

	var stats []models.TableStat
	for rows.Next() {
		var stat models.TableStat
		err := rows.Scan(
			&stat.ID, &stat.SnapshotID, &stat.SchemaName, &stat.RelName,
			&stat.SeqScan, &stat.SeqTupRead, &stat.IdxScan, &stat.IdxTupFetch,
			&stat.NLiveTup, &stat.NDeadTup, &stat.LastVacuum, &stat.LastAutovacuum,
			&stat.LastAnalyze, &stat.TableSize, &stat.IndexSize, &stat.LastAutoanalyze,
			&stat.HeapBytes, &stat.RelTuples, &stat.NModSinceAnalyze,
			&stat.VacuumCount, &stat.AutovacuumCount, &stat.AnalyzeCount,
			&stat.AutoanalyzeCount, &stat.VacuumTrigger, &stat.AnalyzeTrigger,
			&stat.VacuumScaleFactor, &stat.AutovacuumDisabled,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning table stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// =============================================================================
// Index Stats Operations
// =============================================================================

// SaveIndexStats saves index statistics for a snapshot.
func (s *SQLiteStorage) SaveIndexStats(ctx context.Context, snapshotID int64, stats []models.IndexStat) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM index_stats WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing index stats: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO index_stats (
			snapshot_id, schemaname, relname, indexrelname, idx_scan,
			idx_tup_read, idx_tup_fetch, index_size, is_unique, is_primary,
			access_method, index_def, key_columns, include_columns, expressions,
			predicate, backs_foreign_key, stats_since, is_exclusion, is_partitioned, parent_index
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			snapshotID, stat.SchemaName, stat.RelName, stat.IndexRelName,
			stat.IdxScan, stat.IdxTupRead, stat.IdxTupFetch, stat.IndexSize,
			stat.IsUnique, stat.IsPrimary,
			stat.AccessMethod, stat.IndexDef, stat.KeyColumns, stat.IncludeColumns,
			stat.Expressions, stat.Predicate, stat.BacksForeignKey, utcTimePtr(stat.StatsSince),
			stat.IsExclusion, stat.IsPartitioned, stat.ParentIndex,
		)
		if err != nil {
			return fmt.Errorf("inserting index stat: %w", err)
		}
	}

	return tx.Commit()
}

// GetIndexStats retrieves index statistics for a snapshot.
func (s *SQLiteStorage) GetIndexStats(ctx context.Context, snapshotID int64) ([]models.IndexStat, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, snapshot_id, schemaname, relname, indexrelname, idx_scan,
			idx_tup_read, idx_tup_fetch, index_size, is_unique, is_primary,
			access_method, index_def, key_columns, include_columns, expressions,
			predicate, backs_foreign_key, stats_since, is_exclusion, is_partitioned, parent_index
		FROM index_stats
		WHERE snapshot_id = ?
		ORDER BY index_size DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying index stats: %w", err)
	}
	defer rows.Close()

	var stats []models.IndexStat
	for rows.Next() {
		var stat models.IndexStat
		err := rows.Scan(
			&stat.ID, &stat.SnapshotID, &stat.SchemaName, &stat.RelName,
			&stat.IndexRelName, &stat.IdxScan, &stat.IdxTupRead, &stat.IdxTupFetch,
			&stat.IndexSize, &stat.IsUnique, &stat.IsPrimary,
			&stat.AccessMethod, &stat.IndexDef, &stat.KeyColumns, &stat.IncludeColumns,
			&stat.Expressions, &stat.Predicate, &stat.BacksForeignKey, &stat.StatsSince,
			&stat.IsExclusion, &stat.IsPartitioned, &stat.ParentIndex,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning index stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// =============================================================================
// Bloat Stats Operations
// =============================================================================

// SaveBloatStats saves bloat statistics for a snapshot.
func (s *SQLiteStorage) SaveBloatStats(ctx context.Context, snapshotID int64, stats []models.BloatInfo) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM bloat_stats WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing bloat stats: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO bloat_stats (
			snapshot_id, schemaname, relname, n_dead_tup, n_live_tup, bloat_percent,
			heap_bytes, dead_tuple_bytes, free_bytes, measurement_source, measured_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			snapshotID, stat.SchemaName, stat.RelName,
			stat.NDeadTup, stat.NLiveTup, stat.BloatPercent, stat.HeapBytes,
			stat.DeadTupleBytes, stat.FreeBytes, stat.MeasurementSource, utcTimePtr(stat.MeasuredAt),
		)
		if err != nil {
			return fmt.Errorf("inserting bloat stat: %w", err)
		}
	}

	return tx.Commit()
}

// GetBloatStats retrieves bloat statistics for a snapshot.
func (s *SQLiteStorage) GetBloatStats(ctx context.Context, snapshotID int64) ([]models.BloatInfo, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT schemaname, relname, n_dead_tup, n_live_tup, bloat_percent,
			heap_bytes, dead_tuple_bytes, free_bytes, measurement_source, measured_at
		FROM bloat_stats
		WHERE snapshot_id = ?
		ORDER BY bloat_percent DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying bloat stats: %w", err)
	}
	defer rows.Close()

	var stats []models.BloatInfo
	for rows.Next() {
		var stat models.BloatInfo
		err := rows.Scan(
			&stat.SchemaName, &stat.RelName,
			&stat.NDeadTup, &stat.NLiveTup, &stat.BloatPercent, &stat.HeapBytes,
			&stat.DeadTupleBytes, &stat.FreeBytes, &stat.MeasurementSource, &stat.MeasuredAt,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning bloat stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// =============================================================================
// Connection Activity Operations
// =============================================================================

// SaveConnectionActivity saves connection activity for a snapshot.
func (s *SQLiteStorage) SaveConnectionActivity(ctx context.Context, snapshotID int64, activity *models.ConnectionActivity) error {
	if activity == nil {
		return nil
	}

	err := s.replaceSnapshotRow(ctx, "connection_activity", snapshotID, `
		INSERT INTO connection_activity (
			snapshot_id, active_count, idle_count, idle_in_tx_count, idle_in_tx_aborted,
			waiting_count, total_connections, max_connections
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, snapshotID, activity.ActiveCount, activity.IdleCount, activity.IdleInTxCount,
		activity.IdleInTxAborted, activity.WaitingCount, activity.TotalConnections, activity.MaxConnections)

	if err != nil {
		return fmt.Errorf("saving connection activity: %w", err)
	}

	return nil
}

// GetConnectionActivity retrieves connection activity for a snapshot.
func (s *SQLiteStorage) GetConnectionActivity(ctx context.Context, snapshotID int64) (*models.ConnectionActivity, error) {
	var activity models.ConnectionActivity
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, snapshot_id, active_count, idle_count, idle_in_tx_count, idle_in_tx_aborted,
			waiting_count, total_connections, max_connections
		FROM connection_activity
		WHERE snapshot_id = ?
	`, snapshotID).Scan(
		&activity.ID, &activity.SnapshotID, &activity.ActiveCount, &activity.IdleCount,
		&activity.IdleInTxCount, &activity.IdleInTxAborted, &activity.WaitingCount,
		&activity.TotalConnections, &activity.MaxConnections,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting connection activity: %w", err)
	}

	return &activity, nil
}

// =============================================================================
// Long Running Queries Operations
// =============================================================================

// SaveLongRunningQueries saves long running queries for a snapshot.
func (s *SQLiteStorage) SaveLongRunningQueries(ctx context.Context, snapshotID int64, queries []models.LongRunningQuery) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM long_running_queries WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing long running queries: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO long_running_queries (
			snapshot_id, pid, usename, datname, query, state,
			wait_event_type, wait_event, query_start, duration_seconds
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, q := range queries {
		_, err := stmt.ExecContext(ctx,
			snapshotID, q.PID, q.Username, q.DatabaseName, q.Query, q.State,
			q.WaitEventType, q.WaitEvent, q.QueryStart, q.DurationSeconds,
		)
		if err != nil {
			return fmt.Errorf("inserting long running query: %w", err)
		}
	}

	return tx.Commit()
}

// GetLongRunningQueries retrieves long running queries for a snapshot.
func (s *SQLiteStorage) GetLongRunningQueries(ctx context.Context, snapshotID int64) ([]models.LongRunningQuery, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, snapshot_id, pid, usename, datname, query, state,
			wait_event_type, wait_event, query_start, duration_seconds
		FROM long_running_queries
		WHERE snapshot_id = ?
		ORDER BY duration_seconds DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying long running queries: %w", err)
	}
	defer rows.Close()

	var queries []models.LongRunningQuery
	for rows.Next() {
		var q models.LongRunningQuery
		err := rows.Scan(
			&q.ID, &q.SnapshotID, &q.PID, &q.Username, &q.DatabaseName,
			&q.Query, &q.State, &q.WaitEventType, &q.WaitEvent,
			&q.QueryStart, &q.DurationSeconds,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning long running query: %w", err)
		}
		queries = append(queries, q)
	}

	return queries, rows.Err()
}

// =============================================================================
// Idle In Transaction Operations
// =============================================================================

// SaveIdleInTransaction saves idle in transaction connections for a snapshot.
func (s *SQLiteStorage) SaveIdleInTransaction(ctx context.Context, snapshotID int64, idle []models.IdleInTransaction) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM idle_in_transaction WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing idle transactions: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO idle_in_transaction (
			snapshot_id, pid, usename, datname, state,
			xact_start, duration_seconds, query
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, i := range idle {
		_, err := stmt.ExecContext(ctx,
			snapshotID, i.PID, i.Username, i.DatabaseName, i.State,
			i.XactStart, i.DurationSeconds, i.Query,
		)
		if err != nil {
			return fmt.Errorf("inserting idle in transaction: %w", err)
		}
	}

	return tx.Commit()
}

// GetIdleInTransaction retrieves idle in transaction connections for a snapshot.
func (s *SQLiteStorage) GetIdleInTransaction(ctx context.Context, snapshotID int64) ([]models.IdleInTransaction, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, snapshot_id, pid, usename, datname, state,
			xact_start, duration_seconds, query
		FROM idle_in_transaction
		WHERE snapshot_id = ?
		ORDER BY duration_seconds DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying idle in transaction: %w", err)
	}
	defer rows.Close()

	var idle []models.IdleInTransaction
	for rows.Next() {
		var i models.IdleInTransaction
		err := rows.Scan(
			&i.ID, &i.SnapshotID, &i.PID, &i.Username, &i.DatabaseName,
			&i.State, &i.XactStart, &i.DurationSeconds, &i.Query,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning idle in transaction: %w", err)
		}
		idle = append(idle, i)
	}

	return idle, rows.Err()
}

// =============================================================================
// Lock Stats Operations
// =============================================================================

// SaveLockStats saves lock statistics for a snapshot.
func (s *SQLiteStorage) SaveLockStats(ctx context.Context, snapshotID int64, stats *models.LockStats) error {
	if stats == nil {
		return nil
	}

	err := s.replaceSnapshotRow(ctx, "lock_stats", snapshotID, `
		INSERT INTO lock_stats (
			snapshot_id, total_locks, granted_locks, waiting_locks,
			access_share_locks, row_exclusive_locks, exclusive_locks
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`, snapshotID, stats.TotalLocks, stats.GrantedLocks, stats.WaitingLocks,
		stats.AccessShareLocks, stats.RowExclusiveLocks, stats.ExclusiveLocks)

	if err != nil {
		return fmt.Errorf("saving lock stats: %w", err)
	}

	return nil
}

// GetLockStats retrieves lock statistics for a snapshot.
func (s *SQLiteStorage) GetLockStats(ctx context.Context, snapshotID int64) (*models.LockStats, error) {
	var stats models.LockStats
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, snapshot_id, total_locks, granted_locks, waiting_locks,
			access_share_locks, row_exclusive_locks, exclusive_locks
		FROM lock_stats
		WHERE snapshot_id = ?
	`, snapshotID).Scan(
		&stats.ID, &stats.SnapshotID, &stats.TotalLocks, &stats.GrantedLocks,
		&stats.WaitingLocks, &stats.AccessShareLocks, &stats.RowExclusiveLocks,
		&stats.ExclusiveLocks,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting lock stats: %w", err)
	}

	return &stats, nil
}

// =============================================================================
// Blocked Queries Operations
// =============================================================================

// SaveBlockedQueries saves blocked queries for a snapshot.
func (s *SQLiteStorage) SaveBlockedQueries(ctx context.Context, snapshotID int64, queries []models.BlockedQuery) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM blocked_queries WHERE snapshot_id = ?`, snapshotID); err != nil {
		return fmt.Errorf("replacing blocked queries: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO blocked_queries (
			snapshot_id, blocked_pid, blocked_user, blocked_query, blocked_start,
			wait_duration_seconds, blocking_pid, blocking_user, blocking_query,
			lock_type, lock_mode, relation
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, q := range queries {
		_, err := stmt.ExecContext(ctx,
			snapshotID, q.BlockedPID, q.BlockedUser, q.BlockedQuery, q.BlockedStart,
			q.WaitDuration, q.BlockingPID, q.BlockingUser, q.BlockingQuery,
			q.LockType, q.LockMode, q.Relation,
		)
		if err != nil {
			return fmt.Errorf("inserting blocked query: %w", err)
		}
	}

	return tx.Commit()
}

// GetBlockedQueries retrieves blocked queries for a snapshot.
func (s *SQLiteStorage) GetBlockedQueries(ctx context.Context, snapshotID int64) ([]models.BlockedQuery, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, snapshot_id, blocked_pid, blocked_user, blocked_query, blocked_start,
			wait_duration_seconds, blocking_pid, blocking_user, blocking_query,
			lock_type, lock_mode, relation
		FROM blocked_queries
		WHERE snapshot_id = ?
		ORDER BY wait_duration_seconds DESC
	`, snapshotID)
	if err != nil {
		return nil, fmt.Errorf("querying blocked queries: %w", err)
	}
	defer rows.Close()

	var queries []models.BlockedQuery
	for rows.Next() {
		var q models.BlockedQuery
		err := rows.Scan(
			&q.ID, &q.SnapshotID, &q.BlockedPID, &q.BlockedUser, &q.BlockedQuery,
			&q.BlockedStart, &q.WaitDuration, &q.BlockingPID, &q.BlockingUser,
			&q.BlockingQuery, &q.LockType, &q.LockMode, &q.Relation,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning blocked query: %w", err)
		}
		queries = append(queries, q)
	}

	return queries, rows.Err()
}

// =============================================================================
// Extended Database Stats Operations
// =============================================================================

// SaveExtendedDatabaseStats saves extended database statistics for a snapshot.
func (s *SQLiteStorage) SaveExtendedDatabaseStats(ctx context.Context, snapshotID int64, stats *models.ExtendedDatabaseStats) error {
	if stats == nil {
		return nil
	}

	err := s.replaceSnapshotRow(ctx, "extended_database_stats", snapshotID, `
		INSERT INTO extended_database_stats (
			snapshot_id, database_name, xact_commit, xact_rollback,
			temp_files, temp_bytes, deadlocks, confl_lock, confl_snapshot
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, snapshotID, stats.DatabaseName, stats.XactCommit, stats.XactRollback,
		stats.TempFiles, stats.TempBytes, stats.Deadlocks, stats.ConflLock, stats.ConflSnapshot)

	if err != nil {
		return fmt.Errorf("saving extended database stats: %w", err)
	}

	return nil
}

// replaceSnapshotRow keeps singleton historical rows unique within a grouping window.
// The table names are fixed constants at the call sites, never user input.
func (s *SQLiteStorage) replaceSnapshotRow(ctx context.Context, table string, snapshotID int64, insert string, args ...any) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE snapshot_id = ?", snapshotID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, insert, args...); err != nil {
		return err
	}
	return tx.Commit()
}

// GetExtendedDatabaseStats retrieves extended database statistics for a snapshot.
func (s *SQLiteStorage) GetExtendedDatabaseStats(ctx context.Context, snapshotID int64) (*models.ExtendedDatabaseStats, error) {
	var stats models.ExtendedDatabaseStats
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, snapshot_id, database_name, xact_commit, xact_rollback,
			temp_files, temp_bytes, deadlocks, confl_lock, confl_snapshot
		FROM extended_database_stats
		WHERE snapshot_id = ?
	`, snapshotID).Scan(
		&stats.ID, &stats.SnapshotID, &stats.DatabaseName, &stats.XactCommit,
		&stats.XactRollback, &stats.TempFiles, &stats.TempBytes, &stats.Deadlocks,
		&stats.ConflLock, &stats.ConflSnapshot,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting extended database stats: %w", err)
	}

	return &stats, nil
}

// =============================================================================
// Suggestion Operations
// =============================================================================

// UpsertSuggestion creates or updates a suggestion.
// Suggestions are deduplicated by (instance_id, rule_id, target_object).
func (s *SQLiteStorage) UpsertSuggestion(ctx context.Context, sug *models.Suggestion) error {
	now := utcTime(time.Now())

	// Try to update existing suggestion
	result, err := s.writeDB.ExecContext(ctx, `
		UPDATE suggestions
		SET severity = ?, title = ?, description = ?, metadata = ?,
			status = CASE WHEN status = 'resolved' THEN 'active' ELSE status END,
			resolved_at = CASE WHEN status = 'resolved' THEN NULL ELSE resolved_at END,
			last_seen_at = ?
		WHERE instance_id = ? AND rule_id = ? AND target_object = ?
	`, sug.Severity, sug.Title, sug.Description, sug.Metadata, now,
		sug.InstanceID, sug.RuleID, sug.TargetObject)

	if err != nil {
		return fmt.Errorf("updating suggestion: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("getting rows affected: %w", err)
	}

	if rowsAffected > 0 {
		return nil // Updated existing
	}

	// Insert new suggestion
	_, err = s.writeDB.ExecContext(ctx, `
		INSERT INTO suggestions (
			instance_id, rule_id, severity, title, description, target_object,
			metadata, status, first_seen_at, last_seen_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)
	`, sug.InstanceID, sug.RuleID, sug.Severity, sug.Title, sug.Description,
		sug.TargetObject, sug.Metadata, now, now)

	if err != nil {
		return fmt.Errorf("inserting suggestion: %w", err)
	}

	return nil
}

// GetSuggestionsByStatus retrieves suggestions for an instance filtered by status.
func (s *SQLiteStorage) GetSuggestionsByStatus(ctx context.Context, instanceID int64, status string) ([]models.Suggestion, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT id, instance_id, rule_id, severity, title, description,
			target_object, metadata, status, first_seen_at, last_seen_at, dismissed_at,
			resolved_at
		FROM suggestions
		WHERE instance_id = ? AND status = ?
		ORDER BY
			CASE severity
				WHEN 'critical' THEN 1
				WHEN 'warning' THEN 2
				WHEN 'info' THEN 3
				ELSE 4
			END,
			last_seen_at DESC
	`, instanceID, status)
	if err != nil {
		return nil, fmt.Errorf("querying suggestions: %w", err)
	}
	defer rows.Close()

	var suggestions []models.Suggestion
	for rows.Next() {
		var sug models.Suggestion
		err := rows.Scan(
			&sug.ID, &sug.InstanceID, &sug.RuleID, &sug.Severity, &sug.Title,
			&sug.Description, &sug.TargetObject, &sug.Metadata, &sug.Status,
			&sug.FirstSeenAt, &sug.LastSeenAt, &sug.DismissedAt, &sug.ResolvedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning suggestion: %w", err)
		}
		suggestions = append(suggestions, sug)
	}

	return suggestions, rows.Err()
}

// GetSuggestionByID retrieves a suggestion by ID.
func (s *SQLiteStorage) GetSuggestionByID(ctx context.Context, id int64) (*models.Suggestion, error) {
	var sug models.Suggestion
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, instance_id, rule_id, severity, title, description,
			target_object, metadata, status, first_seen_at, last_seen_at, dismissed_at,
			resolved_at
		FROM suggestions
		WHERE id = ?
	`, id).Scan(
		&sug.ID, &sug.InstanceID, &sug.RuleID, &sug.Severity, &sug.Title,
		&sug.Description, &sug.TargetObject, &sug.Metadata, &sug.Status,
		&sug.FirstSeenAt, &sug.LastSeenAt, &sug.DismissedAt, &sug.ResolvedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting suggestion: %w", err)
	}

	return &sug, nil
}

// DismissSuggestion marks an active suggestion as dismissed.
func (s *SQLiteStorage) DismissSuggestion(ctx context.Context, id int64) error {
	now := utcTime(time.Now())
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE suggestions
		SET status = 'dismissed', dismissed_at = ?
		WHERE id = ? AND status = 'active'
	`, now, id)

	if err != nil {
		return fmt.Errorf("dismissing suggestion: %w", err)
	}

	return nil
}

// UndismissSuggestion restores a dismissed suggestion back to active status.
func (s *SQLiteStorage) UndismissSuggestion(ctx context.Context, id int64) error {
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE suggestions
		SET status = 'active', dismissed_at = NULL
		WHERE id = ? AND status = 'dismissed'
	`, id)

	if err != nil {
		return fmt.Errorf("undismissing suggestion: %w", err)
	}

	return nil
}

// ResolveSuggestion marks a suggestion as resolved.
func (s *SQLiteStorage) ResolveSuggestion(ctx context.Context, id int64) error {
	// Only an active suggestion moves; resolving twice keeps the first time.
	_, err := s.writeDB.ExecContext(ctx, `
		UPDATE suggestions
		SET status = 'resolved', resolved_at = ?
		WHERE id = ? AND status = 'active'
	`, utcTime(time.Now()), id)

	if err != nil {
		return fmt.Errorf("resolving suggestion: %w", err)
	}

	return nil
}

// PurgeOldSuggestions deletes suggestions resolved longer ago than the retention
// period, and dismissed ones that were neither dismissed nor detected within it.
// A dismissed suggestion that is still detected has to stay: without its row the
// next analysis would report the issue as new.
func (s *SQLiteStorage) PurgeOldSuggestions(ctx context.Context, retention time.Duration) (int64, error) {
	cutoff := utcTime(time.Now().Add(-retention))

	result, err := s.writeDB.ExecContext(ctx, `
		DELETE FROM suggestions
		WHERE (status = 'resolved' AND COALESCE(resolved_at, last_seen_at) < ?1)
			OR (status = 'dismissed' AND last_seen_at < ?1 AND COALESCE(dismissed_at, last_seen_at) < ?1)
	`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("purging old suggestions: %w", err)
	}

	return result.RowsAffected()
}

// =============================================================================
// Explain Plan Operations
// =============================================================================

// SaveExplainPlan saves an explain plan.
func (s *SQLiteStorage) SaveExplainPlan(ctx context.Context, plan *models.ExplainPlan) (int64, error) {
	result, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO explain_plans (queryid, plan_text, plan_json, captured_at, execution_time)
		VALUES (?, ?, ?, ?, ?)
	`, plan.QueryID, plan.PlanText, plan.PlanJSON, utcTime(plan.CapturedAt), plan.ExecutionTime)

	if err != nil {
		return 0, fmt.Errorf("saving explain plan: %w", err)
	}

	return result.LastInsertId()
}

// GetExplainPlan retrieves the most recent explain plan for a query.
func (s *SQLiteStorage) GetExplainPlan(ctx context.Context, queryID int64) (*models.ExplainPlan, error) {
	var plan models.ExplainPlan
	err := s.readDB.QueryRowContext(ctx, `
		SELECT id, queryid, plan_text, plan_json, captured_at, execution_time
		FROM explain_plans
		WHERE queryid = ?
		ORDER BY captured_at DESC
		LIMIT 1
	`, queryID).Scan(
		&plan.ID, &plan.QueryID, &plan.PlanText, &plan.PlanJSON,
		&plan.CapturedAt, &plan.ExecutionTime,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting explain plan: %w", err)
	}

	return &plan, nil
}

// =============================================================================
// Maintenance Operations
// =============================================================================

// PurgeOldSnapshots deletes snapshots older than the retention period.
// Related stats are cascade-deleted due to foreign key constraints.
func (s *SQLiteStorage) PurgeOldSnapshots(ctx context.Context, retention time.Duration) (int64, error) {
	cutoff := utcTime(time.Now().Add(-retention))

	result, err := s.writeDB.ExecContext(ctx, `
		DELETE FROM snapshots WHERE captured_at < ?
	`, cutoff)

	if err != nil {
		return 0, fmt.Errorf("purging old snapshots: %w", err)
	}

	return result.RowsAffected()
}

// =============================================================================
// Current State Operations (for dashboard - always up-to-date)
// =============================================================================

// SaveCurrentConnectionActivity saves or updates current connection activity for an instance.
func (s *SQLiteStorage) SaveCurrentConnectionActivity(ctx context.Context, instanceID int64, activity *models.ConnectionActivity) error {
	if activity == nil {
		return nil
	}

	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO current_connection_activity (
			instance_id, active_count, idle_count, idle_in_tx_count, idle_in_tx_aborted,
			waiting_count, total_connections, max_connections, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(instance_id) DO UPDATE SET
			active_count = excluded.active_count,
			idle_count = excluded.idle_count,
			idle_in_tx_count = excluded.idle_in_tx_count,
			idle_in_tx_aborted = excluded.idle_in_tx_aborted,
			waiting_count = excluded.waiting_count,
			total_connections = excluded.total_connections,
			max_connections = excluded.max_connections,
			updated_at = CURRENT_TIMESTAMP
	`, instanceID, activity.ActiveCount, activity.IdleCount, activity.IdleInTxCount,
		activity.IdleInTxAborted, activity.WaitingCount, activity.TotalConnections, activity.MaxConnections)

	if err != nil {
		return fmt.Errorf("saving current connection activity: %w", err)
	}

	return nil
}

// GetCurrentConnectionActivity retrieves current connection activity for an instance.
func (s *SQLiteStorage) GetCurrentConnectionActivity(ctx context.Context, instanceID int64) (*models.ConnectionActivity, error) {
	var activity models.ConnectionActivity
	err := s.readDB.QueryRowContext(ctx, `
		SELECT instance_id, active_count, idle_count, idle_in_tx_count, idle_in_tx_aborted,
			waiting_count, total_connections, max_connections
		FROM current_connection_activity
		WHERE instance_id = ?
	`, instanceID).Scan(
		&activity.SnapshotID, &activity.ActiveCount, &activity.IdleCount,
		&activity.IdleInTxCount, &activity.IdleInTxAborted, &activity.WaitingCount,
		&activity.TotalConnections, &activity.MaxConnections,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting current connection activity: %w", err)
	}

	return &activity, nil
}

// SaveCurrentLockStats saves or updates current lock statistics for an instance.
func (s *SQLiteStorage) SaveCurrentLockStats(ctx context.Context, instanceID int64, stats *models.LockStats) error {
	if stats == nil {
		return nil
	}

	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO current_lock_stats (
			instance_id, total_locks, granted_locks, waiting_locks,
			access_share_locks, row_exclusive_locks, exclusive_locks, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(instance_id) DO UPDATE SET
			total_locks = excluded.total_locks,
			granted_locks = excluded.granted_locks,
			waiting_locks = excluded.waiting_locks,
			access_share_locks = excluded.access_share_locks,
			row_exclusive_locks = excluded.row_exclusive_locks,
			exclusive_locks = excluded.exclusive_locks,
			updated_at = CURRENT_TIMESTAMP
	`, instanceID, stats.TotalLocks, stats.GrantedLocks, stats.WaitingLocks,
		stats.AccessShareLocks, stats.RowExclusiveLocks, stats.ExclusiveLocks)

	if err != nil {
		return fmt.Errorf("saving current lock stats: %w", err)
	}

	return nil
}

// GetCurrentLockStats retrieves current lock statistics for an instance.
func (s *SQLiteStorage) GetCurrentLockStats(ctx context.Context, instanceID int64) (*models.LockStats, error) {
	var stats models.LockStats
	err := s.readDB.QueryRowContext(ctx, `
		SELECT instance_id, total_locks, granted_locks, waiting_locks,
			access_share_locks, row_exclusive_locks, exclusive_locks
		FROM current_lock_stats
		WHERE instance_id = ?
	`, instanceID).Scan(
		&stats.SnapshotID, &stats.TotalLocks, &stats.GrantedLocks,
		&stats.WaitingLocks, &stats.AccessShareLocks, &stats.RowExclusiveLocks,
		&stats.ExclusiveLocks,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting current lock stats: %w", err)
	}

	return &stats, nil
}

// SaveCurrentDatabaseStats saves or updates current database statistics for an instance.
func (s *SQLiteStorage) SaveCurrentDatabaseStats(ctx context.Context, instanceID int64, stats *models.ExtendedDatabaseStats, cacheHitRatio *float64) error {
	if stats == nil {
		return nil
	}

	_, err := s.writeDB.ExecContext(ctx, `
		INSERT INTO current_database_stats (
			instance_id, database_name, xact_commit, xact_rollback, temp_files,
			temp_bytes, deadlocks, confl_lock, confl_snapshot, cache_hit_ratio, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(instance_id) DO UPDATE SET
			database_name = excluded.database_name,
			xact_commit = excluded.xact_commit,
			xact_rollback = excluded.xact_rollback,
			temp_files = excluded.temp_files,
			temp_bytes = excluded.temp_bytes,
			deadlocks = excluded.deadlocks,
			confl_lock = excluded.confl_lock,
			confl_snapshot = excluded.confl_snapshot,
			cache_hit_ratio = excluded.cache_hit_ratio,
			updated_at = CURRENT_TIMESTAMP
	`, instanceID, stats.DatabaseName, stats.XactCommit, stats.XactRollback,
		stats.TempFiles, stats.TempBytes, stats.Deadlocks, stats.ConflLock,
		stats.ConflSnapshot, cacheHitRatio)

	if err != nil {
		return fmt.Errorf("saving current database stats: %w", err)
	}

	return nil
}

// GetCurrentDatabaseStats retrieves current database statistics for an instance.
func (s *SQLiteStorage) GetCurrentDatabaseStats(ctx context.Context, instanceID int64) (*models.ExtendedDatabaseStats, *float64, error) {
	var stats models.ExtendedDatabaseStats
	var cacheHitRatio sql.NullFloat64
	err := s.readDB.QueryRowContext(ctx, `
		SELECT instance_id, database_name, xact_commit, xact_rollback, temp_files,
			temp_bytes, deadlocks, confl_lock, confl_snapshot, cache_hit_ratio
		FROM current_database_stats
		WHERE instance_id = ?
	`, instanceID).Scan(
		&stats.SnapshotID, &stats.DatabaseName, &stats.XactCommit, &stats.XactRollback,
		&stats.TempFiles, &stats.TempBytes, &stats.Deadlocks, &stats.ConflLock,
		&stats.ConflSnapshot, &cacheHitRatio,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("getting current database stats: %w", err)
	}

	var ratio *float64
	if cacheHitRatio.Valid {
		ratio = &cacheHitRatio.Float64
	}

	return &stats, ratio, nil
}

// SaveCurrentLongRunningQueries saves or updates current long running queries for an instance.
func (s *SQLiteStorage) SaveCurrentLongRunningQueries(ctx context.Context, instanceID int64, queries []models.LongRunningQuery) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	// Upsert all current rows
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_long_running_queries (
			instance_id, pid, usename, datname, query, state,
			wait_event_type, wait_event, query_start, duration_seconds, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, pid) DO UPDATE SET
			usename = excluded.usename,
			datname = excluded.datname,
			query = excluded.query,
			state = excluded.state,
			wait_event_type = excluded.wait_event_type,
			wait_event = excluded.wait_event,
			query_start = excluded.query_start,
			duration_seconds = excluded.duration_seconds,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, q := range queries {
		_, err := stmt.ExecContext(ctx,
			instanceID, q.PID, q.Username, q.DatabaseName, q.Query, q.State,
			q.WaitEventType, q.WaitEvent, q.QueryStart, q.DurationSeconds, batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting long running query: %w", err)
		}
	}

	// Delete stale rows not in current batch
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_long_running_queries WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale long running queries: %w", err)
	}

	return tx.Commit()
}

// GetCurrentLongRunningQueries retrieves current long running queries for an instance.
func (s *SQLiteStorage) GetCurrentLongRunningQueries(ctx context.Context, instanceID int64) ([]models.LongRunningQuery, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT instance_id, pid, usename, datname, query, state,
			wait_event_type, wait_event, query_start, duration_seconds
		FROM current_long_running_queries
		WHERE instance_id = ?
		ORDER BY duration_seconds DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current long running queries: %w", err)
	}
	defer rows.Close()

	var queries []models.LongRunningQuery
	for rows.Next() {
		var q models.LongRunningQuery
		err := rows.Scan(
			&q.SnapshotID, &q.PID, &q.Username, &q.DatabaseName,
			&q.Query, &q.State, &q.WaitEventType, &q.WaitEvent,
			&q.QueryStart, &q.DurationSeconds,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning long running query: %w", err)
		}
		queries = append(queries, q)
	}

	return queries, rows.Err()
}

// SaveCurrentIdleInTransaction saves or updates current idle in transaction connections for an instance.
func (s *SQLiteStorage) SaveCurrentIdleInTransaction(ctx context.Context, instanceID int64, idle []models.IdleInTransaction) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_idle_in_transaction (
			instance_id, pid, usename, datname, state,
			xact_start, duration_seconds, query, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, pid) DO UPDATE SET
			usename = excluded.usename,
			datname = excluded.datname,
			state = excluded.state,
			xact_start = excluded.xact_start,
			duration_seconds = excluded.duration_seconds,
			query = excluded.query,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, i := range idle {
		_, err := stmt.ExecContext(ctx,
			instanceID, i.PID, i.Username, i.DatabaseName, i.State,
			i.XactStart, i.DurationSeconds, i.Query, batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting idle in transaction: %w", err)
		}
	}

	// Delete stale rows
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_idle_in_transaction WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale idle in transaction: %w", err)
	}

	return tx.Commit()
}

// GetCurrentIdleInTransaction retrieves current idle in transaction connections for an instance.
func (s *SQLiteStorage) GetCurrentIdleInTransaction(ctx context.Context, instanceID int64) ([]models.IdleInTransaction, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT instance_id, pid, usename, datname, state,
			xact_start, duration_seconds, query
		FROM current_idle_in_transaction
		WHERE instance_id = ?
		ORDER BY duration_seconds DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current idle in transaction: %w", err)
	}
	defer rows.Close()

	var idle []models.IdleInTransaction
	for rows.Next() {
		var i models.IdleInTransaction
		err := rows.Scan(
			&i.SnapshotID, &i.PID, &i.Username, &i.DatabaseName,
			&i.State, &i.XactStart, &i.DurationSeconds, &i.Query,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning idle in transaction: %w", err)
		}
		idle = append(idle, i)
	}

	return idle, rows.Err()
}

// SaveCurrentBlockedQueries saves or updates current blocked queries for an instance.
func (s *SQLiteStorage) SaveCurrentBlockedQueries(ctx context.Context, instanceID int64, queries []models.BlockedQuery) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_blocked_queries (
			instance_id, blocked_pid, blocked_user, blocked_query, blocked_start,
			wait_duration_seconds, blocking_pid, blocking_user, blocking_query,
			lock_type, lock_mode, relation, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, blocked_pid, blocking_pid) DO UPDATE SET
			blocked_user = excluded.blocked_user,
			blocked_query = excluded.blocked_query,
			blocked_start = excluded.blocked_start,
			wait_duration_seconds = excluded.wait_duration_seconds,
			blocking_user = excluded.blocking_user,
			blocking_query = excluded.blocking_query,
			lock_type = excluded.lock_type,
			lock_mode = excluded.lock_mode,
			relation = excluded.relation,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, q := range queries {
		_, err := stmt.ExecContext(ctx,
			instanceID, q.BlockedPID, q.BlockedUser, q.BlockedQuery, q.BlockedStart,
			q.WaitDuration, q.BlockingPID, q.BlockingUser, q.BlockingQuery,
			q.LockType, q.LockMode, q.Relation, batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting blocked query: %w", err)
		}
	}

	// Delete stale rows
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_blocked_queries WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale blocked queries: %w", err)
	}

	return tx.Commit()
}

// GetCurrentBlockedQueries retrieves current blocked queries for an instance.
func (s *SQLiteStorage) GetCurrentBlockedQueries(ctx context.Context, instanceID int64) ([]models.BlockedQuery, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT instance_id, blocked_pid, blocked_user, blocked_query, blocked_start,
			wait_duration_seconds, blocking_pid, blocking_user, blocking_query,
			lock_type, lock_mode, relation
		FROM current_blocked_queries
		WHERE instance_id = ?
		ORDER BY wait_duration_seconds DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current blocked queries: %w", err)
	}
	defer rows.Close()

	var queries []models.BlockedQuery
	for rows.Next() {
		var q models.BlockedQuery
		err := rows.Scan(
			&q.SnapshotID, &q.BlockedPID, &q.BlockedUser, &q.BlockedQuery,
			&q.BlockedStart, &q.WaitDuration, &q.BlockingPID, &q.BlockingUser,
			&q.BlockingQuery, &q.LockType, &q.LockMode, &q.Relation,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning blocked query: %w", err)
		}
		queries = append(queries, q)
	}

	return queries, rows.Err()
}

// SaveCurrentQueryStats saves or updates current query statistics for an instance.
func (s *SQLiteStorage) SaveCurrentQueryStats(ctx context.Context, instanceID int64, stats []models.QueryStat) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_query_stats (
			instance_id, queryid, query, calls, total_exec_time, mean_exec_time,
			min_exec_time, max_exec_time, rows, shared_blks_hit, shared_blks_read,
			plans, total_plan_time, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, queryid) DO UPDATE SET
			query = excluded.query,
			calls = excluded.calls,
			total_exec_time = excluded.total_exec_time,
			mean_exec_time = excluded.mean_exec_time,
			min_exec_time = excluded.min_exec_time,
			max_exec_time = excluded.max_exec_time,
			rows = excluded.rows,
			shared_blks_hit = excluded.shared_blks_hit,
			shared_blks_read = excluded.shared_blks_read,
			plans = excluded.plans,
			total_plan_time = excluded.total_plan_time,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			instanceID, stat.QueryID, stat.Query, stat.Calls, stat.TotalExecTime, stat.MeanExecTime,
			stat.MinExecTime, stat.MaxExecTime, stat.Rows, stat.SharedBlksHit, stat.SharedBlksRead,
			stat.Plans, stat.TotalPlanTime, batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting query stat: %w", err)
		}
	}

	// Delete stale rows
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_query_stats WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale query stats: %w", err)
	}

	return tx.Commit()
}

// GetCurrentQueryStats retrieves current query statistics for an instance.
func (s *SQLiteStorage) GetCurrentQueryStats(ctx context.Context, instanceID int64) ([]models.QueryStat, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT instance_id, queryid, query, calls, total_exec_time, mean_exec_time,
			min_exec_time, max_exec_time, rows, shared_blks_hit, shared_blks_read,
			plans, total_plan_time
		FROM current_query_stats
		WHERE instance_id = ?
		ORDER BY total_exec_time DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current query stats: %w", err)
	}
	defer rows.Close()

	var stats []models.QueryStat
	for rows.Next() {
		var stat models.QueryStat
		err := rows.Scan(
			&stat.SnapshotID, &stat.QueryID, &stat.Query, &stat.Calls,
			&stat.TotalExecTime, &stat.MeanExecTime, &stat.MinExecTime, &stat.MaxExecTime,
			&stat.Rows, &stat.SharedBlksHit, &stat.SharedBlksRead, &stat.Plans, &stat.TotalPlanTime,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning query stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// SaveCurrentTableStats saves or updates current table statistics for an instance.
func (s *SQLiteStorage) SaveCurrentTableStats(ctx context.Context, instanceID int64, stats []models.TableStat) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_table_stats (
			instance_id, schemaname, relname, seq_scan, seq_tup_read, idx_scan,
			idx_tup_fetch, n_live_tup, n_dead_tup, last_vacuum, last_autovacuum,
			last_analyze, table_size, index_size, last_autoanalyze, heap_bytes,
			rel_tuples, n_mod_since_analyze, vacuum_count, autovacuum_count,
			analyze_count, autoanalyze_count, vacuum_trigger, analyze_trigger,
			vacuum_scale_factor, autovacuum_disabled, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, schemaname, relname) DO UPDATE SET
			seq_scan = excluded.seq_scan,
			seq_tup_read = excluded.seq_tup_read,
			idx_scan = excluded.idx_scan,
			idx_tup_fetch = excluded.idx_tup_fetch,
			n_live_tup = excluded.n_live_tup,
			n_dead_tup = excluded.n_dead_tup,
			last_vacuum = excluded.last_vacuum,
			last_autovacuum = excluded.last_autovacuum,
			last_analyze = excluded.last_analyze,
			table_size = excluded.table_size,
			index_size = excluded.index_size,
			last_autoanalyze = excluded.last_autoanalyze,
			heap_bytes = excluded.heap_bytes,
			rel_tuples = excluded.rel_tuples,
			n_mod_since_analyze = excluded.n_mod_since_analyze,
			vacuum_count = excluded.vacuum_count,
			autovacuum_count = excluded.autovacuum_count,
			analyze_count = excluded.analyze_count,
			autoanalyze_count = excluded.autoanalyze_count,
			vacuum_trigger = excluded.vacuum_trigger,
			analyze_trigger = excluded.analyze_trigger,
			vacuum_scale_factor = excluded.vacuum_scale_factor,
			autovacuum_disabled = excluded.autovacuum_disabled,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			instanceID, stat.SchemaName, stat.RelName, stat.SeqScan, stat.SeqTupRead,
			stat.IdxScan, stat.IdxTupFetch, stat.NLiveTup, stat.NDeadTup,
			stat.LastVacuum, stat.LastAutovacuum, stat.LastAnalyze,
			stat.TableSize, stat.IndexSize, stat.LastAutoanalyze, stat.HeapBytes,
			stat.RelTuples, stat.NModSinceAnalyze, stat.VacuumCount, stat.AutovacuumCount,
			stat.AnalyzeCount, stat.AutoanalyzeCount, stat.VacuumTrigger, stat.AnalyzeTrigger,
			stat.VacuumScaleFactor, stat.AutovacuumDisabled, batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting table stat: %w", err)
		}
	}

	// Delete stale rows
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_table_stats WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale table stats: %w", err)
	}

	return tx.Commit()
}

// GetCurrentTableStats retrieves current table statistics for an instance.
func (s *SQLiteStorage) GetCurrentTableStats(ctx context.Context, instanceID int64) ([]models.TableStat, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT instance_id, schemaname, relname, seq_scan, seq_tup_read, idx_scan,
			idx_tup_fetch, n_live_tup, n_dead_tup, last_vacuum, last_autovacuum,
			last_analyze, table_size, index_size, last_autoanalyze, heap_bytes,
			rel_tuples, n_mod_since_analyze, vacuum_count, autovacuum_count,
			analyze_count, autoanalyze_count, vacuum_trigger, analyze_trigger,
			vacuum_scale_factor, autovacuum_disabled
		FROM current_table_stats
		WHERE instance_id = ?
		ORDER BY table_size DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current table stats: %w", err)
	}
	defer rows.Close()

	var stats []models.TableStat
	for rows.Next() {
		var stat models.TableStat
		err := rows.Scan(
			&stat.SnapshotID, &stat.SchemaName, &stat.RelName,
			&stat.SeqScan, &stat.SeqTupRead, &stat.IdxScan, &stat.IdxTupFetch,
			&stat.NLiveTup, &stat.NDeadTup, &stat.LastVacuum, &stat.LastAutovacuum,
			&stat.LastAnalyze, &stat.TableSize, &stat.IndexSize, &stat.LastAutoanalyze,
			&stat.HeapBytes, &stat.RelTuples, &stat.NModSinceAnalyze,
			&stat.VacuumCount, &stat.AutovacuumCount, &stat.AnalyzeCount,
			&stat.AutoanalyzeCount, &stat.VacuumTrigger, &stat.AnalyzeTrigger,
			&stat.VacuumScaleFactor, &stat.AutovacuumDisabled,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning table stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// SaveCurrentIndexStats saves or updates current index statistics for an instance.
func (s *SQLiteStorage) SaveCurrentIndexStats(ctx context.Context, instanceID int64, stats []models.IndexStat) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_index_stats (
			instance_id, schemaname, relname, indexrelname, idx_scan,
			idx_tup_read, idx_tup_fetch, index_size, is_unique, is_primary,
			access_method, index_def, key_columns, include_columns, expressions,
			predicate, backs_foreign_key, stats_since, is_exclusion, is_partitioned, parent_index,
			updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, schemaname, relname, indexrelname) DO UPDATE SET
			idx_scan = excluded.idx_scan,
			idx_tup_read = excluded.idx_tup_read,
			idx_tup_fetch = excluded.idx_tup_fetch,
			index_size = excluded.index_size,
			is_unique = excluded.is_unique,
			is_primary = excluded.is_primary,
			access_method = excluded.access_method,
			index_def = excluded.index_def,
			key_columns = excluded.key_columns,
			include_columns = excluded.include_columns,
			expressions = excluded.expressions,
			predicate = excluded.predicate,
			backs_foreign_key = excluded.backs_foreign_key,
			stats_since = excluded.stats_since,
			is_exclusion = excluded.is_exclusion,
			is_partitioned = excluded.is_partitioned,
			parent_index = excluded.parent_index,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			instanceID, stat.SchemaName, stat.RelName, stat.IndexRelName,
			stat.IdxScan, stat.IdxTupRead, stat.IdxTupFetch, stat.IndexSize,
			stat.IsUnique, stat.IsPrimary,
			stat.AccessMethod, stat.IndexDef, stat.KeyColumns, stat.IncludeColumns,
			stat.Expressions, stat.Predicate, stat.BacksForeignKey, utcTimePtr(stat.StatsSince),
			stat.IsExclusion, stat.IsPartitioned, stat.ParentIndex,
			batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting index stat: %w", err)
		}
	}

	// Delete stale rows
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_index_stats WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale index stats: %w", err)
	}

	return tx.Commit()
}

// GetCurrentIndexStats retrieves current index statistics for an instance.
func (s *SQLiteStorage) GetCurrentIndexStats(ctx context.Context, instanceID int64) ([]models.IndexStat, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT instance_id, schemaname, relname, indexrelname, idx_scan,
			idx_tup_read, idx_tup_fetch, index_size, is_unique, is_primary,
			access_method, index_def, key_columns, include_columns, expressions,
			predicate, backs_foreign_key, stats_since, is_exclusion, is_partitioned, parent_index
		FROM current_index_stats
		WHERE instance_id = ?
		ORDER BY index_size DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current index stats: %w", err)
	}
	defer rows.Close()

	var stats []models.IndexStat
	for rows.Next() {
		var stat models.IndexStat
		err := rows.Scan(
			&stat.SnapshotID, &stat.SchemaName, &stat.RelName, &stat.IndexRelName,
			&stat.IdxScan, &stat.IdxTupRead, &stat.IdxTupFetch,
			&stat.IndexSize, &stat.IsUnique, &stat.IsPrimary,
			&stat.AccessMethod, &stat.IndexDef, &stat.KeyColumns, &stat.IncludeColumns,
			&stat.Expressions, &stat.Predicate, &stat.BacksForeignKey, &stat.StatsSince,
			&stat.IsExclusion, &stat.IsPartitioned, &stat.ParentIndex,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning index stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// SaveCurrentBloatStats saves or updates current bloat statistics for an instance.
func (s *SQLiteStorage) SaveCurrentBloatStats(ctx context.Context, instanceID int64, stats []models.BloatInfo) error {
	batchTime := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO current_bloat_stats (
			instance_id, schemaname, relname, n_dead_tup, n_live_tup, bloat_percent,
			heap_bytes, dead_tuple_bytes, free_bytes, measurement_source, measured_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(instance_id, schemaname, relname) DO UPDATE SET
			n_dead_tup = excluded.n_dead_tup,
			n_live_tup = excluded.n_live_tup,
			bloat_percent = excluded.bloat_percent,
			heap_bytes = excluded.heap_bytes,
			dead_tuple_bytes = excluded.dead_tuple_bytes,
			free_bytes = excluded.free_bytes,
			measurement_source = excluded.measurement_source,
			measured_at = excluded.measured_at,
			updated_at = excluded.updated_at
	`)
	if err != nil {
		return fmt.Errorf("preparing statement: %w", err)
	}
	defer stmt.Close()

	for _, stat := range stats {
		_, err := stmt.ExecContext(ctx,
			instanceID, stat.SchemaName, stat.RelName,
			stat.NDeadTup, stat.NLiveTup, stat.BloatPercent,
			stat.HeapBytes, stat.DeadTupleBytes, stat.FreeBytes,
			stat.MeasurementSource, utcTimePtr(stat.MeasuredAt), batchTime,
		)
		if err != nil {
			return fmt.Errorf("upserting bloat stat: %w", err)
		}
	}

	// Delete stale rows
	_, err = tx.ExecContext(ctx, `
		DELETE FROM current_bloat_stats WHERE instance_id = ? AND updated_at != ?
	`, instanceID, batchTime)
	if err != nil {
		return fmt.Errorf("deleting stale bloat stats: %w", err)
	}

	return tx.Commit()
}

// GetCurrentBloatStats retrieves current bloat statistics for an instance.
func (s *SQLiteStorage) GetCurrentBloatStats(ctx context.Context, instanceID int64) ([]models.BloatInfo, error) {
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT schemaname, relname, n_dead_tup, n_live_tup, bloat_percent,
			heap_bytes, dead_tuple_bytes, free_bytes, measurement_source, measured_at
		FROM current_bloat_stats
		WHERE instance_id = ?
		ORDER BY bloat_percent DESC
	`, instanceID)
	if err != nil {
		return nil, fmt.Errorf("querying current bloat stats: %w", err)
	}
	defer rows.Close()

	var stats []models.BloatInfo
	for rows.Next() {
		var stat models.BloatInfo
		err := rows.Scan(
			&stat.SchemaName, &stat.RelName,
			&stat.NDeadTup, &stat.NLiveTup, &stat.BloatPercent, &stat.HeapBytes,
			&stat.DeadTupleBytes, &stat.FreeBytes, &stat.MeasurementSource, &stat.MeasuredAt,
		)
		if err != nil {
			return nil, fmt.Errorf("scanning bloat stat: %w", err)
		}
		stats = append(stats, stat)
	}

	return stats, rows.Err()
}

// Ensure SQLiteStorage implements Storage interface.
var _ Storage = (*SQLiteStorage)(nil)

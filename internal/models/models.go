// Package models defines the data structures used throughout pganalyzer.
package models

import (
	"time"
)

// Instance represents a monitored PostgreSQL instance.
type Instance struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	Database  string    `json:"database"`
	CreatedAt time.Time `json:"created_at"`
}

// Snapshot represents a point-in-time capture of PostgreSQL statistics.
type Snapshot struct {
	ID            int64      `json:"id"`
	InstanceID    int64      `json:"instance_id"`
	CapturedAt    time.Time  `json:"captured_at"`
	PGVersion     string     `json:"pg_version"`
	StatsReset    *time.Time `json:"stats_reset,omitempty"`
	CacheHitRatio *float64   `json:"cache_hit_ratio,omitempty"` // 0-100 percentage
	CreatedAt     time.Time  `json:"created_at"`
}

// Collector run statuses recorded in snapshot_collectors.
const (
	CollectorStatusSuccess = "success"
	CollectorStatusError   = "error"
)

// SnapshotCollector records whether a given collector contributed to a snapshot.
// Collectors run on intervals from 30s to 1h while snapshots are cut about once a
// minute, so a snapshot only ever holds the domains that were due at that moment.
type SnapshotCollector struct {
	SnapshotID  int64     `json:"snapshot_id"`
	Collector   string    `json:"collector"`
	Status      string    `json:"status"`
	CollectedAt time.Time `json:"collected_at"`
	Error       string    `json:"error,omitempty"`
}

// QueryStat represents statistics for a single query from pg_stat_statements.
type QueryStat struct {
	ID             int64   `json:"id"`
	SnapshotID     int64   `json:"snapshot_id"`
	QueryID        int64   `json:"queryid"`
	Query          string  `json:"query"`
	Calls          int64   `json:"calls"`
	TotalExecTime  float64 `json:"total_exec_time"` // milliseconds
	MeanExecTime   float64 `json:"mean_exec_time"`  // milliseconds
	MinExecTime    float64 `json:"min_exec_time"`   // milliseconds
	MaxExecTime    float64 `json:"max_exec_time"`   // milliseconds
	Rows           int64   `json:"rows"`
	SharedBlksHit  int64   `json:"shared_blks_hit"`
	SharedBlksRead int64   `json:"shared_blks_read"`
	Plans          int64   `json:"plans"`           // PG14+
	TotalPlanTime  float64 `json:"total_plan_time"` // milliseconds
}

// QueryHistorySample is an independently retained pg_stat_statements sample.
type QueryHistorySample struct {
	SampledAt time.Time `json:"sampled_at"`
	// LastSeenAt is when the counters were last seen unchanged, i.e. the query
	// did not run from SampledAt until then. It can be some minutes behind.
	LastSeenAt time.Time `json:"last_seen_at"`
	QueryStat
}

// Until returns the end of the time the sample covers.
func (s *QueryHistorySample) Until() time.Time {
	if s.LastSeenAt.Before(s.SampledAt) {
		return s.SampledAt
	}
	return s.LastSeenAt
}

// QueryStatDelta represents the difference in query statistics between two snapshots.
type QueryStatDelta struct {
	QueryID        int64   `json:"queryid"`
	Query          string  `json:"query"`
	DeltaCalls     int64   `json:"delta_calls"`
	DeltaTotalTime float64 `json:"delta_total_time"` // milliseconds
	DeltaRows      int64   `json:"delta_rows"`
	DeltaBlksHit   int64   `json:"delta_blks_hit"`
	DeltaBlksRead  int64   `json:"delta_blks_read"`
	MeanExecTime   float64 `json:"mean_exec_time"`  // milliseconds
	CacheHitRatio  float64 `json:"cache_hit_ratio"` // 0-1
	AvgRowsPerCall float64 `json:"avg_rows_per_call"`
	FromSnapshotID int64   `json:"from_snapshot_id"`
	ToSnapshotID   int64   `json:"to_snapshot_id"`
}

// TableStat represents statistics for a single table.
type TableStat struct {
	ID                int64      `json:"id"`
	SnapshotID        int64      `json:"snapshot_id"`
	SchemaName        string     `json:"schemaname"`
	RelName           string     `json:"relname"`
	SeqScan           int64      `json:"seq_scan"`
	SeqTupRead        int64      `json:"seq_tup_read"`
	IdxScan           int64      `json:"idx_scan"`
	IdxTupFetch       int64      `json:"idx_tup_fetch"`
	NLiveTup          int64      `json:"n_live_tup"`
	NDeadTup          int64      `json:"n_dead_tup"`
	LastVacuum        *time.Time `json:"last_vacuum,omitempty"`
	LastAutovacuum    *time.Time `json:"last_autovacuum,omitempty"`
	LastAnalyze       *time.Time `json:"last_analyze,omitempty"`
	LastAutoanalyze   *time.Time `json:"last_autoanalyze,omitempty"`
	TableSize         int64      `json:"table_size"` // bytes
	IndexSize         int64      `json:"index_size"` // bytes
	HeapBytes         int64      `json:"heap_bytes"`
	RelTuples         float64    `json:"rel_tuples"`
	NModSinceAnalyze  int64      `json:"n_mod_since_analyze"`
	VacuumCount       int64      `json:"vacuum_count"`
	AutovacuumCount   int64      `json:"autovacuum_count"`
	AnalyzeCount      int64      `json:"analyze_count"`
	AutoanalyzeCount  int64      `json:"autoanalyze_count"`
	VacuumTrigger     *float64   `json:"vacuum_trigger,omitempty"`
	AnalyzeTrigger    *float64   `json:"analyze_trigger,omitempty"`
	VacuumScaleFactor *float64   `json:"vacuum_scale_factor,omitempty"`
	// AutovacuumDisabled is true when autovacuum or track_counts is off
	// server-wide, or the table sets autovacuum_enabled=false. The triggers
	// then describe the configured thresholds, which autovacuum isn't acting on.
	AutovacuumDisabled bool `json:"autovacuum_disabled"`
}

// IndexStat represents statistics for a single index.
type IndexStat struct {
	ID           int64  `json:"id"`
	SnapshotID   int64  `json:"snapshot_id"`
	SchemaName   string `json:"schemaname"`
	RelName      string `json:"relname"`
	IndexRelName string `json:"indexrelname"`
	IdxScan      int64  `json:"idx_scan"`
	IdxTupRead   int64  `json:"idx_tup_read"`
	IdxTupFetch  int64  `json:"idx_tup_fetch"`
	IndexSize    int64  `json:"index_size"` // bytes
	IsUnique     bool   `json:"is_unique"`
	IsPrimary    bool   `json:"is_primary"`

	// Structural description used to compare indexes on the same table.
	AccessMethod string `json:"access_method,omitempty"` // btree, gin, ...
	IndexDef     string `json:"index_def,omitempty"`     // pg_get_indexdef output
	// KeyColumns lists key columns in order as "attnum:opclass:collation:option"
	// tokens separated by spaces. Expression columns have attnum 0.
	KeyColumns     string `json:"key_columns,omitempty"`
	IncludeColumns string `json:"include_columns,omitempty"` // space-separated attnums
	Expressions    string `json:"expressions,omitempty"`
	Predicate      string `json:"predicate,omitempty"`
	// BacksForeignKey is set when the index's leading columns match a foreign
	// key on its table, so dropping it would slow down FK checks.
	BacksForeignKey bool `json:"backs_foreign_key"`
	// IsExclusion is set when the index enforces an exclusion constraint.
	IsExclusion bool `json:"is_exclusion"`
	// IsPartitioned is set for a top-level index on a partitioned table. It has
	// no storage of its own: scans and size are summed over its partitions.
	IsPartitioned bool `json:"is_partitioned"`
	// ParentIndex names the partitioned index this one is attached to, if any.
	ParentIndex string `json:"parent_index,omitempty"`
	// StatsSince is the earliest time idx_scan is known to have been counting
	// from: the database's stats_reset, or server start when it was never reset.
	StatsSince *time.Time `json:"stats_since,omitempty"`
}

// Droppable reports whether DROP INDEX on this index can work without breaking
// a constraint. PostgreSQL refuses it for indexes that enforce a constraint and
// for partitions of a partitioned index, which can only be dropped as a whole.
func (s *IndexStat) Droppable() bool {
	return !s.IsPrimary && !s.IsUnique && !s.IsExclusion && s.ParentIndex == ""
}

// Suggestion represents a generated recommendation.
type Suggestion struct {
	ID           int64      `json:"id"`
	InstanceID   int64      `json:"instance_id"`
	RuleID       string     `json:"rule_id"`  // e.g., "unused_index", "slow_query"
	Severity     string     `json:"severity"` // "critical", "warning", "info"
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	TargetObject string     `json:"target_object"` // table/index/query identifier
	Metadata     string     `json:"metadata"`      // JSON with rule-specific data
	Status       string     `json:"status"`        // "active", "dismissed", "resolved"
	FirstSeenAt  time.Time  `json:"first_seen_at"`
	LastSeenAt   time.Time  `json:"last_seen_at"`
	DismissedAt  *time.Time `json:"dismissed_at,omitempty"`
	// ResolvedAt is when the issue was last resolved; nil while active.
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

// Severity constants for suggestions.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Status constants for suggestions.
const (
	StatusActive    = "active"
	StatusDismissed = "dismissed"
	StatusResolved  = "resolved"
)

// ExplainPlan represents a cached EXPLAIN plan for a query.
type ExplainPlan struct {
	ID            int64     `json:"id"`
	QueryID       int64     `json:"queryid"`
	PlanText      string    `json:"plan_text"`
	PlanJSON      string    `json:"plan_json,omitempty"`
	CapturedAt    time.Time `json:"captured_at"`
	ExecutionTime *float64  `json:"execution_time,omitempty"` // if ANALYZE was used
}

// DatabaseStats represents database-level statistics.
type DatabaseStats struct {
	DatabaseName  string  `json:"database_name"`
	BlksHit       int64   `json:"blks_hit"`
	BlksRead      int64   `json:"blks_read"`
	CacheHitRatio float64 `json:"cache_hit_ratio"` // 0-100 percentage
}

// BloatInfo represents table bloat information.
type BloatInfo struct {
	SchemaName        string     `json:"schemaname"`
	RelName           string     `json:"relname"`
	NDeadTup          int64      `json:"n_dead_tup"`
	NLiveTup          int64      `json:"n_live_tup"`
	BloatPercent      float64    `json:"bloat_percent"` // dead tuples as percentage of live
	HeapBytes         int64      `json:"heap_bytes"`
	DeadTupleBytes    *int64     `json:"dead_tuple_bytes,omitempty"`
	FreeBytes         *int64     `json:"free_bytes,omitempty"`
	MeasurementSource string     `json:"measurement_source,omitempty"`
	MeasuredAt        *time.Time `json:"measured_at,omitempty"`
	RelationOID       uint32     `json:"-"` // used only while collecting
}

// IndexDetail represents extended index information.
type IndexDetail struct {
	SchemaName  string `json:"schemaname"`
	TableName   string `json:"table_name"`
	IndexName   string `json:"index_name"`
	IndexDef    string `json:"index_def"`
	IndexSize   int64  `json:"index_size"`
	IdxScan     int64  `json:"idx_scan"`
	IdxTupRead  int64  `json:"idx_tup_read"`
	IdxTupFetch int64  `json:"idx_tup_fetch"`
	IsUnique    bool   `json:"is_unique"`
	IsPrimary   bool   `json:"is_primary"`
	IsValid     bool   `json:"is_valid"`
	TableSize   int64  `json:"table_size"`
}

// ConnectionActivity represents a snapshot of pg_stat_activity aggregates.
type ConnectionActivity struct {
	ID               int64 `json:"id"`
	SnapshotID       int64 `json:"snapshot_id"`
	ActiveCount      int   `json:"active_count"`
	IdleCount        int   `json:"idle_count"`
	IdleInTxCount    int   `json:"idle_in_tx_count"`
	IdleInTxAborted  int   `json:"idle_in_tx_aborted"`
	WaitingCount     int   `json:"waiting_count"`
	TotalConnections int   `json:"total_connections"`
	MaxConnections   int   `json:"max_connections"`
}

// LongRunningQuery represents a query running longer than threshold.
type LongRunningQuery struct {
	ID              int64     `json:"id"`
	SnapshotID      int64     `json:"snapshot_id"`
	PID             int       `json:"pid"`
	Username        string    `json:"usename"`
	DatabaseName    string    `json:"datname"`
	Query           string    `json:"query"`
	State           string    `json:"state"`
	WaitEventType   *string   `json:"wait_event_type,omitempty"`
	WaitEvent       *string   `json:"wait_event,omitempty"`
	QueryStart      time.Time `json:"query_start"`
	DurationSeconds float64   `json:"duration_seconds"`
}

// IdleInTransaction represents a connection idle in transaction.
type IdleInTransaction struct {
	ID              int64     `json:"id"`
	SnapshotID      int64     `json:"snapshot_id"`
	PID             int       `json:"pid"`
	Username        string    `json:"usename"`
	DatabaseName    string    `json:"datname"`
	State           string    `json:"state"`
	XactStart       time.Time `json:"xact_start"`
	DurationSeconds float64   `json:"duration_seconds"`
	Query           string    `json:"query"`
}

// LockStats represents aggregated lock statistics.
type LockStats struct {
	ID                int64 `json:"id"`
	SnapshotID        int64 `json:"snapshot_id"`
	TotalLocks        int   `json:"total_locks"`
	GrantedLocks      int   `json:"granted_locks"`
	WaitingLocks      int   `json:"waiting_locks"`
	AccessShareLocks  int   `json:"access_share_locks"`
	RowExclusiveLocks int   `json:"row_exclusive_locks"`
	ExclusiveLocks    int   `json:"exclusive_locks"`
}

// BlockedQuery represents a query blocked by another transaction.
type BlockedQuery struct {
	ID            int64     `json:"id"`
	SnapshotID    int64     `json:"snapshot_id"`
	BlockedPID    int       `json:"blocked_pid"`
	BlockedUser   string    `json:"blocked_user"`
	BlockedQuery  string    `json:"blocked_query"`
	BlockedStart  time.Time `json:"blocked_start"`
	WaitDuration  float64   `json:"wait_duration_seconds"`
	BlockingPID   int       `json:"blocking_pid"`
	BlockingUser  string    `json:"blocking_user"`
	BlockingQuery string    `json:"blocking_query"`
	LockType      string    `json:"lock_type"`
	LockMode      string    `json:"lock_mode"`
	Relation      *string   `json:"relation,omitempty"`
}

// ExtendedDatabaseStats represents operational database metrics.
type ExtendedDatabaseStats struct {
	ID            int64  `json:"id"`
	SnapshotID    int64  `json:"snapshot_id"`
	DatabaseName  string `json:"database_name"`
	XactCommit    int64  `json:"xact_commit"`
	XactRollback  int64  `json:"xact_rollback"`
	TempFiles     int64  `json:"temp_files"`
	TempBytes     int64  `json:"temp_bytes"`
	Deadlocks     int64  `json:"deadlocks"`
	ConflLock     int64  `json:"confl_lock"`
	ConflSnapshot int64  `json:"confl_snapshot"`
}

// NotificationState records how an issue was last alerted on.
type NotificationState struct {
	InstanceID   int64      `json:"instance_id"`
	RuleID       string     `json:"rule_id"`
	TargetObject string     `json:"target_object"`
	Severity     string     `json:"severity"`
	NotifiedAt   time.Time  `json:"notified_at"`
	ClearedAt    *time.Time `json:"cleared_at,omitempty"`
}

package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elqsar/pganalyzer/internal/models"
)

func setupTestStorage(t *testing.T) *SQLiteStorage {
	t.Helper()

	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	storage, err := NewStorage(dbPath)
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}

	t.Cleanup(func() {
		storage.Close()
	})

	return storage
}

func TestNewStorage(t *testing.T) {
	t.Run("creates database and applies migrations", func(t *testing.T) {
		tmpDir := t.TempDir()
		dbPath := filepath.Join(tmpDir, "test.db")

		storage, err := NewStorage(dbPath)
		if err != nil {
			t.Fatalf("NewStorage failed: %v", err)
		}
		defer storage.Close()

		// Verify database file exists
		if _, err := os.Stat(dbPath); os.IsNotExist(err) {
			t.Error("Database file was not created")
		}

		// Verify migrations were applied
		ctx := context.Background()
		status, err := GetMigrationStatus(ctx, storage.DB())
		if err != nil {
			t.Fatalf("GetMigrationStatus failed: %v", err)
		}

		// Compare against the embedded set rather than a literal, so adding a
		// migration does not require editing this test.
		all, err := loadMigrations()
		if err != nil {
			t.Fatalf("loadMigrations failed: %v", err)
		}
		if len(status) != len(all) {
			t.Errorf("Expected %d migrations applied, got %d", len(all), len(status))
		}
	})

	t.Run("creates directory if not exists", func(t *testing.T) {
		tmpDir := t.TempDir()
		dbPath := filepath.Join(tmpDir, "nested", "dir", "test.db")

		storage, err := NewStorage(dbPath)
		if err != nil {
			t.Fatalf("NewStorage failed: %v", err)
		}
		defer storage.Close()

		if _, err := os.Stat(dbPath); os.IsNotExist(err) {
			t.Error("Database file was not created in nested directory")
		}
	})
}

func TestInstanceOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	t.Run("CreateInstance", func(t *testing.T) {
		inst := &models.Instance{
			Name:     "test-instance",
			Host:     "localhost",
			Port:     5432,
			Database: "testdb",
		}

		id, err := storage.CreateInstance(ctx, inst)
		if err != nil {
			t.Fatalf("CreateInstance failed: %v", err)
		}
		if id <= 0 {
			t.Errorf("Expected positive ID, got %d", id)
		}
	})

	t.Run("GetInstance", func(t *testing.T) {
		inst := &models.Instance{
			Name:     "get-test",
			Host:     "localhost",
			Port:     5433,
			Database: "getdb",
		}
		id, _ := storage.CreateInstance(ctx, inst)

		retrieved, err := storage.GetInstance(ctx, id)
		if err != nil {
			t.Fatalf("GetInstance failed: %v", err)
		}
		if retrieved == nil {
			t.Fatal("GetInstance returned nil")
		}
		if retrieved.Name != inst.Name {
			t.Errorf("Name mismatch: got %s, want %s", retrieved.Name, inst.Name)
		}
		if retrieved.Host != inst.Host {
			t.Errorf("Host mismatch: got %s, want %s", retrieved.Host, inst.Host)
		}
	})

	t.Run("GetInstance not found returns nil", func(t *testing.T) {
		retrieved, err := storage.GetInstance(ctx, 99999)
		if err != nil {
			t.Fatalf("GetInstance failed: %v", err)
		}
		if retrieved != nil {
			t.Error("Expected nil for non-existent instance")
		}
	})

	t.Run("GetInstanceByName", func(t *testing.T) {
		inst := &models.Instance{
			Name:     "named-instance",
			Host:     "localhost",
			Port:     5434,
			Database: "nameddb",
		}
		if _, err := storage.CreateInstance(ctx, inst); err != nil {
			t.Fatal(err)
		}

		retrieved, err := storage.GetInstanceByName(ctx, "named-instance")
		if err != nil {
			t.Fatalf("GetInstanceByName failed: %v", err)
		}
		if retrieved == nil {
			t.Fatal("GetInstanceByName returned nil")
		}
		if retrieved.Name != "named-instance" {
			t.Errorf("Name mismatch: got %s", retrieved.Name)
		}
	})

	t.Run("GetOrCreateInstance creates new", func(t *testing.T) {
		inst := &models.Instance{
			Name:     "getorcreate-new",
			Host:     "newhost",
			Port:     5435,
			Database: "newdb",
		}

		id, err := storage.GetOrCreateInstance(ctx, inst)
		if err != nil {
			t.Fatalf("GetOrCreateInstance failed: %v", err)
		}
		if id <= 0 {
			t.Errorf("Expected positive ID, got %d", id)
		}
	})

	t.Run("GetOrCreateInstance returns existing", func(t *testing.T) {
		inst := &models.Instance{
			Name:     "existing",
			Host:     "existhost",
			Port:     5436,
			Database: "existdb",
		}

		id1, _ := storage.CreateInstance(ctx, inst)
		id2, err := storage.GetOrCreateInstance(ctx, inst)
		if err != nil {
			t.Fatalf("GetOrCreateInstance failed: %v", err)
		}
		if id1 != id2 {
			t.Errorf("Expected same ID %d, got %d", id1, id2)
		}
	})

	t.Run("ListInstances", func(t *testing.T) {
		instances, err := storage.ListInstances(ctx)
		if err != nil {
			t.Fatalf("ListInstances failed: %v", err)
		}
		if len(instances) == 0 {
			t.Error("Expected at least one instance")
		}
	})
}

func TestSnapshotOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	// Create instance first
	inst := &models.Instance{
		Name:     "snapshot-test",
		Host:     "localhost",
		Port:     5432,
		Database: "snapdb",
	}
	instanceID, _ := storage.CreateInstance(ctx, inst)

	t.Run("CreateSnapshot", func(t *testing.T) {
		statsReset := time.Now().Add(-24 * time.Hour)
		snap := &models.Snapshot{
			InstanceID: instanceID,
			CapturedAt: time.Now(),
			PGVersion:  "15.1",
			StatsReset: &statsReset,
		}

		id, err := storage.CreateSnapshot(ctx, snap)
		if err != nil {
			t.Fatalf("CreateSnapshot failed: %v", err)
		}
		if id <= 0 {
			t.Errorf("Expected positive ID, got %d", id)
		}
	})

	t.Run("GetSnapshotByID", func(t *testing.T) {
		snap := &models.Snapshot{
			InstanceID: instanceID,
			CapturedAt: time.Now(),
			PGVersion:  "15.2",
		}
		id, _ := storage.CreateSnapshot(ctx, snap)

		retrieved, err := storage.GetSnapshotByID(ctx, id)
		if err != nil {
			t.Fatalf("GetSnapshotByID failed: %v", err)
		}
		if retrieved == nil {
			t.Fatal("GetSnapshotByID returned nil")
		}
		if retrieved.PGVersion != "15.2" {
			t.Errorf("PGVersion mismatch: got %s", retrieved.PGVersion)
		}
	})

	t.Run("GetLatestSnapshot", func(t *testing.T) {
		// Create older snapshot
		if _, err := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instanceID,
			CapturedAt: time.Now().Add(-1 * time.Hour),
			PGVersion:  "old",
		}); err != nil {
			t.Fatal(err)
		}

		// Create newer snapshot
		if _, err := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instanceID,
			CapturedAt: time.Now(),
			PGVersion:  "latest",
		}); err != nil {
			t.Fatal(err)
		}

		latest, err := storage.GetLatestSnapshot(ctx, instanceID)
		if err != nil {
			t.Fatalf("GetLatestSnapshot failed: %v", err)
		}
		if latest == nil {
			t.Fatal("GetLatestSnapshot returned nil")
		}
		if latest.PGVersion != "latest" {
			t.Errorf("Expected latest version, got %s", latest.PGVersion)
		}
	})

	t.Run("ListSnapshots", func(t *testing.T) {
		snapshots, err := storage.ListSnapshots(ctx, instanceID, 10)
		if err != nil {
			t.Fatalf("ListSnapshots failed: %v", err)
		}
		if len(snapshots) == 0 {
			t.Error("Expected at least one snapshot")
		}
	})
}

func TestQueryStatsOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	// Setup instance and snapshot
	instID, _ := storage.CreateInstance(ctx, &models.Instance{
		Name: "query-test", Host: "localhost", Port: 5432, Database: "querydb",
	})
	snapID, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
		InstanceID: instID, CapturedAt: time.Now(), PGVersion: "15",
	})

	t.Run("SaveQueryStats", func(t *testing.T) {
		stats := []models.QueryStat{
			{
				QueryID:        12345,
				Query:          "SELECT * FROM users",
				Calls:          100,
				TotalExecTime:  500.5,
				MeanExecTime:   5.005,
				MinExecTime:    1.0,
				MaxExecTime:    50.0,
				Rows:           1000,
				SharedBlksHit:  5000,
				SharedBlksRead: 100,
			},
			{
				QueryID:       67890,
				Query:         "SELECT * FROM orders",
				Calls:         50,
				TotalExecTime: 250.0,
				MeanExecTime:  5.0,
			},
		}

		err := storage.SaveQueryStats(ctx, snapID, stats)
		if err != nil {
			t.Fatalf("SaveQueryStats failed: %v", err)
		}
	})

	t.Run("GetQueryStats", func(t *testing.T) {
		stats, err := storage.GetQueryStats(ctx, snapID)
		if err != nil {
			t.Fatalf("GetQueryStats failed: %v", err)
		}
		if len(stats) != 2 {
			t.Errorf("Expected 2 stats, got %d", len(stats))
		}
	})

	t.Run("GetQueryStatsDelta", func(t *testing.T) {
		// Create another snapshot with incremented stats
		snapID2, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instID, CapturedAt: time.Now().Add(time.Hour), PGVersion: "15",
		})

		stats2 := []models.QueryStat{
			{
				QueryID:        12345,
				Query:          "SELECT * FROM users",
				Calls:          200, // +100
				TotalExecTime:  1000.5,
				MeanExecTime:   5.0025,
				Rows:           2000,
				SharedBlksHit:  10000,
				SharedBlksRead: 200,
			},
		}
		if err := storage.SaveQueryStats(ctx, snapID2, stats2); err != nil {
			t.Fatal(err)
		}

		deltas, err := storage.GetQueryStatsDelta(ctx, snapID, snapID2)
		if err != nil {
			t.Fatalf("GetQueryStatsDelta failed: %v", err)
		}

		if len(deltas) == 0 {
			t.Fatal("Expected at least one delta")
		}

		// Find the delta for query 12345
		var found bool
		for _, d := range deltas {
			if d.QueryID == 12345 {
				found = true
				if d.DeltaCalls != 100 {
					t.Errorf("Expected delta_calls=100, got %d", d.DeltaCalls)
				}
				break
			}
		}
		if !found {
			t.Error("Delta for query 12345 not found")
		}
	})

	t.Run("GetQueryStatsDelta handles stats reset", func(t *testing.T) {
		snapID3, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instID, CapturedAt: time.Now().Add(2 * time.Hour), PGVersion: "15",
		})

		// Simulate stats reset (lower values than before)
		statsReset := []models.QueryStat{
			{
				QueryID:       12345,
				Query:         "SELECT * FROM users",
				Calls:         10, // Lower than previous - indicates reset
				TotalExecTime: 50.0,
				MeanExecTime:  5.0,
			},
		}
		if err := storage.SaveQueryStats(ctx, snapID3, statsReset); err != nil {
			t.Fatal(err)
		}

		// Create a high-value snapshot to compare against
		snapID4, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instID, CapturedAt: time.Now().Add(3 * time.Hour), PGVersion: "15",
		})
		if err := storage.SaveQueryStats(ctx, snapID4, []models.QueryStat{
			{QueryID: 12345, Query: "SELECT * FROM users", Calls: 500, TotalExecTime: 2500.0},
		}); err != nil {
			t.Fatal(err)
		}

		// Delta from high to low should detect reset and use current values
		deltas, err := storage.GetQueryStatsDelta(ctx, snapID4, snapID3)
		if err != nil {
			t.Fatalf("GetQueryStatsDelta failed: %v", err)
		}

		for _, d := range deltas {
			if d.QueryID == 12345 {
				// When reset detected, delta equals current value
				if d.DeltaCalls != 10 {
					t.Errorf("Expected delta_calls=10 (current value on reset), got %d", d.DeltaCalls)
				}
				break
			}
		}
	})
}

func TestTableStatsOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, _ := storage.CreateInstance(ctx, &models.Instance{
		Name: "table-test", Host: "localhost", Port: 5432, Database: "tabledb",
	})
	snapID, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
		InstanceID: instID, CapturedAt: time.Now(), PGVersion: "15",
	})

	t.Run("SaveTableStats and GetTableStats", func(t *testing.T) {
		lastVac := time.Now().Add(-1 * time.Hour)
		stats := []models.TableStat{
			{
				SchemaName:  "public",
				RelName:     "users",
				SeqScan:     100,
				SeqTupRead:  10000,
				IdxScan:     500,
				IdxTupFetch: 5000,
				NLiveTup:    1000,
				NDeadTup:    50,
				LastVacuum:  &lastVac,
				TableSize:   1024 * 1024,
				IndexSize:   512 * 1024,
			},
		}

		err := storage.SaveTableStats(ctx, snapID, stats)
		if err != nil {
			t.Fatalf("SaveTableStats failed: %v", err)
		}

		retrieved, err := storage.GetTableStats(ctx, snapID)
		if err != nil {
			t.Fatalf("GetTableStats failed: %v", err)
		}
		if len(retrieved) != 1 {
			t.Errorf("Expected 1 stat, got %d", len(retrieved))
		}
		if retrieved[0].RelName != "users" {
			t.Errorf("RelName mismatch: got %s", retrieved[0].RelName)
		}
	})
}

func TestIndexStatsOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, _ := storage.CreateInstance(ctx, &models.Instance{
		Name: "index-test", Host: "localhost", Port: 5432, Database: "indexdb",
	})
	snapID, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
		InstanceID: instID, CapturedAt: time.Now(), PGVersion: "15",
	})

	t.Run("SaveIndexStats and GetIndexStats", func(t *testing.T) {
		statsSince := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
		stats := []models.IndexStat{
			{
				SchemaName:   "public",
				RelName:      "users",
				IndexRelName: "users_pkey",
				IdxScan:      1000,
				IdxTupRead:   1000,
				IdxTupFetch:  1000,
				IndexSize:    256 * 1024,
				IsUnique:     true,
				IsPrimary:    true,
			},
			{
				SchemaName:      "public",
				RelName:         "users",
				IndexRelName:    "idx_users_email",
				IdxScan:         0, // Unused index
				IndexSize:       128 * 1024,
				IsUnique:        false,
				IsPrimary:       false,
				AccessMethod:    "btree",
				IndexDef:        "CREATE INDEX idx_users_email ON public.users USING btree (email) INCLUDE (id)",
				KeyColumns:      "2:3126:100:0",
				IncludeColumns:  "1",
				Predicate:       "(email IS NOT NULL)",
				BacksForeignKey: true,
				IsExclusion:     true,
				IsPartitioned:   true,
				ParentIndex:     "parent_idx",
				StatsSince:      &statsSince,
			},
		}

		err := storage.SaveIndexStats(ctx, snapID, stats)
		if err != nil {
			t.Fatalf("SaveIndexStats failed: %v", err)
		}

		retrieved, err := storage.GetIndexStats(ctx, snapID)
		if err != nil {
			t.Fatalf("GetIndexStats failed: %v", err)
		}
		if len(retrieved) != 2 {
			t.Fatalf("Expected 2 stats, got %d", len(retrieved))
		}

		// Ordered by size, so the unused index comes second.
		got := retrieved[1]
		want := stats[1]
		if got.AccessMethod != want.AccessMethod || got.IndexDef != want.IndexDef ||
			got.KeyColumns != want.KeyColumns || got.IncludeColumns != want.IncludeColumns ||
			got.Predicate != want.Predicate || got.BacksForeignKey != want.BacksForeignKey ||
			!got.IsExclusion || !got.IsPartitioned || got.ParentIndex != want.ParentIndex {
			t.Errorf("index structure not round-tripped: got %+v", got)
		}
		if got.StatsSince == nil || !got.StatsSince.Equal(statsSince) {
			t.Errorf("StatsSince = %v, want %v", got.StatsSince, statsSince)
		}
		if retrieved[0].StatsSince != nil {
			t.Errorf("unset StatsSince should read back as nil, got %v", retrieved[0].StatsSince)
		}
	})
}

func TestSuggestionOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, _ := storage.CreateInstance(ctx, &models.Instance{
		Name: "suggest-test", Host: "localhost", Port: 5432, Database: "suggestdb",
	})

	t.Run("UpsertSuggestion creates new", func(t *testing.T) {
		sug := &models.Suggestion{
			InstanceID:   instID,
			RuleID:       "unused_index",
			Severity:     models.SeverityWarning,
			Title:        "Unused index detected",
			Description:  "Index idx_users_email has 0 scans",
			TargetObject: "public.users.idx_users_email",
			Metadata:     `{"days_unused": 30}`,
		}

		err := storage.UpsertSuggestion(ctx, sug)
		if err != nil {
			t.Fatalf("UpsertSuggestion failed: %v", err)
		}

		active, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		if len(active) != 1 {
			t.Errorf("Expected 1 active suggestion, got %d", len(active))
		}
	})

	t.Run("UpsertSuggestion updates existing", func(t *testing.T) {
		sug := &models.Suggestion{
			InstanceID:   instID,
			RuleID:       "unused_index",
			Severity:     models.SeverityCritical, // Changed severity
			Title:        "Unused index detected (updated)",
			Description:  "Index idx_users_email has 0 scans for 60 days",
			TargetObject: "public.users.idx_users_email",
			Metadata:     `{"days_unused": 60}`,
		}

		err := storage.UpsertSuggestion(ctx, sug)
		if err != nil {
			t.Fatalf("UpsertSuggestion update failed: %v", err)
		}

		active, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		if len(active) != 1 {
			t.Errorf("Expected still 1 active suggestion, got %d", len(active))
		}
		if active[0].Severity != models.SeverityCritical {
			t.Errorf("Severity not updated: got %s", active[0].Severity)
		}
	})

	t.Run("DismissSuggestion", func(t *testing.T) {
		active, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		if len(active) == 0 {
			t.Skip("No active suggestions to dismiss")
		}

		err := storage.DismissSuggestion(ctx, active[0].ID)
		if err != nil {
			t.Fatalf("DismissSuggestion failed: %v", err)
		}

		// Should no longer be in active list
		activeAfter, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		if len(activeAfter) != 0 {
			t.Error("Dismissed suggestion still in active list")
		}

		// But should still be retrievable by ID
		dismissed, _ := storage.GetSuggestionByID(ctx, active[0].ID)
		if dismissed.Status != models.StatusDismissed {
			t.Errorf("Status not updated: got %s", dismissed.Status)
		}

		// Undismiss restores back to active and clears dismissed_at
		if err := storage.UndismissSuggestion(ctx, active[0].ID); err != nil {
			t.Fatalf("UndismissSuggestion failed: %v", err)
		}
		restored, _ := storage.GetSuggestionByID(ctx, active[0].ID)
		if restored.Status != models.StatusActive {
			t.Errorf("Expected restored status 'active', got %s", restored.Status)
		}
		if restored.DismissedAt != nil {
			t.Errorf("Expected dismissed_at cleared, got %v", restored.DismissedAt)
		}
		// Re-dismiss to preserve expected state for subsequent subtests
		if err := storage.DismissSuggestion(ctx, active[0].ID); err != nil {
			t.Fatalf("re-dismiss failed: %v", err)
		}
	})

	t.Run("DismissSuggestion does not overwrite resolved", func(t *testing.T) {
		sug := &models.Suggestion{
			InstanceID:   instID,
			RuleID:       "resolved_guard",
			Severity:     models.SeverityInfo,
			Title:        "Resolved test",
			Description:  "Should not be overwritten by dismiss",
			TargetObject: "guard:1",
		}
		if err := storage.UpsertSuggestion(ctx, sug); err != nil {
			t.Fatal(err)
		}
		active, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		var id int64
		for _, a := range active {
			if a.RuleID == "resolved_guard" {
				id = a.ID
				break
			}
		}
		if err := storage.ResolveSuggestion(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := storage.DismissSuggestion(ctx, id); err != nil {
			t.Fatal(err)
		}
		got, _ := storage.GetSuggestionByID(ctx, id)
		if got.Status != models.StatusResolved {
			t.Errorf("expected resolved status to remain intact, got %s", got.Status)
		}
	})

	t.Run("PurgeOldSuggestions", func(t *testing.T) {
		// Backdate an old resolved suggestion and verify active and fresh ones stay.
		oldTime := utcTime(time.Now().Add(-45 * 24 * time.Hour))
		_, err := storage.writeDB.ExecContext(ctx, `
			INSERT INTO suggestions (instance_id, rule_id, severity, title, description, target_object, status, first_seen_at, last_seen_at, resolved_at)
			VALUES (?, 'old_resolved', 'warning', 'Old', 'Old', 'old:1', 'resolved', ?, ?, ?)
		`, instID, oldTime, oldTime, oldTime)
		if err != nil {
			t.Fatalf("inserting old resolved suggestion: %v", err)
		}

		purged, err := storage.PurgeOldSuggestions(ctx, 30*24*time.Hour)
		if err != nil {
			t.Fatalf("PurgeOldSuggestions failed: %v", err)
		}
		if purged != 1 {
			t.Errorf("PurgeOldSuggestions purged %d rows, want 1", purged)
		}
	})

	t.Run("UpsertSuggestion reactivates resolved", func(t *testing.T) {
		// Create and resolve a suggestion
		sug := &models.Suggestion{
			InstanceID:   instID,
			RuleID:       "slow_query",
			Severity:     models.SeverityWarning,
			Title:        "Slow query detected",
			Description:  "Query takes > 1000ms",
			TargetObject: "query:12345",
		}
		if err := storage.UpsertSuggestion(ctx, sug); err != nil {
			t.Fatal(err)
		}

		active, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		var slowQueryID int64
		for _, a := range active {
			if a.RuleID == "slow_query" {
				slowQueryID = a.ID
				break
			}
		}

		if err := storage.ResolveSuggestion(ctx, slowQueryID); err != nil {
			t.Fatal(err)
		}

		// Upserting again should reactivate
		if err := storage.UpsertSuggestion(ctx, sug); err != nil {
			t.Fatal(err)
		}

		reactivated, _ := storage.GetSuggestionByID(ctx, slowQueryID)
		if reactivated.Status != models.StatusActive {
			t.Errorf("Expected status 'active', got %s", reactivated.Status)
		}
	})

	t.Run("GetSuggestionsByStatus orders by severity", func(t *testing.T) {
		// Create suggestions with different severities
		if err := storage.UpsertSuggestion(ctx, &models.Suggestion{
			InstanceID: instID, RuleID: "info_rule", Severity: models.SeverityInfo,
			Title: "Info", Description: "Info desc", TargetObject: "target1",
		}); err != nil {
			t.Fatal(err)
		}
		if err := storage.UpsertSuggestion(ctx, &models.Suggestion{
			InstanceID: instID, RuleID: "critical_rule", Severity: models.SeverityCritical,
			Title: "Critical", Description: "Critical desc", TargetObject: "target2",
		}); err != nil {
			t.Fatal(err)
		}
		if err := storage.UpsertSuggestion(ctx, &models.Suggestion{
			InstanceID: instID, RuleID: "warning_rule", Severity: models.SeverityWarning,
			Title: "Warning", Description: "Warning desc", TargetObject: "target3",
		}); err != nil {
			t.Fatal(err)
		}

		active, _ := storage.GetSuggestionsByStatus(ctx, instID, models.StatusActive)
		if len(active) < 3 {
			t.Skip("Not enough suggestions for ordering test")
		}

		// First should be critical
		if active[0].Severity != models.SeverityCritical {
			t.Errorf("Expected first suggestion to be critical, got %s", active[0].Severity)
		}
	})
}

func TestExplainPlanOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	t.Run("SaveExplainPlan and GetExplainPlan", func(t *testing.T) {
		plan := &models.ExplainPlan{
			QueryID:    12345,
			PlanText:   "Seq Scan on users  (cost=0.00..10.00 rows=1000 width=100)",
			PlanJSON:   `{"Plan": {"Node Type": "Seq Scan"}}`,
			CapturedAt: time.Now(),
		}

		id, err := storage.SaveExplainPlan(ctx, plan)
		if err != nil {
			t.Fatalf("SaveExplainPlan failed: %v", err)
		}
		if id <= 0 {
			t.Errorf("Expected positive ID, got %d", id)
		}

		retrieved, err := storage.GetExplainPlan(ctx, 12345)
		if err != nil {
			t.Fatalf("GetExplainPlan failed: %v", err)
		}
		if retrieved == nil {
			t.Fatal("GetExplainPlan returned nil")
		}
		if retrieved.PlanText != plan.PlanText {
			t.Errorf("PlanText mismatch")
		}
	})

	t.Run("GetExplainPlan returns latest", func(t *testing.T) {
		// Save older plan
		if _, err := storage.SaveExplainPlan(ctx, &models.ExplainPlan{
			QueryID: 99999, PlanText: "old plan", CapturedAt: time.Now().Add(-time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		// Save newer plan
		if _, err := storage.SaveExplainPlan(ctx, &models.ExplainPlan{
			QueryID: 99999, PlanText: "new plan", CapturedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}

		retrieved, _ := storage.GetExplainPlan(ctx, 99999)
		if retrieved.PlanText != "new plan" {
			t.Errorf("Expected latest plan, got %s", retrieved.PlanText)
		}
	})
}

func TestPurgeOldSnapshots(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, _ := storage.CreateInstance(ctx, &models.Instance{
		Name: "purge-test", Host: "localhost", Port: 5432, Database: "purgedb",
	})

	// Create old snapshots
	for i := 0; i < 5; i++ {
		snapID, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instID,
			CapturedAt: time.Now().Add(-time.Duration(i+10) * 24 * time.Hour), // 10-14 days old
			PGVersion:  "15",
		})
		// Add some stats
		if err := storage.SaveQueryStats(ctx, snapID, []models.QueryStat{
			{QueryID: int64(i), Query: "SELECT 1", Calls: 1, TotalExecTime: 1, MeanExecTime: 1},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Create new snapshots
	for i := 0; i < 3; i++ {
		if _, err := storage.CreateSnapshot(ctx, &models.Snapshot{
			InstanceID: instID,
			CapturedAt: time.Now().Add(-time.Duration(i) * time.Hour), // 0-2 hours old
			PGVersion:  "15",
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Purge snapshots older than 7 days
	deleted, err := storage.PurgeOldSnapshots(ctx, 7*24*time.Hour)
	if err != nil {
		t.Fatalf("PurgeOldSnapshots failed: %v", err)
	}
	if deleted != 5 {
		t.Errorf("Expected 5 deleted, got %d", deleted)
	}

	// Verify remaining snapshots
	remaining, _ := storage.ListSnapshots(ctx, instID, 100)
	if len(remaining) != 3 {
		t.Errorf("Expected 3 remaining snapshots, got %d", len(remaining))
	}
}

func TestMigrations(t *testing.T) {
	t.Run("migrations are idempotent", func(t *testing.T) {
		tmpDir := t.TempDir()
		dbPath := filepath.Join(tmpDir, "test.db")

		// First run
		storage1, err := NewStorage(dbPath)
		if err != nil {
			t.Fatalf("First NewStorage failed: %v", err)
		}
		storage1.Close()

		// Second run should not fail
		storage2, err := NewStorage(dbPath)
		if err != nil {
			t.Fatalf("Second NewStorage failed: %v", err)
		}
		defer storage2.Close()
	})

	t.Run("rollback removes migration", func(t *testing.T) {
		tmpDir := t.TempDir()
		dbPath := filepath.Join(tmpDir, "test.db")

		storage, _ := NewStorage(dbPath)
		ctx := context.Background()

		statusBefore, _ := GetMigrationStatus(ctx, storage.DB())
		beforeCount := len(statusBefore)

		err := Rollback(ctx, storage.DB())
		if err != nil {
			t.Fatalf("Rollback failed: %v", err)
		}

		statusAfter, _ := GetMigrationStatus(ctx, storage.DB())
		if len(statusAfter) != beforeCount-1 {
			t.Errorf("Expected %d migrations after rollback, got %d", beforeCount-1, len(statusAfter))
		}

		storage.Close()
	})
}

func TestCascadeDeletes(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, _ := storage.CreateInstance(ctx, &models.Instance{
		Name: "cascade-test", Host: "localhost", Port: 5432, Database: "cascadedb",
	})

	snapID, _ := storage.CreateSnapshot(ctx, &models.Snapshot{
		InstanceID: instID, CapturedAt: time.Now().Add(-30 * 24 * time.Hour), PGVersion: "15",
	})

	// Add related data
	if err := storage.SaveQueryStats(ctx, snapID, []models.QueryStat{
		{QueryID: 1, Query: "SELECT 1", Calls: 1, TotalExecTime: 1, MeanExecTime: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveTableStats(ctx, snapID, []models.TableStat{
		{SchemaName: "public", RelName: "test"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveIndexStats(ctx, snapID, []models.IndexStat{
		{SchemaName: "public", RelName: "test", IndexRelName: "test_pkey"},
	}); err != nil {
		t.Fatal(err)
	}

	// Purge should cascade delete all related stats
	deleted, err := storage.PurgeOldSnapshots(ctx, 24*time.Hour)
	if err != nil {
		t.Fatalf("PurgeOldSnapshots failed: %v", err)
	}
	if deleted != 1 {
		t.Errorf("Expected 1 deleted, got %d", deleted)
	}

	// Verify stats are gone
	queryStats, _ := storage.GetQueryStats(ctx, snapID)
	if len(queryStats) != 0 {
		t.Error("Query stats should be cascade deleted")
	}

	tableStats, _ := storage.GetTableStats(ctx, snapID)
	if len(tableStats) != 0 {
		t.Error("Table stats should be cascade deleted")
	}

	indexStats, _ := storage.GetIndexStats(ctx, snapID)
	if len(indexStats) != 0 {
		t.Error("Index stats should be cascade deleted")
	}
}

func TestCurrentQueryStatsOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instanceID, err := storage.CreateInstance(ctx, &models.Instance{
		Name:     "current-query-stats",
		Host:     "localhost",
		Port:     5432,
		Database: "testdb",
	})
	if err != nil {
		t.Fatalf("CreateInstance failed: %v", err)
	}

	initial := []models.QueryStat{
		{QueryID: 1, Query: "SELECT 1", Calls: 10, TotalExecTime: 100, MeanExecTime: 10},
		{QueryID: 2, Query: "SELECT 2", Calls: 20, TotalExecTime: 200, MeanExecTime: 10},
	}

	if err := storage.SaveCurrentQueryStats(ctx, instanceID, initial); err != nil {
		t.Fatalf("SaveCurrentQueryStats failed: %v", err)
	}

	got, err := storage.GetCurrentQueryStats(ctx, instanceID)
	if err != nil {
		t.Fatalf("GetCurrentQueryStats failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Expected 2 current query stats, got %d", len(got))
	}

	// Save a reduced set and ensure stale entries are removed.
	if err := storage.SaveCurrentQueryStats(ctx, instanceID, initial[:1]); err != nil {
		t.Fatalf("SaveCurrentQueryStats (second call) failed: %v", err)
	}
	got, err = storage.GetCurrentQueryStats(ctx, instanceID)
	if err != nil {
		t.Fatalf("GetCurrentQueryStats (second call) failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Expected 1 current query stat after stale cleanup, got %d", len(got))
	}
	if got[0].QueryID != 1 {
		t.Fatalf("Expected remaining query ID 1, got %d", got[0].QueryID)
	}
}

// TestQueryStatsUniquePerSnapshot covers the identity invariant behind
// GetQueryStatsDelta. pg_stat_statements keys rows by (userid, dbid, queryid,
// toplevel), so one queryid can arrive several times; collection now aggregates by
// queryid, and the schema enforces that. Without it the delta's join on queryid alone
// multiplies rows and inflates every derived metric.
func TestQueryStatsUniquePerSnapshot(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, err := storage.CreateInstance(ctx, &models.Instance{
		Name: "dup-test", Host: "localhost", Port: 5432, Database: "dupdb",
	})
	if err != nil {
		t.Fatalf("CreateInstance failed: %v", err)
	}

	from, err := storage.CreateSnapshot(ctx, &models.Snapshot{
		InstanceID: instID, CapturedAt: time.Now().Add(-time.Minute), PGVersion: "15",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot failed: %v", err)
	}
	to, err := storage.CreateSnapshot(ctx, &models.Snapshot{
		InstanceID: instID, CapturedAt: time.Now(), PGVersion: "15",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot failed: %v", err)
	}

	t.Run("rejects duplicate queryid within a snapshot", func(t *testing.T) {
		dupes := []models.QueryStat{
			{QueryID: 42, Query: "SELECT 1", Calls: 10, TotalExecTime: 100, MeanExecTime: 10},
			{QueryID: 42, Query: "SELECT 1", Calls: 5, TotalExecTime: 50, MeanExecTime: 10},
		}
		if err := storage.SaveQueryStats(ctx, from, dupes); err == nil {
			t.Error("expected a uniqueness violation for two rows with the same queryid")
		}
	})

	t.Run("delta returns one row per queryid", func(t *testing.T) {
		if err := storage.SaveQueryStats(ctx, from, []models.QueryStat{
			{QueryID: 42, Query: "SELECT 1", Calls: 10, TotalExecTime: 100, MeanExecTime: 10},
		}); err != nil {
			t.Fatalf("SaveQueryStats failed: %v", err)
		}
		if err := storage.SaveQueryStats(ctx, to, []models.QueryStat{
			{QueryID: 42, Query: "SELECT 1", Calls: 25, TotalExecTime: 300, MeanExecTime: 12},
		}); err != nil {
			t.Fatalf("SaveQueryStats failed: %v", err)
		}

		deltas, err := storage.GetQueryStatsDelta(ctx, from, to)
		if err != nil {
			t.Fatalf("GetQueryStatsDelta failed: %v", err)
		}
		if len(deltas) != 1 {
			t.Fatalf("deltas = %d, want 1", len(deltas))
		}
		if deltas[0].DeltaCalls != 15 {
			t.Errorf("DeltaCalls = %d, want 15", deltas[0].DeltaCalls)
		}
		if deltas[0].DeltaTotalTime != 200 {
			t.Errorf("DeltaTotalTime = %v, want 200", deltas[0].DeltaTotalTime)
		}
	})
}

// TestSnapshotCoverageOperations verifies the coverage bookkeeping that lets analysis
// tell "observed and clean" apart from "never collected".
func TestSnapshotCoverageOperations(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()

	instID, err := storage.CreateInstance(ctx, &models.Instance{
		Name: "coverage-test", Host: "localhost", Port: 5432, Database: "covdb",
	})
	if err != nil {
		t.Fatalf("CreateInstance failed: %v", err)
	}

	older := time.Now().Add(-10 * time.Minute)
	newer := time.Now()
	oldSnap, _ := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: older, PGVersion: "15"})
	newSnap, _ := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: newer, PGVersion: "15"})

	// table_stats ran only on the older snapshot; query_stats ran on both.
	for _, rec := range []struct {
		snap      int64
		collector string
		status    string
	}{
		{oldSnap, "table_stats", models.CollectorStatusSuccess},
		{oldSnap, "query_stats", models.CollectorStatusSuccess},
		{newSnap, "query_stats", models.CollectorStatusSuccess},
		{newSnap, "bloat", models.CollectorStatusError},
	} {
		if err := storage.RecordCollectorRun(ctx, rec.snap, rec.collector, rec.status, time.Now(), ""); err != nil {
			t.Fatalf("RecordCollectorRun failed: %v", err)
		}
	}

	t.Run("resolves each domain to its own latest snapshot", func(t *testing.T) {
		got, err := storage.GetLatestSnapshotWithCollector(ctx, instID, "table_stats", time.Time{})
		if err != nil {
			t.Fatalf("GetLatestSnapshotWithCollector failed: %v", err)
		}
		if got == nil || got.ID != oldSnap {
			t.Errorf("table_stats resolved to %v, want snapshot %d", got, oldSnap)
		}

		got, err = storage.GetLatestSnapshotWithCollector(ctx, instID, "query_stats", time.Time{})
		if err != nil {
			t.Fatalf("GetLatestSnapshotWithCollector failed: %v", err)
		}
		if got == nil || got.ID != newSnap {
			t.Errorf("query_stats resolved to %v, want snapshot %d", got, newSnap)
		}
	})

	t.Run("a failed collector does not count as coverage", func(t *testing.T) {
		got, err := storage.GetLatestSnapshotWithCollector(ctx, instID, "bloat", time.Time{})
		if err != nil {
			t.Fatalf("GetLatestSnapshotWithCollector failed: %v", err)
		}
		if got != nil {
			t.Errorf("bloat resolved to snapshot %d, want none", got.ID)
		}
	})

	t.Run("notAfter keeps historical analysis historical", func(t *testing.T) {
		got, err := storage.GetLatestSnapshotWithCollector(ctx, instID, "query_stats", older)
		if err != nil {
			t.Fatalf("GetLatestSnapshotWithCollector failed: %v", err)
		}
		if got == nil || got.ID != oldSnap {
			t.Errorf("bounded lookup resolved to %v, want snapshot %d", got, oldSnap)
		}
	})

	t.Run("re-running a collector updates its row", func(t *testing.T) {
		if err := storage.RecordCollectorRun(ctx, newSnap, "bloat", models.CollectorStatusSuccess, time.Now(), ""); err != nil {
			t.Fatalf("RecordCollectorRun failed: %v", err)
		}
		rows, err := storage.GetSnapshotCollectors(ctx, newSnap)
		if err != nil {
			t.Fatalf("GetSnapshotCollectors failed: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("rows = %d, want 2 (query_stats and bloat)", len(rows))
		}
		for _, row := range rows {
			if row.Collector == "bloat" && row.Status != models.CollectorStatusSuccess {
				t.Errorf("bloat status = %q, want success after re-run", row.Status)
			}
		}
	})
}

func TestFileStorageReadDBQueryOnly(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "readonly_check.db")
	storage, err := NewStorage(dbPath)
	if err != nil {
		t.Fatalf("NewStorage() error = %v", err)
	}
	defer storage.Close()

	// readDB must enforce query_only(ON) and reject writes.
	if _, err := storage.ReadDB().ExecContext(ctx, `
		INSERT INTO instances (name, host, port, database) VALUES ('bad', 'h', 5432, 'd')
	`); err == nil {
		t.Fatal("expected readDB to reject INSERT under PRAGMA query_only(ON)")
	}
}

func createTestInstanceID(t *testing.T, storage *SQLiteStorage) int64 {
	t.Helper()
	id, err := storage.CreateInstance(context.Background(), &models.Instance{
		Name: "test-inst", Host: "localhost", Port: 5432, Database: "testdb",
	})
	if err != nil {
		t.Fatalf("CreateInstance failed: %v", err)
	}
	return id
}

func TestCurrentIndexStatsMigration024Fields(t *testing.T) {
	ctx := context.Background()
	storage := setupTestStorage(t)
	instID := createTestInstanceID(t, storage)

	statsSince := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	want := models.IndexStat{
		SchemaName:      "public",
		RelName:         "orders",
		IndexRelName:    "idx_orders_status",
		IdxScan:         42,
		IdxTupRead:      100,
		IdxTupFetch:     90,
		IndexSize:       65536,
		IsUnique:        false,
		IsPrimary:       false,
		AccessMethod:    "btree",
		IndexDef:        "CREATE INDEX idx_orders_status ON public.orders USING btree (status) INCLUDE (created_at) WHERE (status <> 'archived')",
		KeyColumns:      "status",
		IncludeColumns:  "created_at",
		Expressions:     "",
		Predicate:       "(status <> 'archived')",
		BacksForeignKey: true,
		IsExclusion:     true,
		IsPartitioned:   true,
		ParentIndex:     "parent_idx",
		StatsSince:      &statsSince,
	}

	if err := storage.SaveCurrentIndexStats(ctx, instID, []models.IndexStat{want}); err != nil {
		t.Fatalf("SaveCurrentIndexStats() error = %v", err)
	}
	got, err := storage.GetCurrentIndexStats(ctx, instID)
	if err != nil {
		t.Fatalf("GetCurrentIndexStats() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d rows, want 1", len(got))
	}
	g := got[0]
	if g.AccessMethod != want.AccessMethod || g.IndexDef != want.IndexDef ||
		g.KeyColumns != want.KeyColumns || g.IncludeColumns != want.IncludeColumns ||
		g.Predicate != want.Predicate || !g.BacksForeignKey ||
		!g.IsExclusion || !g.IsPartitioned || g.ParentIndex != want.ParentIndex ||
		g.StatsSince == nil || !g.StatsSince.Equal(statsSince) {
		t.Fatalf("GetCurrentIndexStats() = %+v, want %+v", g, want)
	}
}

func TestCurrentBlockedQueriesMultipleBlockers(t *testing.T) {
	ctx := context.Background()
	storage := setupTestStorage(t)
	instID := createTestInstanceID(t, storage)
	now := time.Now().UTC().Round(time.Second)

	queries := []models.BlockedQuery{
		{BlockedPID: 100, BlockedUser: "app", BlockedQuery: "ALTER TABLE t ...", BlockedStart: now, WaitDuration: 15, BlockingPID: 201, BlockingUser: "u1", LockType: "relation", LockMode: "AccessExclusiveLock"},
		{BlockedPID: 100, BlockedUser: "app", BlockedQuery: "ALTER TABLE t ...", BlockedStart: now, WaitDuration: 15, BlockingPID: 202, BlockingUser: "u2", LockType: "relation", LockMode: "AccessExclusiveLock"},
	}
	if err := storage.SaveCurrentBlockedQueries(ctx, instID, queries); err != nil {
		t.Fatalf("SaveCurrentBlockedQueries() error = %v", err)
	}
	got, err := storage.GetCurrentBlockedQueries(ctx, instID)
	if err != nil {
		t.Fatalf("GetCurrentBlockedQueries() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d blocked query rows, want 2 (both blockers preserved)", len(got))
	}
}

func TestGetQueryStatsDeltaResetConsistency(t *testing.T) {
	ctx := context.Background()
	storage := setupTestStorage(t)
	instID := createTestInstanceID(t, storage)

	t1 := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	r1 := t1.Add(-24 * time.Hour)
	r2 := t1.Add(30 * time.Minute)

	// Case 1: pg_stat_statements_reset() changed stats_reset AND calls surpassed baseline.
	s1, err := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: t1, StatsReset: &r1})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: t2, StatsReset: &r2})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveQueryStats(ctx, s1, []models.QueryStat{
		{QueryID: 1, Query: "SELECT 1", Calls: 100, TotalExecTime: 1000, Rows: 100, SharedBlksHit: 500, SharedBlksRead: 10},
	}); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveQueryStats(ctx, s2, []models.QueryStat{
		{QueryID: 1, Query: "SELECT 1", Calls: 150, TotalExecTime: 1500, Rows: 150, SharedBlksHit: 750, SharedBlksRead: 15},
	}); err != nil {
		t.Fatal(err)
	}
	deltas, err := storage.GetQueryStatsDelta(ctx, s1, s2)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas) != 1 || deltas[0].DeltaCalls != 150 || deltas[0].DeltaTotalTime != 1500 || deltas[0].DeltaRows != 150 {
		t.Fatalf("snapshot stats_reset delta = %+v, want full post-reset totals (150/1500/150)", deltas)
	}

	// Case 2: same stats_reset, single-query eviction: calls dropped, rows exceeded baseline.
	// All 5 columns must take post-reset totals uniformly instead of mixing columns.
	s3, err := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: t2.Add(time.Hour), StatsReset: &r2})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveQueryStats(ctx, s3, []models.QueryStat{
		{QueryID: 1, Query: "SELECT 1", Calls: 20, TotalExecTime: 200, Rows: 200, SharedBlksHit: 900, SharedBlksRead: 20},
	}); err != nil {
		t.Fatal(err)
	}
	deltas, err = storage.GetQueryStatsDelta(ctx, s2, s3)
	if err != nil {
		t.Fatal(err)
	}
	if len(deltas) != 1 || deltas[0].DeltaCalls != 20 || deltas[0].DeltaRows != 200 || deltas[0].DeltaBlksHit != 900 {
		t.Fatalf("eviction reset delta = %+v, want uniform post-reset totals (calls=20, rows=200, hit=900)", deltas)
	}
}

func TestUTCTimestampOrderingAcrossTimezones(t *testing.T) {
	ctx := context.Background()
	storage := setupTestStorage(t)
	instID := createTestInstanceID(t, storage)

	cest := time.FixedZone("CEST", 2*3600)
	// 11:00+0200 == 09:00Z (earlier); 10:00Z == 12:00+0200 (later).
	earlierLocal := time.Date(2026, 7, 1, 11, 0, 0, 0, cest)
	laterUTC := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

	id1, err := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: earlierLocal})
	if err != nil {
		t.Fatal(err)
	}
	id2, err := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instID, CapturedAt: laterUTC})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.RecordCollectorRun(ctx, id1, "query_stats", models.CollectorStatusSuccess, earlierLocal, ""); err != nil {
		t.Fatal(err)
	}
	if err := storage.RecordCollectorRun(ctx, id2, "query_stats", models.CollectorStatusSuccess, laterUTC, ""); err != nil {
		t.Fatal(err)
	}

	latest, err := storage.GetLatestSnapshot(ctx, instID)
	if err != nil || latest == nil || latest.ID != id2 {
		t.Fatalf("GetLatestSnapshot() = %+v, want id %d (10:00Z > 11:00+0200)", latest, id2)
	}
	earliest, err := storage.GetEarliestSnapshotWithCollector(ctx, instID, "query_stats", time.Time{})
	if err != nil || earliest == nil || earliest.ID != id1 {
		t.Fatalf("GetEarliestSnapshotWithCollector(zero) = %+v, want id %d", earliest, id1)
	}
	bounded, err := storage.GetLatestSnapshotWithCollector(ctx, instID, "query_stats", time.Date(2026, 7, 1, 9, 30, 0, 0, time.UTC))
	if err != nil || bounded == nil || bounded.ID != id1 {
		t.Fatalf("GetLatestSnapshotWithCollector(09:30Z) = %+v, want id %d", bounded, id1)
	}
}

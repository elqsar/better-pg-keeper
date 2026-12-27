//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elqsar/pganalyzer/internal/analyzer"
	"github.com/elqsar/pganalyzer/internal/models"
	"github.com/elqsar/pganalyzer/internal/postgres"
	"github.com/elqsar/pganalyzer/internal/storage/sqlite"
	"github.com/elqsar/pganalyzer/internal/suggester"
	"github.com/elqsar/pganalyzer/internal/suggester/rules"
)

// TestSuggestedIndexDropsWork runs the SQL of every index drop suggested for a
// schema with partitions and constraints: PostgreSQL must accept all of them.
func TestSuggestedIndexDropsWork(t *testing.T) {
	host := os.Getenv("POSTGRES_HOST")
	if host == "" {
		t.Skip("set POSTGRES_HOST to run the PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	port, err := strconv.Atoi(envOr("POSTGRES_PORT", "5432"))
	if err != nil {
		t.Fatal(err)
	}
	pg, err := postgres.NewClient(postgres.ClientConfig{
		Host: host, Port: port, Database: envOr("POSTGRES_DATABASE", "testdb"),
		User: envOr("POSTGRES_USER", "postgres"), Password: envOr("POSTGRES_PASSWORD", "postgres"),
		SSLMode: envOr("POSTGRES_SSLMODE", "disable"), ConnectTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })

	const schema = "pgk_index_drop"
	conn, err := pgx.Connect(ctx, fmt.Sprintf("host=%s port=%d dbname=%s user=%s password=%s sslmode=%s",
		host, port, envOr("POSTGRES_DATABASE", "testdb"), envOr("POSTGRES_USER", "postgres"),
		envOr("POSTGRES_PASSWORD", "postgres"), envOr("POSTGRES_SSLMODE", "disable")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		conn.Close(context.Background())
	})
	for _, stmt := range []string{
		"DROP SCHEMA IF EXISTS " + schema + " CASCADE",
		"CREATE SCHEMA " + schema,
		"SET search_path TO " + schema,
		// events has a plain partition and one that is partitioned again.
		"CREATE TABLE events (id int, kind int, at int, note int) PARTITION BY RANGE (id)",
		"CREATE TABLE events_1 PARTITION OF events FOR VALUES FROM (0) TO (100000)",
		"CREATE TABLE events_2 PARTITION OF events FOR VALUES FROM (100000) TO (200000) PARTITION BY RANGE (id)",
		"CREATE TABLE events_2a PARTITION OF events_2 FOR VALUES FROM (100000) TO (200000)",
		"CREATE INDEX events_unused ON events (at)",
		"CREATE INDEX events_kind ON events (kind)",
		"CREATE INDEX events_kind_at ON events (kind, at)",
		"CREATE INDEX events_note ON events (note)",
		// Only on one partition, so it can be dropped alone.
		"CREATE INDEX events_1_local ON events_1 (at, note)",
		"INSERT INTO events SELECT g, g, g, g FROM generate_series(1, 150000) g",
		"CREATE TABLE bookings (during int4range, room int, EXCLUDE USING gist (during WITH &&))",
		"CREATE INDEX bookings_room ON bookings (room)",
		"ANALYZE",
		// Use events_note on one partition only.
		"SET enable_seqscan = off",
		"SELECT count(*) FROM events WHERE id < 100000 AND note = 5",
		"RESET enable_seqscan",
		"SELECT pg_stat_force_next_flush()",
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			// Added in PostgreSQL 15; older versions flush after a second.
			if strings.Contains(stmt, "pg_stat_force_next_flush") {
				time.Sleep(1500 * time.Millisecond)
				_, _ = conn.Exec(ctx, "SELECT 1")
				continue
			}
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	collect := func() map[string]models.IndexStat {
		t.Helper()
		all, err := pg.GetStatIndexes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]models.IndexStat{}
		for _, s := range all {
			if s.SchemaName == schema {
				byName[s.IndexRelName] = s
			}
		}
		return byName
	}
	stats := collect()
	for deadline := time.Now().Add(10 * time.Second); stats["events_note"].IdxScan == 0 && time.Now().Before(deadline); stats = collect() {
		time.Sleep(200 * time.Millisecond)
	}

	note, part1, part2 := stats["events_note"], stats["events_1_note_idx"], stats["events_2a_note_idx"]
	if !note.IsPartitioned || note.RelName != "events" || note.IdxScan != 1 || note.IndexSize != part1.IndexSize+part2.IndexSize || note.IndexSize == 0 {
		t.Errorf("events_note = %+v, want the scans and sizes of %+v and %+v combined", note, part1, part2)
	}
	if part1.ParentIndex != "events_note" || part2.ParentIndex != "events_2_note_idx" {
		t.Errorf("parents = %q and %q", part1.ParentIndex, part2.ParentIndex)
	}
	if _, ok := stats["events_2_note_idx"]; ok {
		t.Error("an intermediate partitioned index should not be listed separately")
	}
	if !stats["bookings_during_excl"].IsExclusion {
		t.Errorf("bookings_during_excl = %+v, want an exclusion index", stats["bookings_during_excl"])
	}

	// Pretend scans have been counted long enough to judge unused indexes.
	since := time.Now().Add(-60 * 24 * time.Hour)
	var list []models.IndexStat
	for _, s := range stats {
		s.StatsSince = &since
		list = append(list, s)
	}
	storage, err := sqlite.NewStorage(t.TempDir() + "/drop.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { storage.Close() })
	instanceID, err := storage.CreateInstance(ctx, &models.Instance{Name: "index-drop", Host: host, Port: port})
	if err != nil {
		t.Fatal(err)
	}
	snapID, err := storage.CreateSnapshot(ctx, &models.Snapshot{InstanceID: instanceID, CapturedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveIndexStats(ctx, snapID, list); err != nil {
		t.Fatal(err)
	}
	issues, err := analyzer.NewIndexAnalyzer(storage, nil).Analyze(ctx, snapID)
	if err != nil {
		t.Fatal(err)
	}
	analysis := &analyzer.AnalysisResult{IndexIssues: issues}

	sqlBlock := regexp.MustCompile("(?s)```sql\n(.*?)```")
	drops := map[string]string{} // index -> SQL
	for _, rule := range []suggester.Rule{
		rules.NewUnusedIndexRule(suggester.DefaultConfig()), rules.NewDuplicateIndexRule(suggester.DefaultConfig()),
	} {
		suggestions, err := rule.Evaluate(ctx, analysis)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range suggestions {
			name := s.Metadata["index_name"].(string)
			if rule.ID() == "duplicate_index" && name != "events_kind" {
				t.Errorf("%s reported as a duplicate of %v", name, s.Metadata["duplicate_of"])
			}
			m := sqlBlock.FindStringSubmatch(s.Description)
			if m == nil {
				t.Fatalf("no SQL in suggestion for %s:\n%s", name, s.Description)
			}
			drops[name] = m[1]
		}
	}
	var names []string
	for name := range drops {
		names = append(names, name)
	}
	slices.Sort(names)
	want := []string{"bookings_room", "events_1_local", "events_kind", "events_kind_at", "events_unused"}
	if !slices.Equal(names, want) {
		t.Errorf("suggested drops = %v, want %v", names, want)
	}

	if _, err := conn.Exec(ctx, `DROP INDEX CONCURRENTLY events_unused`); err == nil {
		t.Error("PostgreSQL now drops partitioned indexes concurrently; the advice can be simplified")
	}
	for _, name := range names {
		if _, err := conn.PgConn().Exec(ctx, drops[name]).ReadAll(); err != nil {
			t.Errorf("suggested SQL for %s fails: %v\n%s", name, err, drops[name])
		}
	}
	after := collect()
	for _, name := range append(names, "events_1_at_idx", "events_2a_at_idx") {
		if _, ok := after[name]; ok {
			t.Errorf("%s still exists after its drop", name)
		}
	}
}

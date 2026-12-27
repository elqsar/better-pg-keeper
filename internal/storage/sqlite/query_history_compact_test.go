package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/elqsar/pganalyzer/internal/models"
	"github.com/elqsar/pganalyzer/internal/verify"
)

func historyInstance(t *testing.T, storage *SQLiteStorage) int64 {
	t.Helper()
	id, err := storage.CreateInstance(context.Background(), &models.Instance{Name: "h", Host: "h", Port: 5432, Database: "d"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// addHistory records samples as if they were collected at the given time.
func addHistory(t *testing.T, storage *SQLiteStorage, instanceID int64, at time.Time, stats ...models.QueryStat) {
	t.Helper()
	ctx := context.Background()
	tx, err := storage.writeDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	w, err := newHistoryWriter(ctx, tx, instanceID, utcTime(at))
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	for i := range stats {
		if err := w.add(ctx, &stats[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, storage *SQLiteStorage, query string, args ...any) int {
	t.Helper()
	var n int
	if err := storage.writeDB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestQueryHistoryExtendsUnchangedSamples(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()
	inst := historyInstance(t, storage)
	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	idle := models.QueryStat{QueryID: 1, Query: "SELECT idle", Calls: 5, TotalExecTime: 50, MeanExecTime: 10}
	for m := range 61 {
		busy := models.QueryStat{QueryID: 2, Query: "SELECT busy", Calls: int64(m), TotalExecTime: float64(m)}
		addHistory(t, storage, inst, start.Add(time.Duration(m)*time.Minute), idle, busy)
	}
	idle.Calls, idle.TotalExecTime = 6, 60
	addHistory(t, storage, inst, start.Add(61*time.Minute), idle)

	busy, err := storage.GetQueryHistory(ctx, inst, 2, time.Time{}, time.Time{}, 1000, 0)
	if err != nil || len(busy) != 61 {
		t.Fatalf("busy query has %d samples (%v), want 61", len(busy), err)
	}
	got, err := storage.GetQueryHistory(ctx, inst, 1, time.Time{}, time.Time{}, 1000, 0)
	if err != nil || len(got) != 2 {
		t.Fatalf("idle query has %d samples (%v), want 2: %+v", len(got), err, got)
	}
	if got[0].Calls != 6 || got[1].Calls != 5 || !got[1].SampledAt.Equal(start) || !got[1].LastSeenAt.Equal(start.Add(time.Hour)) {
		t.Errorf("samples = %+v, want 5 calls from 12:00 to 13:00, then 6", got)
	}
	if got[0].Query != "SELECT idle" || got[1].Query != "SELECT idle" {
		t.Errorf("query text lost: %+v", got)
	}
	if n := count(t, storage, `SELECT count(*) FROM query_texts`); n != 2 {
		t.Errorf("%d stored texts, want one per query", n)
	}
	if n := count(t, storage, `SELECT count(*) FROM query_history WHERE query != ''`); n != 0 {
		t.Errorf("%d samples carry their own text", n)
	}

	// A range inside the idle hour finds the sample covering it; one before
	// the first sample finds nothing.
	mid, err := storage.GetQueryHistory(ctx, inst, 1, start.Add(20*time.Minute), start.Add(30*time.Minute), 10, 0)
	if err != nil || len(mid) != 1 || mid[0].Calls != 5 {
		t.Errorf("range inside the idle hour = %+v, %v", mid, err)
	}
	none, err := storage.GetQueryHistory(ctx, inst, 1, start.Add(-time.Hour), start.Add(-time.Minute), 10, 0)
	if err != nil || len(none) != 0 {
		t.Errorf("range before the first sample = %+v, %v", none, err)
	}
}

func TestPurgeQueryHistoryInBatches(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()
	inst := historyInstance(t, storage)
	now := time.Now()

	// Query 1 has 25 old samples and one recent, query 2 only old ones, and
	// query 3 has been idle since before the cutoff but is still tracked.
	for i := range 25 {
		at := now.Add(-50*time.Hour + time.Duration(i)*time.Minute)
		addHistory(t, storage, inst, at,
			models.QueryStat{QueryID: 1, Query: "one", Calls: int64(i)},
			models.QueryStat{QueryID: 2, Query: "two", Calls: int64(i)},
			models.QueryStat{QueryID: 3, Query: "three", Calls: 7})
	}
	addHistory(t, storage, inst, now,
		models.QueryStat{QueryID: 1, Query: "one", Calls: 99},
		models.QueryStat{QueryID: 3, Query: "three", Calls: 7})

	deleted, err := storage.purgeQueryHistory(ctx, 24*time.Hour, 7)
	if err != nil || deleted != 50 {
		t.Fatalf("purged %d (%v), want 50", deleted, err)
	}
	for id, want := range map[int64]int{1: 1, 2: 0, 3: 1} {
		if n := count(t, storage, `SELECT count(*) FROM query_history WHERE queryid = ?`, id); n != want {
			t.Errorf("query %d keeps %d samples, want %d", id, n, want)
		}
		if n := count(t, storage, `SELECT count(*) FROM query_texts WHERE queryid = ?`, id); n != want {
			t.Errorf("query %d keeps %d texts, want %d", id, n, want)
		}
	}
}

func TestCompactHistoryMigrationKeepsExistingRows(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()
	inst := historyInstance(t, storage)
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	check := func(when string, want int) {
		t.Helper()
		got, err := storage.GetQueryHistory(ctx, inst, 1, time.Time{}, time.Time{}, 10, 0)
		if err != nil || len(got) != want {
			t.Fatalf("%s: %d samples (%v), want %d", when, len(got), err, want)
		}
		for _, s := range got {
			if s.Query != "SELECT 1" || s.LastSeenAt.Before(s.SampledAt) {
				t.Errorf("%s: sample = %+v", when, s)
			}
		}
	}

	// Rolling back restores the old layout, with the text in every row.
	addHistory(t, storage, inst, at, models.QueryStat{QueryID: 1, Query: "SELECT 1", Calls: 1})
	for count(t, storage, `SELECT count(*) FROM _migrations WHERE version >= 25`) > 0 {
		if err := Rollback(ctx, storage.writeDB); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, storage, `SELECT count(*) FROM query_history WHERE query = 'SELECT 1'`); n != 1 {
		t.Fatalf("rollback lost the query text")
	}

	// Migrating keeps such rows readable, and new ones continue from them.
	if err := Migrate(ctx, storage.writeDB); err != nil {
		t.Fatal(err)
	}
	check("after migrating", 1)
	addHistory(t, storage, inst, at.Add(20*time.Minute), models.QueryStat{QueryID: 1, Query: "SELECT 1", Calls: 1})
	check("after an unchanged sample", 1)
	addHistory(t, storage, inst, at.Add(21*time.Minute), models.QueryStat{QueryID: 1, Query: "SELECT 1", Calls: 2})
	check("after a changed sample", 2)
}

// everyMinute expands samples back into one per minute, as history was stored
// before unchanged samples were merged.
type everyMinute []models.QueryHistorySample

func (e everyMinute) GetQueryHistory(_ context.Context, _, _ int64, from, to time.Time, limit, offset int) ([]models.QueryHistorySample, error) {
	var out []models.QueryHistorySample
	for i := len(e) - 1; i >= 0; i-- {
		if s := e[i]; !s.SampledAt.Before(from) && !s.SampledAt.After(to) {
			out = append(out, s)
		}
	}
	out = out[min(offset, len(out)):]
	return out[:min(limit, len(out))], nil
}

// Merging unchanged samples must not change what fix verification concludes.
func TestVerifySameWithCompactHistory(t *testing.T) {
	resolved := time.Date(2026, 5, 3, 12, 0, 0, 0, time.UTC)
	const window = 24 * time.Hour

	// runs says whether the query ran in the minute before a sample.
	patterns := map[string]func(at time.Time) bool{
		"always":                  func(time.Time) bool { return true },
		"every 3 hours":           func(at time.Time) bool { return at.Hour()%3 == 0 && at.Minute() < 15 },
		"idle around resolution":  func(at time.Time) bool { return at.Sub(resolved).Abs() > 5*time.Hour },
		"stopped at resolution":   func(at time.Time) bool { return !at.After(resolved) },
		"burst after resolution":  func(at time.Time) bool { return !at.After(resolved.Add(20 * time.Minute)) },
		"idle before resolution":  func(at time.Time) bool { return at.After(resolved) },
		"daily, just before noon": func(at time.Time) bool { return at.Hour() == 11 && at.Minute() > 40 },
	}
	for name, runs := range patterns {
		for _, elapsed := range []time.Duration{30 * time.Minute, 2 * time.Hour, 25 * time.Hour} {
			t.Run(fmt.Sprintf("%s/%v", name, elapsed), func(t *testing.T) {
				t.Parallel()
				storage, err := newMemoryStorage()
				if err != nil {
					t.Fatal(err)
				}
				defer storage.Close()
				inst := historyInstance(t, storage)

				// One transaction for all samples keeps this fast.
				ctx := context.Background()
				tx, err := storage.writeDB.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				w, err := newHistoryWriter(ctx, tx, inst, time.Time{})
				if err != nil {
					t.Fatal(err)
				}
				defer w.close()

				var dense everyMinute
				stat := models.QueryStat{QueryID: 1, Query: "q", Calls: 100, TotalExecTime: 50000}
				now := resolved.Add(elapsed)
				for at := resolved.Add(-window - 3*time.Hour); !at.After(now); at = at.Add(time.Minute) {
					if runs(at) {
						stat.Calls += 2
						stat.TotalExecTime += 1000
						if at.After(resolved) {
							stat.TotalExecTime -= 900
						}
					}
					dense = append(dense, models.QueryHistorySample{SampledAt: at, QueryStat: stat})
					w.sampledAt = at
					if err := w.add(ctx, &stat); err != nil {
						t.Fatal(err)
					}
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}

				sug := models.Suggestion{ID: 1, InstanceID: inst, RuleID: "index_recommendation",
					Status: models.StatusResolved, ResolvedAt: &resolved, Metadata: `{"query_ids":[1]}`}
				var res [2]*verify.Result
				for i, store := range []verify.Storage{dense, storage} {
					if res[i], err = verify.New(store, window).Verify(ctx, sug, now); err != nil {
						t.Fatal(err)
					}
				}
				want, got := res[0].Queries[0], res[1].Queries[0]
				if got.Verdict != want.Verdict || got.Ratio != want.Ratio {
					t.Errorf("verdict = %s (%v), want %s (%v)", got.Verdict, got.Ratio, want.Verdict, want.Ratio)
				}
				for _, p := range []struct {
					name      string
					got, want *verify.Period
				}{{"before", got.Before, want.Before}, {"after", got.After, want.After}} {
					if p.got == nil || p.want == nil {
						t.Errorf("%s = %+v, want %+v", p.name, p.got, p.want)
						continue
					}
					if p.got.Calls != p.want.Calls || p.got.MeanMs != p.want.MeanMs {
						t.Errorf("%s = %+v, want %+v", p.name, p.got, p.want)
					}
					if !p.got.From.Equal(p.want.From) || p.want.To.Sub(p.got.To).Abs() > historyExtendEvery {
						t.Errorf("%s covers %v..%v, want %v..%v", p.name, p.got.From, p.got.To, p.want.From, p.want.To)
					}
				}
			})
		}
	}
}

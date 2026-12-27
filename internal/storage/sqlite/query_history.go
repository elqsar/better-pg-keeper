package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/elqsar/pganalyzer/internal/models"
)

const (
	// historyExtendEvery limits how often an unchanged sample updates its row's
	// last-seen time. Idle queries' rows are scattered over the whole table, so
	// updating all of them every minute would rewrite thousands of pages. The
	// last-seen time can therefore be this far behind.
	historyExtendEvery = 10 * time.Minute

	// historyPurgeBatch is how many samples one purge statement removes. Other
	// writers get their turn between batches.
	historyPurgeBatch = 10000
)

// historyWriter adds samples to query_history within a transaction. Query text
// is stored once, in query_texts, and a sample whose counters did not change
// extends the previous row instead of adding one.
type historyWriter struct {
	instanceID                   int64
	sampledAt                    time.Time
	latest, extend, insert, text *sql.Stmt
}

func newHistoryWriter(ctx context.Context, tx *sql.Tx, instanceID int64, sampledAt time.Time) (*historyWriter, error) {
	w := &historyWriter{instanceID: instanceID, sampledAt: sampledAt}
	for _, p := range []struct {
		stmt **sql.Stmt
		sql  string
	}{
		{&w.latest, `
			SELECT id, COALESCE(last_seen_unix_ns, sampled_at_unix_ns),
			       calls IS ? AND total_exec_time IS ? AND mean_exec_time IS ?
			       AND min_exec_time IS ? AND max_exec_time IS ? AND rows IS ?
			       AND shared_blks_hit IS ? AND shared_blks_read IS ?
			       AND plans IS ? AND total_plan_time IS ?
			FROM query_history
			WHERE instance_id = ? AND queryid = ?
			ORDER BY sampled_at_unix_ns DESC
			LIMIT 1`},
		{&w.extend, `UPDATE query_history SET last_seen_unix_ns = ? WHERE id = ?`},
		{&w.insert, `
			INSERT INTO query_history (
				instance_id, sampled_at, sampled_at_unix_ns, queryid, query, calls, total_exec_time,
				mean_exec_time, min_exec_time, max_exec_time, rows, shared_blks_hit,
				shared_blks_read, plans, total_plan_time
			) VALUES (?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`},
		{&w.text, `
			INSERT INTO query_texts (instance_id, queryid, query) VALUES (?, ?, ?)
			ON CONFLICT (instance_id, queryid) DO UPDATE SET query = excluded.query
			WHERE query != excluded.query`},
	} {
		stmt, err := tx.PrepareContext(ctx, p.sql)
		if err != nil {
			w.close()
			return nil, fmt.Errorf("preparing query history: %w", err)
		}
		*p.stmt = stmt
	}
	return w, nil
}

func (w *historyWriter) close() {
	for _, stmt := range []*sql.Stmt{w.latest, w.extend, w.insert, w.text} {
		if stmt != nil {
			stmt.Close()
		}
	}
}

func (w *historyWriter) add(ctx context.Context, stat *models.QueryStat) error {
	counters := []any{
		stat.Calls, stat.TotalExecTime, stat.MeanExecTime, stat.MinExecTime, stat.MaxExecTime,
		stat.Rows, stat.SharedBlksHit, stat.SharedBlksRead, stat.Plans, stat.TotalPlanTime,
	}

	var id, lastSeen int64
	var unchanged bool
	err := w.latest.QueryRowContext(ctx, append(counters[:len(counters):len(counters)], w.instanceID, stat.QueryID)...).
		Scan(&id, &lastSeen, &unchanged)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reading latest query history: %w", err)
	}
	if unchanged {
		if w.sampledAt.UnixNano()-lastSeen < int64(historyExtendEvery) {
			return nil
		}
		if _, err := w.extend.ExecContext(ctx, w.sampledAt.UnixNano(), id); err != nil {
			return fmt.Errorf("extending query history: %w", err)
		}
		return nil
	}

	if _, err := w.text.ExecContext(ctx, w.instanceID, stat.QueryID, stat.Query); err != nil {
		return fmt.Errorf("saving query text: %w", err)
	}
	args := append([]any{w.instanceID, w.sampledAt, w.sampledAt.UnixNano(), stat.QueryID}, counters...)
	if _, err := w.insert.ExecContext(ctx, args...); err != nil {
		return fmt.Errorf("inserting query history: %w", err)
	}
	return nil
}

// GetQueryHistory returns independently retained samples, newest first. A
// sample covers the time from SampledAt to LastSeenAt, during which the
// counters did not change; samples overlapping from..to are returned.
func (s *SQLiteStorage) GetQueryHistory(ctx context.Context, instanceID, queryID int64, from, to time.Time, limit, offset int) ([]models.QueryHistorySample, error) {
	var fromUnix, toUnix int64
	if !from.IsZero() {
		fromUnix = from.UnixNano()
	}
	if !to.IsZero() {
		toUnix = to.UnixNano()
	}
	// Samples of one query don't overlap each other, so of those starting before
	// from only the latest can reach into the range.
	rows, err := s.readDB.QueryContext(ctx, `
		SELECT h.sampled_at, COALESCE(h.last_seen_unix_ns, h.sampled_at_unix_ns), h.queryid,
		       CASE WHEN h.query != '' THEN h.query ELSE COALESCE(t.query, '') END,
		       h.calls, h.total_exec_time, h.mean_exec_time,
		       h.min_exec_time, h.max_exec_time, h.rows, h.shared_blks_hit, h.shared_blks_read,
		       h.plans, h.total_plan_time
		FROM query_history h
		LEFT JOIN query_texts t ON t.instance_id = h.instance_id AND t.queryid = h.queryid
		WHERE h.instance_id = ?1 AND h.queryid = ?2
		  AND (?3 = 0 OR (
		    h.sampled_at_unix_ns >= COALESCE((
		      SELECT MAX(p.sampled_at_unix_ns) FROM query_history p
		      WHERE p.instance_id = ?1 AND p.queryid = ?2 AND p.sampled_at_unix_ns <= ?4
		    ), ?4)
		    AND COALESCE(h.last_seen_unix_ns, h.sampled_at_unix_ns) >= ?4))
		  AND (?5 = 0 OR h.sampled_at_unix_ns <= ?6)
		ORDER BY h.sampled_at_unix_ns DESC, h.id DESC
		LIMIT ?7 OFFSET ?8
	`, instanceID, queryID, !from.IsZero(), fromUnix, !to.IsZero(), toUnix, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("querying query history: %w", err)
	}
	defer rows.Close()

	samples := make([]models.QueryHistorySample, 0)
	for rows.Next() {
		var sample models.QueryHistorySample
		var lastSeen int64
		if err := rows.Scan(&sample.SampledAt, &lastSeen, &sample.QueryID, &sample.Query,
			&sample.Calls, &sample.TotalExecTime, &sample.MeanExecTime,
			&sample.MinExecTime, &sample.MaxExecTime, &sample.Rows,
			&sample.SharedBlksHit, &sample.SharedBlksRead, &sample.Plans,
			&sample.TotalPlanTime); err != nil {
			return nil, fmt.Errorf("scanning query history: %w", err)
		}
		sample.LastSeenAt = time.Unix(0, lastSeen).UTC()
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

// PurgeOldQueryHistory removes samples last seen before the retention period,
// independently of snapshot retention, and the texts of queries with no samples
// left. It deletes in batches, so that collection is not blocked for as long as
// removing a whole day of samples takes. The count is valid even on error.
func (s *SQLiteStorage) PurgeOldQueryHistory(ctx context.Context, retention time.Duration) (int64, error) {
	return s.purgeQueryHistory(ctx, retention, historyPurgeBatch)
}

func (s *SQLiteStorage) purgeQueryHistory(ctx context.Context, retention time.Duration, batch int64) (int64, error) {
	cutoff := time.Now().Add(-retention).UnixNano()
	var total int64
	for {
		// The first condition uses the retention index; the second keeps the few
		// samples that started before the cutoff but were still current after it.
		result, err := s.writeDB.ExecContext(ctx, `
			DELETE FROM query_history WHERE id IN (
				SELECT id FROM query_history
				WHERE sampled_at_unix_ns < ?1 AND COALESCE(last_seen_unix_ns, sampled_at_unix_ns) < ?1
				LIMIT ?2
			)`, cutoff, batch)
		if err != nil {
			return total, fmt.Errorf("purging query history: %w", err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return total, fmt.Errorf("counting purged query history: %w", err)
		}
		total += n
		if n < batch {
			break
		}
	}

	if _, err := s.writeDB.ExecContext(ctx, `
		DELETE FROM query_texts WHERE NOT EXISTS (
			SELECT 1 FROM query_history h
			WHERE h.instance_id = query_texts.instance_id AND h.queryid = query_texts.queryid
		)`); err != nil {
		return total, fmt.Errorf("purging query texts: %w", err)
	}
	return total, nil
}

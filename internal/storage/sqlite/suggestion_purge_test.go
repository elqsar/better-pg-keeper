package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/elqsar/pganalyzer/internal/models"
)

func TestPurgeOldSuggestionsByStatus(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()
	inst := historyInstance(t, storage)
	const day = 24 * time.Hour

	for _, tt := range []struct {
		target, status               string
		seen, dismissed, resolvedAgo time.Duration // 0 = not set
		keep                         bool
	}{
		{target: "dismissed-still-detected", status: models.StatusDismissed, seen: time.Minute, dismissed: 90 * day, keep: true},
		{target: "dismissed-and-gone", status: models.StatusDismissed, seen: 40 * day, dismissed: 90 * day},
		{target: "dismissed-just-now", status: models.StatusDismissed, seen: 40 * day, dismissed: time.Minute, keep: true},
		{target: "resolved-long-ago", status: models.StatusResolved, seen: 41 * day, resolvedAgo: 40 * day},
		{target: "resolved-recently", status: models.StatusResolved, seen: 41 * day, resolvedAgo: 2 * day, keep: true},
		{target: "resolved-without-time", status: models.StatusResolved, seen: 40 * day},
		{target: "active-unobserved", status: models.StatusActive, seen: 90 * day, keep: true},
	} {
		ago := func(d time.Duration) any {
			if d == 0 {
				return nil
			}
			return utcTime(time.Now().Add(-d))
		}
		if _, err := storage.writeDB.ExecContext(ctx, `
			INSERT INTO suggestions (instance_id, rule_id, severity, title, description, target_object, status,
				first_seen_at, last_seen_at, dismissed_at, resolved_at)
			VALUES (?, 'r', 'warning', 't', 'd', ?, ?, ?, ?, ?, ?)
		`, inst, tt.target, tt.status, ago(100*day), ago(tt.seen), ago(tt.dismissed), ago(tt.resolvedAgo)); err != nil {
			t.Fatal(err)
		}
		if _, err := storage.PurgeOldSuggestions(ctx, 30*day); err != nil {
			t.Fatal(err)
		}
		kept := count(t, storage, `SELECT count(*) FROM suggestions WHERE target_object = ?`, tt.target) == 1
		if kept != tt.keep {
			t.Errorf("%s: kept = %v, want %v", tt.target, kept, tt.keep)
		}
	}
}

// A dismissed issue that keeps being detected must stay dismissed past the
// retention period instead of returning as a new, alerting suggestion.
func TestDismissedSuggestionStaysDismissed(t *testing.T) {
	storage := setupTestStorage(t)
	ctx := context.Background()
	inst := historyInstance(t, storage)
	sug := &models.Suggestion{InstanceID: inst, RuleID: "unused_index", Severity: models.SeverityWarning,
		Title: "t", Description: "d", TargetObject: "public.t.i"}

	if err := storage.UpsertSuggestion(ctx, sug); err != nil {
		t.Fatal(err)
	}
	active, err := storage.GetSuggestionsByStatus(ctx, inst, models.StatusActive)
	if err != nil || len(active) != 1 {
		t.Fatalf("active = %+v, %v", active, err)
	}
	if err := storage.DismissSuggestion(ctx, active[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.writeDB.ExecContext(ctx, `UPDATE suggestions SET dismissed_at = ?, last_seen_at = ?`,
		utcTime(time.Now().Add(-31*24*time.Hour)), utcTime(time.Now().Add(-31*24*time.Hour))); err != nil {
		t.Fatal(err)
	}

	// Analysis finds it again, maintenance runs, and analysis finds it once more.
	if err := storage.UpsertSuggestion(ctx, sug); err != nil {
		t.Fatal(err)
	}
	if purged, err := storage.PurgeOldSuggestions(ctx, 30*24*time.Hour); err != nil || purged != 0 {
		t.Fatalf("purged %d, %v; want 0", purged, err)
	}
	if err := storage.UpsertSuggestion(ctx, sug); err != nil {
		t.Fatal(err)
	}
	got, err := storage.GetSuggestionByID(ctx, active[0].ID)
	if err != nil || got == nil || got.Status != models.StatusDismissed {
		t.Fatalf("suggestion = %+v, %v; want it still dismissed", got, err)
	}
	if n := count(t, storage, `SELECT count(*) FROM suggestions`); n != 1 {
		t.Errorf("%d suggestions, want 1", n)
	}
}

package handlers

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/elqsar/pganalyzer/internal/analyzer"
	"github.com/elqsar/pganalyzer/internal/models"
	"github.com/elqsar/pganalyzer/internal/plans"
	"github.com/elqsar/pganalyzer/internal/postgres"
)

// QueriesStorage defines the storage interface needed by the queries handler.
type QueriesStorage interface {
	GetLatestSnapshot(ctx context.Context, instanceID int64) (*models.Snapshot, error)
	GetLatestSnapshotWithCollector(ctx context.Context, instanceID int64, collector string, notAfter time.Time) (*models.Snapshot, error)
	GetQueryStats(ctx context.Context, snapshotID int64) ([]models.QueryStat, error)
	GetQueryHistory(ctx context.Context, instanceID, queryID int64, from, to time.Time, limit, offset int) ([]models.QueryHistorySample, error)
	SaveExplainPlan(ctx context.Context, plan *models.ExplainPlan) (int64, error)
	GetExplainPlan(ctx context.Context, queryID int64) (*models.ExplainPlan, error)
}

// QueriesHandler handles query API requests.
type QueriesHandler struct {
	storage    QueriesStorage
	pgClient   postgres.Client
	instanceID int64
}

// QueryListResponse represents the paginated query list response.
type QueryListResponse struct {
	Queries []QueryDetail `json:"queries"`
	Total   int           `json:"total"`
	Page    int           `json:"page"`
	PerPage int           `json:"per_page"`
}

// QueryDetail represents detailed query information.
type QueryDetail struct {
	QueryID         int64   `json:"queryid"`
	Query           string  `json:"query"`
	Calls           int64   `json:"calls"`
	MeanExecTimeMs  float64 `json:"mean_exec_time_ms"`
	MinExecTimeMs   float64 `json:"min_exec_time_ms"`
	MaxExecTimeMs   float64 `json:"max_exec_time_ms"`
	TotalExecTimeMs float64 `json:"total_exec_time_ms"`
	RowsPerCall     float64 `json:"rows_per_call"`
	CacheHitRatio   float64 `json:"cache_hit_ratio"`
}

// TopQueriesResponse represents the top queries response.
type TopQueriesResponse struct {
	Queries []QueryDetail `json:"queries"`
	Metric  string        `json:"metric"`
	Limit   int           `json:"limit"`
}

// QueryHistoryResponse contains independently retained query samples.
type QueryHistoryResponse struct {
	QueryID int64                `json:"queryid"`
	Samples []QueryHistorySample `json:"samples"`
	Limit   int                  `json:"limit"`
	Offset  int                  `json:"offset"`
}

type QueryHistorySample struct {
	SampledAt       time.Time `json:"sampled_at"`
	LastSeenAt      time.Time `json:"last_seen_at"`
	Query           string    `json:"query"`
	Calls           int64     `json:"calls"`
	TotalExecTimeMs float64   `json:"total_exec_time_ms"`
	MeanExecTimeMs  float64   `json:"mean_exec_time_ms"`
	MinExecTimeMs   float64   `json:"min_exec_time_ms"`
	MaxExecTimeMs   float64   `json:"max_exec_time_ms"`
	Rows            int64     `json:"rows"`
	SharedBlksHit   int64     `json:"shared_blks_hit"`
	SharedBlksRead  int64     `json:"shared_blks_read"`
	Plans           int64     `json:"plans"`
	TotalPlanTimeMs float64   `json:"total_plan_time_ms"`
}

// QueryDetailResponse represents a single query's stats and latest cached EXPLAIN plan.
type QueryDetailResponse struct {
	QueryDetail
	Rows            int64            `json:"rows"`
	SharedBlksHit   int64            `json:"shared_blks_hit"`
	SharedBlksRead  int64            `json:"shared_blks_read"`
	Plans           int64            `json:"plans"`
	TotalPlanTimeMs float64          `json:"total_plan_time_ms"`
	ExplainPlan     *ExplainResponse `json:"explain_plan,omitempty"`
}

type currentQueryStatsStorage interface {
	GetCurrentQueryStats(ctx context.Context, instanceID int64) ([]models.QueryStat, error)
}

// GetQuery handles GET /api/v1/queries/:id requests.
func (h *QueriesHandler) GetQuery(c echo.Context) error {
	ctx := c.Request().Context()

	queryID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid query ID",
			"code":  "VALIDATION_ERROR",
		})
	}

	var stats []models.QueryStat
	if cur, ok := h.storage.(currentQueryStatsStorage); ok {
		stats, err = cur.GetCurrentQueryStats(ctx, h.instanceID)
		if err != nil {
			c.Logger().Errorf("failed to get current query stats: %v", err)
			return c.JSON(http.StatusInternalServerError, map[string]string{
				"error": "failed to get query stats",
				"code":  "DATABASE_ERROR",
			})
		}
	}
	if len(stats) == 0 {
		snapshot, err := h.storage.GetLatestSnapshotWithCollector(ctx, h.instanceID, analyzer.DomainQueryStats, time.Time{})
		if err != nil {
			c.Logger().Errorf("failed to get latest snapshot: %v", err)
			return c.JSON(http.StatusInternalServerError, map[string]string{
				"error": "failed to get snapshot data",
				"code":  "DATABASE_ERROR",
			})
		}
		if snapshot != nil {
			stats, err = h.storage.GetQueryStats(ctx, snapshot.ID)
			if err != nil {
				c.Logger().Errorf("failed to get query stats: %v", err)
				return c.JSON(http.StatusInternalServerError, map[string]string{
					"error": "failed to get query stats",
					"code":  "DATABASE_ERROR",
				})
			}
		}
	}

	var found *models.QueryStat
	for i := range stats {
		if stats[i].QueryID == queryID {
			found = &stats[i]
			break
		}
	}
	if found == nil {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "query not found",
			"code":  "NOT_FOUND",
		})
	}

	resp := QueryDetailResponse{
		QueryDetail:     statToQueryDetail(*found),
		Rows:            found.Rows,
		SharedBlksHit:   found.SharedBlksHit,
		SharedBlksRead:  found.SharedBlksRead,
		Plans:           found.Plans,
		TotalPlanTimeMs: found.TotalPlanTime,
	}

	if plan, err := h.storage.GetExplainPlan(ctx, queryID); err != nil {
		c.Logger().Errorf("failed to get explain plan: %v", err)
	} else if plan != nil {
		resp.ExplainPlan = &ExplainResponse{
			QueryID:       plan.QueryID,
			PlanText:      plan.PlanText,
			PlanJSON:      plan.PlanJSON,
			CapturedAt:    plan.CapturedAt.UTC().Format(time.RFC3339),
			ExecutionTime: plan.ExecutionTime,
			Summary:       summarizePlan(plan.PlanJSON),
		}
	}

	return c.JSON(http.StatusOK, resp)
}

// GetQueryHistory handles GET /api/v1/queries/:id/history.
func (h *QueriesHandler) GetQueryHistory(c echo.Context) error {
	queryID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid query ID", "code": "VALIDATION_ERROR"})
	}
	var from, to time.Time
	if raw := c.QueryParam("from"); raw != "" {
		from, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid from time", "code": "VALIDATION_ERROR"})
		}
	}
	if raw := c.QueryParam("to"); raw != "" {
		to, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid to time", "code": "VALIDATION_ERROR"})
		}
	}
	if !from.IsZero() && !to.IsZero() && from.After(to) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "from must precede to", "code": "VALIDATION_ERROR"})
	}
	limit := 100
	if raw := c.QueryParam("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 1000 {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 1000", "code": "VALIDATION_ERROR"})
		}
	}
	offset := 0
	if raw := c.QueryParam("offset"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil || offset < 0 {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "offset must be nonnegative", "code": "VALIDATION_ERROR"})
		}
	}
	samples, err := h.storage.GetQueryHistory(c.Request().Context(), h.instanceID, queryID, from, to, limit, offset)
	if err != nil {
		c.Logger().Errorf("failed to get query history: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "failed to get query history", "code": "DATABASE_ERROR"})
	}
	response := QueryHistoryResponse{QueryID: queryID, Samples: make([]QueryHistorySample, 0, len(samples)), Limit: limit, Offset: offset}
	for _, sample := range samples {
		response.Samples = append(response.Samples, QueryHistorySample{
			SampledAt: sample.SampledAt, LastSeenAt: sample.LastSeenAt, Query: sample.Query, Calls: sample.Calls,
			TotalExecTimeMs: sample.TotalExecTime, MeanExecTimeMs: sample.MeanExecTime,
			MinExecTimeMs: sample.MinExecTime, MaxExecTimeMs: sample.MaxExecTime,
			Rows: sample.Rows, SharedBlksHit: sample.SharedBlksHit,
			SharedBlksRead: sample.SharedBlksRead, Plans: sample.Plans,
			TotalPlanTimeMs: sample.TotalPlanTime,
		})
	}
	return c.JSON(http.StatusOK, response)
}

// ExplainResponse represents the explain plan response.
type ExplainResponse struct {
	QueryID       int64    `json:"queryid"`
	PlanText      string   `json:"plan_text"`
	PlanJSON      string   `json:"plan_json,omitempty"`
	CapturedAt    string   `json:"captured_at"`
	ExecutionTime *float64 `json:"execution_time,omitempty"`
	UsedParams    bool     `json:"used_params"`
	// Summary explains the plan in plain language.
	Summary []string `json:"summary,omitempty"`
}

// ExplainRequest represents the request body for parameterized EXPLAIN.
type ExplainRequest struct {
	Parameters []ExplainParameter `json:"parameters,omitempty"`
}

// ExplainParameter represents a single query parameter.
type ExplainParameter struct {
	Position int    `json:"position"` // 1-based ($1, $2, etc.)
	Value    string `json:"value"`
	Type     string `json:"type"` // text, integer, numeric, boolean, timestamp, uuid
}

// NewQueriesHandler creates a new QueriesHandler.
func NewQueriesHandler(storage QueriesStorage, pgClient postgres.Client, instanceID int64) *QueriesHandler {
	return &QueriesHandler{
		storage:    storage,
		pgClient:   pgClient,
		instanceID: instanceID,
	}
}

// ListQueries handles GET /api/v1/queries requests.
// Query params: sort (calls, mean_time, total_time, rows), order (asc, desc), limit, offset
func (h *QueriesHandler) ListQueries(c echo.Context) error {
	ctx := c.Request().Context()

	// Parse query parameters
	sortField := c.QueryParam("sort")
	if sortField == "" {
		sortField = "total_time"
	}
	order := c.QueryParam("order")
	if order == "" {
		order = "desc"
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	if offset < 0 {
		offset = 0
	}

	// Validate sort field
	validSortFields := map[string]bool{
		"calls": true, "mean_time": true, "total_time": true, "rows": true,
	}
	if !validSortFields[sortField] {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid sort field, must be one of: calls, mean_time, total_time, rows",
			"code":  "VALIDATION_ERROR",
		})
	}

	// Resolve the latest snapshot that actually carries query stats. The newest
	// snapshot is often a partial one cut for the 30s collectors, so reading it
	// blindly returns an empty list while the dashboard still shows current data.
	snapshot, err := h.storage.GetLatestSnapshotWithCollector(ctx, h.instanceID, analyzer.DomainQueryStats, time.Time{})
	if err != nil {
		c.Logger().Errorf("failed to get latest snapshot: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to get snapshot data",
			"code":  "DATABASE_ERROR",
		})
	}

	if snapshot == nil {
		return c.JSON(http.StatusOK, QueryListResponse{
			Queries: []QueryDetail{},
			Total:   0,
			Page:    1,
			PerPage: limit,
		})
	}

	// Get query stats
	stats, err := h.storage.GetQueryStats(ctx, snapshot.ID)
	if err != nil {
		c.Logger().Errorf("failed to get query stats: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to get query stats",
			"code":  "DATABASE_ERROR",
		})
	}

	// Sort stats
	sortStats(stats, sortField, order == "desc")

	// Calculate total and apply pagination
	total := len(stats)
	if offset >= total {
		return c.JSON(http.StatusOK, QueryListResponse{
			Queries: []QueryDetail{},
			Total:   total,
			Page:    (offset / limit) + 1,
			PerPage: limit,
		})
	}
	end := offset + limit
	if end > total {
		end = total
	}
	pageStats := stats[offset:end]

	// Convert to response format
	queries := make([]QueryDetail, len(pageStats))
	for i, stat := range pageStats {
		queries[i] = statToQueryDetail(stat)
	}

	return c.JSON(http.StatusOK, QueryListResponse{
		Queries: queries,
		Total:   total,
		Page:    (offset / limit) + 1,
		PerPage: limit,
	})
}

// GetTopQueries handles GET /api/v1/queries/top requests.
// Query params: metric (calls, time, rows), limit
func (h *QueriesHandler) GetTopQueries(c echo.Context) error {
	ctx := c.Request().Context()

	// Parse query parameters
	metric := c.QueryParam("metric")
	if metric == "" {
		metric = "time"
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	if limit <= 0 || limit > 50 {
		limit = 10
	}

	// Validate metric
	validMetrics := map[string]string{
		"calls": "calls",
		"time":  "total_time",
		"rows":  "rows",
	}
	sortField, ok := validMetrics[metric]
	if !ok {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid metric, must be one of: calls, time, rows",
			"code":  "VALIDATION_ERROR",
		})
	}

	// Resolve the latest snapshot that actually carries query stats. The newest
	// snapshot is often a partial one cut for the 30s collectors, so reading it
	// blindly returns an empty list while the dashboard still shows current data.
	snapshot, err := h.storage.GetLatestSnapshotWithCollector(ctx, h.instanceID, analyzer.DomainQueryStats, time.Time{})
	if err != nil {
		c.Logger().Errorf("failed to get latest snapshot: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to get snapshot data",
			"code":  "DATABASE_ERROR",
		})
	}

	if snapshot == nil {
		return c.JSON(http.StatusOK, TopQueriesResponse{
			Queries: []QueryDetail{},
			Metric:  metric,
			Limit:   limit,
		})
	}

	// Get query stats
	stats, err := h.storage.GetQueryStats(ctx, snapshot.ID)
	if err != nil {
		c.Logger().Errorf("failed to get query stats: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to get query stats",
			"code":  "DATABASE_ERROR",
		})
	}

	// Sort by metric (descending)
	sortStats(stats, sortField, true)

	// Take top N
	if len(stats) > limit {
		stats = stats[:limit]
	}

	// Convert to response format
	queries := make([]QueryDetail, len(stats))
	for i, stat := range stats {
		queries[i] = statToQueryDetail(stat)
	}

	return c.JSON(http.StatusOK, TopQueriesResponse{
		Queries: queries,
		Metric:  metric,
		Limit:   limit,
	})
}

// ExplainQuery handles POST /api/v1/queries/:id/explain requests.
// Optionally accepts a JSON body with parameters for parameterized EXPLAIN.
func (h *QueriesHandler) ExplainQuery(c echo.Context) error {
	ctx := c.Request().Context()

	// Parse query ID
	queryID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "invalid query ID",
			"code":  "VALIDATION_ERROR",
		})
	}

	// Parse optional request body for parameters
	var req ExplainRequest
	if c.Request().ContentLength > 0 {
		if err := c.Bind(&req); err != nil {
			return c.JSON(http.StatusBadRequest, map[string]string{
				"error": "invalid request body",
				"code":  "VALIDATION_ERROR",
			})
		}
	}

	// Resolve the latest snapshot that actually carries query stats (see above).
	snapshot, err := h.storage.GetLatestSnapshotWithCollector(ctx, h.instanceID, analyzer.DomainQueryStats, time.Time{})
	if err != nil {
		c.Logger().Errorf("failed to get latest snapshot: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to get snapshot data",
			"code":  "DATABASE_ERROR",
		})
	}

	if snapshot == nil {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "no snapshots available",
			"code":  "NOT_FOUND",
		})
	}

	// Find the query
	stats, err := h.storage.GetQueryStats(ctx, snapshot.ID)
	if err != nil {
		c.Logger().Errorf("failed to get query stats: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to get query stats",
			"code":  "DATABASE_ERROR",
		})
	}

	var queryText string
	for _, stat := range stats {
		if stat.QueryID == queryID {
			queryText = stat.Query
			break
		}
	}

	if queryText == "" {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "query not found",
			"code":  "NOT_FOUND",
		})
	}

	// Detect placeholders and build parameter slice
	placeholders := extractPlaceholders(queryText)
	var maxPos int
	if len(placeholders) > 0 {
		maxPos = placeholders[len(placeholders)-1]
	}
	params := buildParamSlice(req.Parameters, maxPos)

	// Run EXPLAIN (not ANALYZE - safer)
	var plan *models.ExplainPlan
	usedParams := false
	if len(params) > 0 {
		plan, err = h.pgClient.ExplainWithParams(ctx, queryText, params, false)
		usedParams = err == nil
	} else {
		// Without values, plan the normalized query generically: plain EXPLAIN
		// fails on its $n placeholders.
		plan, err = h.pgClient.ExplainGeneric(ctx, queryText)
	}
	if err != nil {
		c.Logger().Errorf("failed to run EXPLAIN: %v", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "failed to run EXPLAIN: " + err.Error(),
			"code":  "DATABASE_ERROR",
		})
	}

	// Set the query ID and captured time
	plan.QueryID = queryID
	plan.CapturedAt = time.Now()

	// Save the plan
	if _, err := h.storage.SaveExplainPlan(ctx, plan); err != nil {
		c.Logger().Errorf("failed to save explain plan: %v", err)
		// Don't fail the request, just log the error
	}

	return c.JSON(http.StatusOK, ExplainResponse{
		QueryID:       queryID,
		PlanText:      plan.PlanText,
		PlanJSON:      plan.PlanJSON,
		CapturedAt:    plan.CapturedAt.Format(time.RFC3339),
		ExecutionTime: plan.ExecutionTime,
		UsedParams:    usedParams,
		Summary:       summarizePlan(plan.PlanJSON),
	})
}

func compareQueryStat(a, b models.QueryStat, field string) int {
	switch field {
	case "calls":
		switch {
		case a.Calls < b.Calls:
			return -1
		case a.Calls > b.Calls:
			return 1
		default:
			return 0
		}
	case "mean_time":
		switch {
		case a.MeanExecTime < b.MeanExecTime:
			return -1
		case a.MeanExecTime > b.MeanExecTime:
			return 1
		default:
			return 0
		}
	case "rows":
		switch {
		case a.Rows < b.Rows:
			return -1
		case a.Rows > b.Rows:
			return 1
		default:
			return 0
		}
	case "total_time":
		fallthrough
	default:
		switch {
		case a.TotalExecTime < b.TotalExecTime:
			return -1
		case a.TotalExecTime > b.TotalExecTime:
			return 1
		default:
			return 0
		}
	}
}

// sortStats sorts query stats by the specified field with a deterministic
// QueryID tie-breaker so sort.Slice always observes a strict weak ordering.
func sortStats(stats []models.QueryStat, field string, desc bool) {
	sort.Slice(stats, func(i, j int) bool {
		cmp := compareQueryStat(stats[i], stats[j], field)
		if cmp == 0 {
			return stats[i].QueryID < stats[j].QueryID
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

// statToQueryDetail converts a QueryStat to QueryDetail.
func statToQueryDetail(stat models.QueryStat) QueryDetail {
	var rowsPerCall float64
	if stat.Calls > 0 {
		rowsPerCall = float64(stat.Rows) / float64(stat.Calls)
	}

	var cacheHitRatio float64
	totalBlocks := stat.SharedBlksHit + stat.SharedBlksRead
	if totalBlocks > 0 {
		cacheHitRatio = float64(stat.SharedBlksHit) / float64(totalBlocks) * 100
	}

	return QueryDetail{
		QueryID:         stat.QueryID,
		Query:           stat.Query,
		Calls:           stat.Calls,
		MeanExecTimeMs:  stat.MeanExecTime,
		MinExecTimeMs:   stat.MinExecTime,
		MaxExecTimeMs:   stat.MaxExecTime,
		TotalExecTimeMs: stat.TotalExecTime,
		RowsPerCall:     rowsPerCall,
		CacheHitRatio:   cacheHitRatio,
	}
}

const maxExplainPlaceholders = 1000

var placeholderRegex = regexp.MustCompile(`\$(\d+)`)

// extractPlaceholders finds all valid $N (1..maxExplainPlaceholders)
// placeholders in query text. Returns sorted unique positions (e.g., [1, 2, 3]).
func extractPlaceholders(query string) []int {
	matches := placeholderRegex.FindAllStringSubmatch(query, -1)

	seen := make(map[int]bool)
	var positions []int
	for _, match := range matches {
		pos, err := strconv.Atoi(match[1])
		if err != nil || pos <= 0 || pos > maxExplainPlaceholders {
			continue
		}
		if !seen[pos] {
			seen[pos] = true
			positions = append(positions, pos)
		}
	}
	sort.Ints(positions)
	return positions
}

// buildParamSlice converts ExplainParameter slice to []any for pgx.
// Returns nil if no valid parameters provided.
func buildParamSlice(params []ExplainParameter, maxPos int) []any {
	if len(params) == 0 || maxPos <= 0 || maxPos > maxExplainPlaceholders {
		return nil
	}

	result := make([]any, maxPos)
	hasValues := false
	for _, p := range params {
		if p.Position > 0 && p.Position <= maxPos && p.Value != "" {
			result[p.Position-1] = convertParamValue(p.Value, p.Type)
			hasValues = true
		}
	}

	if !hasValues {
		return nil
	}
	return result
}

// convertParamValue converts string value to appropriate Go type based on type hint.
func convertParamValue(value, typeHint string) any {
	switch typeHint {
	case "integer", "int", "bigint":
		if v, err := strconv.ParseInt(value, 10, 64); err == nil {
			return v
		}
	case "numeric", "decimal", "float", "double":
		if v, err := strconv.ParseFloat(value, 64); err == nil {
			return v
		}
	case "boolean", "bool":
		if v, err := strconv.ParseBool(value); err == nil {
			return v
		}
	case "timestamp", "timestamptz":
		if v, err := time.Parse(time.RFC3339, value); err == nil {
			return v
		}
	}
	// Default: return as string (works for text, varchar, uuid, unknown types)
	return value
}

// summarizePlan describes plan JSON in plain language, or returns nil when it
// does not parse.
func summarizePlan(planJSON string) []string {
	root, err := plans.Parse(planJSON)
	if err != nil {
		return nil
	}
	return plans.Describe(root)
}

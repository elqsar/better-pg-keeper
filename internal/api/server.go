package api

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	echomiddleware "github.com/labstack/echo/v4/middleware"

	"github.com/elqsar/pganalyzer/internal/api/handlers"
	"github.com/elqsar/pganalyzer/internal/api/middleware"
	"github.com/elqsar/pganalyzer/internal/config"
	"github.com/elqsar/pganalyzer/internal/postgres"
	"github.com/elqsar/pganalyzer/internal/scheduler"
	"github.com/elqsar/pganalyzer/internal/setup"
	"github.com/elqsar/pganalyzer/internal/storage/sqlite"
	"github.com/elqsar/pganalyzer/internal/verify"
	"github.com/elqsar/pganalyzer/internal/web"
)

// Server represents the HTTP API server.
type Server struct {
	echo          *echo.Echo
	config        *config.ServerConfig
	metricsConfig *config.MetricsConfig
	storage       sqlite.Storage
	pgClient      postgres.Client
	scheduler     *scheduler.Scheduler
	instanceID    int64
	logger        *log.Logger
	version       string
	verifier      *verify.Verifier
	setup         *setup.Checker
	queries       handlers.QueryWindowConfig
	risk          handlers.OutageRiskConfig
}

// ServerConfig holds configuration for creating a Server.
type ServerConfig struct {
	Config        *config.ServerConfig
	LoggingConfig *config.LoggingConfig
	MetricsConfig *config.MetricsConfig
	Storage       sqlite.Storage
	PGClient      postgres.Client
	Scheduler     *scheduler.Scheduler
	InstanceID    int64
	Logger        *log.Logger
	Version       string
	// Verifier enables fix verification on resolved suggestions. Optional.
	Verifier *verify.Verifier
	// SlowQueryWindow and SlowQueryMs make dashboard query figures match the
	// analyzer's. Zero values fall back to 24h and 1000ms.
	SlowQueryWindow time.Duration
	SlowQueryMs     float64
	// DiskCapacityBytes enables the dashboard's "disk full in N days"; 0 means unknown.
	DiskCapacityBytes int64
	// Setup enables the /setup page, the dashboard banner and the health
	// setup summary. Optional.
	Setup *setup.Checker
}

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
)

// NewServer creates a new API server.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.Config == nil {
		return nil, fmt.Errorf("server config is required")
	}
	if cfg.Storage == nil {
		return nil, fmt.Errorf("storage is required")
	}
	if cfg.PGClient == nil {
		return nil, fmt.Errorf("postgres client is required")
	}
	if cfg.Scheduler == nil {
		return nil, fmt.Errorf("scheduler is required")
	}

	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}

	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	// Drop clients that hold a connection open without sending a request. There
	// is no write timeout: a manual snapshot can take minutes to answer.
	e.Server.ReadHeaderTimeout = readHeaderTimeout
	e.Server.IdleTimeout = idleTimeout

	// Set up template renderer
	renderer, err := web.NewTemplateRenderer()
	if err != nil {
		return nil, fmt.Errorf("failed to create template renderer: %w", err)
	}
	e.Renderer = renderer

	// Set up static file serving from embedded filesystem
	staticFS, err := fs.Sub(web.StaticFS(), "static")
	if err != nil {
		return nil, fmt.Errorf("failed to create static filesystem: %w", err)
	}
	e.GET("/static/*", echo.WrapHandler(http.StripPrefix("/static/", http.FileServer(http.FS(staticFS)))))

	// Set custom error handler
	e.HTTPErrorHandler = CustomHTTPErrorHandler

	// Configure middleware
	e.Use(echomiddleware.Recover())
	e.Use(echomiddleware.RequestID())

	// Record request metrics only when the /metrics endpoint is actually served,
	// so a deployment with metrics off pays nothing for them.
	if cfg.MetricsConfig != nil && cfg.MetricsConfig.Enabled {
		e.Use(middleware.Metrics())
	}

	// Enable structured request logging unless explicitly disabled in config.
	if cfg.LoggingConfig == nil || cfg.LoggingConfig.Requests {
		e.Use(middleware.RequestLoggerWithConfig(true, "/health"))
	}

	// Reject cross-origin state-changing browser requests (CSRF protection)
	e.Use(middleware.CrossOriginProtection())

	// Apply Basic Auth middleware, exempting the configured metrics path if enabled.
	var authSkip []string
	if cfg.MetricsConfig != nil && cfg.MetricsConfig.Enabled {
		metricsPath := cfg.MetricsConfig.Path
		if metricsPath == "" {
			metricsPath = "/metrics"
		}
		authSkip = append(authSkip, metricsPath)
	}
	e.Use(middleware.BasicAuth(cfg.Config.Auth, authSkip...))

	version := cfg.Version
	if version == "" {
		version = "dev"
	}

	server := &Server{
		echo:          e,
		config:        cfg.Config,
		metricsConfig: cfg.MetricsConfig,
		storage:       cfg.Storage,
		pgClient:      cfg.PGClient,
		scheduler:     cfg.Scheduler,
		instanceID:    cfg.InstanceID,
		logger:        logger,
		version:       version,
		verifier:      cfg.Verifier,
		setup:         cfg.Setup,
		queries: handlers.QueryWindowConfig{
			Storage:     cfg.Storage,
			Window:      cfg.SlowQueryWindow,
			SlowQueryMs: cfg.SlowQueryMs,
		},
		risk: handlers.OutageRiskConfig{Storage: cfg.Storage, DiskCapacityBytes: cfg.DiskCapacityBytes},
	}

	// Register routes
	server.registerRoutes()

	return server, nil
}

// registerRoutes sets up all API routes.
func (s *Server) registerRoutes() {
	// Create handlers
	healthHandler := handlers.NewHealthHandler(s.storage, s.pgClient, s.scheduler, s.instanceID).WithSetup(s.setup)
	dashboardHandler := handlers.NewDashboardHandler(s.storage, s.instanceID).WithQueryWindow(s.queries)
	queriesHandler := handlers.NewQueriesHandler(s.storage, s.pgClient, s.instanceID)
	schemaHandler := handlers.NewSchemaHandler(s.storage, s.instanceID)
	suggestionsHandler := handlers.NewSuggestionsHandler(s.storage, s.instanceID).WithVerifier(s.verifier)
	snapshotsHandler := handlers.NewSnapshotsHandler(s.storage, s.scheduler, s.instanceID)
	activityHandler := handlers.NewActivityHandler(s.storage, s.instanceID)
	riskHandler := handlers.NewRiskHandler(s.storage, s.risk, s.instanceID)
	setupAPIHandler := handlers.NewSetupAPIHandler(s.setup)
	pageHandler := handlers.NewPageHandler(s.storage, s.instanceID, s.version).WithVerifier(s.verifier).WithSetup(s.setup).WithQueryWindow(s.queries).WithOutageRisk(s.risk)

	// Health endpoint (no auth required - handled in middleware)
	s.echo.GET("/health", healthHandler.GetHealth)

	// Metrics endpoint (if enabled)
	if s.metricsConfig != nil && s.metricsConfig.Enabled {
		path := s.metricsConfig.Path
		if path == "" {
			path = "/metrics"
		}
		s.echo.GET(path, handlers.MetricsHandler())
	}

	// Web UI routes (HTML pages)
	s.echo.GET("/", pageHandler.Dashboard)
	s.echo.GET("/queries", pageHandler.Queries)
	s.echo.GET("/queries/:id", pageHandler.QueryDetail)
	s.echo.GET("/schema", pageHandler.Schema)
	s.echo.GET("/suggestions", pageHandler.Suggestions)
	s.echo.GET("/suggestions/:id", pageHandler.SuggestionDetail)
	s.echo.GET("/activity", pageHandler.Activity)
	s.echo.GET("/setup", pageHandler.Setup)

	// API v1 routes
	apiV1 := s.echo.Group("/api/v1")

	// Dashboard
	apiV1.GET("/dashboard", dashboardHandler.GetDashboard)

	// Queries
	apiV1.GET("/queries", queriesHandler.ListQueries)
	apiV1.GET("/queries/top", queriesHandler.GetTopQueries)
	apiV1.GET("/queries/:id", queriesHandler.GetQuery)
	apiV1.GET("/queries/:id/history", queriesHandler.GetQueryHistory)
	apiV1.POST("/queries/:id/explain", queriesHandler.ExplainQuery)

	// Schema
	apiV1.GET("/schema/tables", schemaHandler.GetTables)
	apiV1.GET("/schema/indexes", schemaHandler.GetIndexes)
	apiV1.GET("/schema/bloat", schemaHandler.GetBloat)

	// Suggestions
	apiV1.GET("/suggestions", suggestionsHandler.ListSuggestions)
	apiV1.GET("/suggestions/:id", suggestionsHandler.GetSuggestion)
	apiV1.POST("/suggestions/:id/dismiss", suggestionsHandler.DismissSuggestion)
	apiV1.POST("/suggestions/:id/undismiss", suggestionsHandler.UndismissSuggestion)

	// Activity, Outage Risk, and Setup
	apiV1.GET("/activity", activityHandler.GetActivity)
	apiV1.GET("/risk", riskHandler.GetRisk)
	apiV1.GET("/setup", setupAPIHandler.GetSetup)

	// Snapshots
	apiV1.GET("/snapshots", snapshotsHandler.ListSnapshots)
	apiV1.POST("/snapshots", snapshotsHandler.TriggerSnapshot)
}

// Start starts the HTTP server.
func (s *Server) Start() error {
	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)
	s.logger.Printf("[api] starting server on %s", addr)
	return s.echo.Start(addr)
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Printf("[api] shutting down server...")
	return s.echo.Shutdown(ctx)
}

// ShutdownWithTimeout shuts down the server with a timeout.
func (s *Server) ShutdownWithTimeout(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.Shutdown(ctx)
}

// Echo returns the underlying Echo instance for testing.
func (s *Server) Echo() *echo.Echo {
	return s.echo
}

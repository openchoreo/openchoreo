// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/openriti-platform/openriti/internal/auditconfig"
	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/observer/aggregator"
	"github.com/openriti-platform/openriti/internal/observer/api/gen"
	apihandler "github.com/openriti-platform/openriti/internal/observer/api/handlers"
	"github.com/openriti-platform/openriti/internal/observer/api/internalgen"
	observeraudit "github.com/openriti-platform/openriti/internal/observer/audit"
	observerAuthz "github.com/openriti-platform/openriti/internal/observer/authz"
	k8s "github.com/openriti-platform/openriti/internal/observer/clients"
	"github.com/openriti-platform/openriti/internal/observer/config"
	observermcp "github.com/openriti-platform/openriti/internal/observer/mcp"
	observermiddleware "github.com/openriti-platform/openriti/internal/observer/middleware"
	"github.com/openriti-platform/openriti/internal/observer/notifications"
	"github.com/openriti-platform/openriti/internal/observer/notifications/destination"
	"github.com/openriti-platform/openriti/internal/observer/service"
	"github.com/openriti-platform/openriti/internal/observer/store/alertentry"
	"github.com/openriti-platform/openriti/internal/observer/store/deliveryinsights"
	"github.com/openriti-platform/openriti/internal/observer/store/incidententry"
	apiconfig "github.com/openriti-platform/openriti/internal/openriti-api/config"
	"github.com/openriti-platform/openriti/internal/server/middleware"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
	"github.com/openriti-platform/openriti/internal/server/middleware/auth"
	"github.com/openriti-platform/openriti/internal/server/middleware/auth/jwt"
	apilogger "github.com/openriti-platform/openriti/internal/server/middleware/logger"
	mcpmiddleware "github.com/openriti-platform/openriti/internal/server/middleware/mcp"
	"github.com/openriti-platform/openriti/pkg/mcp/mcpaudit"
	"github.com/openriti-platform/openriti/pkg/observability"
)

// staleDeliverySweepInterval is how often the observer marks alert notifications that a stopped
// observer left pending as interrupted.
const staleDeliverySweepInterval = 5 * time.Minute

// configureNotificationDestinations sets which addresses alert notifications may be sent to.
func configureNotificationDestinations(cfg *config.Config, logger *slog.Logger) {
	private := cfg.Alerting.NotificationPrivateDestinations
	notifications.SetDestinationPolicy(destination.Options{
		Private:        private,
		ProtectedHosts: cfg.NotificationProtectedHostList(),
	})
	if !private.IsEmpty() {
		logger.Info("Alert notifications may be sent to these private destinations",
			"addresses", private.Prefixes, "hosts", private.Hosts)
	}
}

func main() {
	// Create bootstrap logger for early initialization
	bootstrapLogger := createBootstrapLogger()

	// Initialize configuration
	cfg, err := config.Load()
	if err != nil {
		bootstrapLogger.Error("Failed to load configuration",
			"error", err,
			"component", "observer-service",
			"phase", "initialization",
		)
		os.Exit(1)
	}

	// Initialize logger with proper configuration
	logger := initLogger(cfg.LogLevel)
	logger.Info("Configuration loaded successfully", "log_level", cfg.LogLevel)

	configureNotificationDestinations(cfg, logger)

	// Initialize Kubernetes client for fetching notification channel configs
	k8sClient, err := k8s.NewK8sClient()
	if err != nil {
		logger.Warn("Failed to initialize Kubernetes client, alert notifications will be disabled",
			"error", err)
		// Continue without k8s client - notifications will be skipped
	}

	// Initialize resource UID resolver for name-to-UID resolution
	uidResolver := service.NewResourceUIDResolver(&cfg.UIDResolver, logger.With("component", "resource-resolver"))

	// Initialize metrics adapter (always enabled, forwards metrics queries to external adapter)
	metricsAdapter := service.NewMetricsAdapter(
		cfg.Adapters.MetricsAdapterURL,
		cfg.Adapters.MetricsAdapterTimeout,
		uidResolver,
		logger.With("component", "metrics-adapter"),
	)
	logger.Info("Metrics adapter initialized", "adapter_url", sanitizeURL(cfg.Adapters.MetricsAdapterURL))

	// Initialize FinOps adapter (forwards cost-insights queries to external adapter)
	finopsAdapter, err := service.NewFinOpsAdapter(
		cfg.Adapters.FinOpsAdapterURL,
		cfg.Adapters.FinOpsAdapterTimeout,
		uidResolver,
		logger.With("component", "finops-adapter"),
	)
	if err != nil {
		logger.Error("Failed to create finops adapter", "error", err)
		os.Exit(1)
	}
	logger.Info("FinOps adapter initialized", "adapter_url", sanitizeURL(cfg.Adapters.FinOpsAdapterURL))

	// Initialize metrics adapter HTTP client for alert CRUD forwarding
	metricsAdapterClient := &http.Client{
		Timeout: cfg.Adapters.MetricsAdapterTimeout,
	}

	// Initialize logs adapter
	logger.Info("Initializing logs adapter", "adapter_url", sanitizeURL(cfg.Adapters.LogsAdapterURL))
	concreteLogsAdapter, err := service.NewLogsAdapter(service.LogsAdapterConfig{
		BaseURL: cfg.Adapters.LogsAdapterURL,
		Timeout: cfg.Adapters.LogsAdapterTimeout,
	})
	if err != nil {
		logger.Error("Failed to create logs adapter", "error", err)
		os.Exit(1)
	}
	var logsAdapter observability.LogsAdapter = concreteLogsAdapter
	logger.Info("Logs adapter initialized")

	// Initialize tracing adapter
	logger.Info("Initializing tracing adapter", "adapter_url", sanitizeURL(cfg.Adapters.TracingAdapterURL))
	tracingAdapter, err := service.NewTracingAdapter(service.TracingAdapterConfig{
		BaseURL:                  cfg.Adapters.TracingAdapterURL,
		Timeout:                  cfg.Adapters.TracingAdapterTimeout,
		RawQueryTimeout:          cfg.Adapters.TracingRawQueryTimeout,
		RawQueryMaxResponseBytes: cfg.Adapters.TracingRawQueryMaxResponseBytes,
	})
	if err != nil {
		logger.Error("Failed to create tracing adapter", "error", err)
		os.Exit(1)
	}
	logger.Info("Tracing adapter initialized")

	// Initialize authz client
	authzClient, err := observerAuthz.NewClient(&cfg.Authz, logger.With("component", "authz-client"))
	if err != nil {
		logger.Error("Failed to create authz client", "error", err)
		os.Exit(1)
	}

	// A nil PDP makes the authz-wrapped services skip authorization checks entirely.
	var pdp authzcore.PDP = authzClient
	if cfg.Authz.Disabled {
		logger.Warn("Authorization is DISABLED (AUTHZ_DISABLED=true) - all requests will be permitted")
		pdp = nil
	}

	// Initialize HTTP server
	mux := http.NewServeMux()

	// Initialize logs service
	logsService, logsServiceErr := service.NewLogsService(
		logsAdapter, uidResolver, cfg, logger.With("component", "logs-service"),
	)
	if logsServiceErr != nil {
		logger.Error("Failed to initialize logs service", "error", logsServiceErr)
		os.Exit(1)
	}

	// Initialize events service
	eventsService, eventsServiceErr := service.NewEventsService(
		concreteLogsAdapter, uidResolver, cfg, logger.With("component", "events-service"),
	)
	if eventsServiceErr != nil {
		logger.Error("Failed to initialize events service", "error", eventsServiceErr)
		os.Exit(1)
	}

	// Use the metrics adapter as the MetricsQuerier (forwards to external metrics-adapter service)
	var metricsService service.MetricsQuerier = metricsAdapter

	// Initialize traces service
	tracesService, tracesServiceErr := service.NewTracesService(
		tracingAdapter, uidResolver, cfg, logger.With("component", "traces-service"),
	)
	if tracesServiceErr != nil {
		logger.Error("Failed to initialize traces service", "error", tracesServiceErr)
		os.Exit(1)
	}
	logger.Info("Traces service initialized")

	// Initialize health service
	healthService, healthServiceErr := service.NewHealthService(logger.With("component", "health-service"))
	if healthServiceErr != nil {
		logger.Error("Failed to initialize health service", "error", healthServiceErr)
		os.Exit(1)
	}

	alertEntryStore, err := alertentry.New(
		cfg.Alerting.AlertStoreBackend,
		cfg.Alerting.AlertStoreDSN,
		logger.With("component", "alert-entry-store"),
	)
	if err != nil {
		log.Fatalf("Failed to initialize alert entry store: %v", err)
	}
	if err := alertEntryStore.Initialize(context.Background()); err != nil {
		log.Fatalf("Failed to initialize alert entry store schema: %v", err)
	}
	defer func() {
		if closeErr := alertEntryStore.Close(); closeErr != nil {
			logger.Error("Failed to close alert entry store", "error", closeErr)
		}
	}()

	incidentEntryStore, err := incidententry.New(
		cfg.Alerting.AlertStoreBackend,
		cfg.Alerting.AlertStoreDSN,
		logger.With("component", "incident-entry-store"),
	)
	if err != nil {
		log.Fatalf("Failed to initialize incident entry store: %v", err)
	}
	if err := incidentEntryStore.Initialize(context.Background()); err != nil {
		log.Fatalf("Failed to initialize incident entry store schema: %v", err)
	}
	defer func() {
		if closeErr := incidentEntryStore.Close(); closeErr != nil {
			logger.Error("Failed to close incident entry store", "error", closeErr)
		}
	}()

	// Never fatal: a Delivery Insights store that cannot be set up turns the
	// feature off rather than the Observer. See newDeliveryInsightsStore.
	deliveryInsightsStore, closeDeliveryInsightsStore := newDeliveryInsightsStore(
		cfg, logger.With("component", "delivery-insights-store"))
	defer closeDeliveryInsightsStore()

	// Initialize alert service for the internal v1alpha1 API
	alertService := service.NewAlertService(
		alertEntryStore,
		incidentEntryStore,
		k8sClient,
		cfg,
		logger.With("component", "alert-service"),
		cfg.Alerting.RCAServiceURL,
		cfg.Alerting.AIRCAEnabled,
		uidResolver,
		concreteLogsAdapter,
		cfg.Adapters.MetricsAdapterURL,
		metricsAdapterClient,
		cfg.Alerting.FinOpsAgentURL,
		cfg.Alerting.FinOpsAgentEnabled,
	)

	// Assigned once the aggregator is started, below, and nil when collection is
	// off. The service reads it through a closure rather than a method value,
	// which would bind the nil receiver here and never see the assignment.
	//
	// It only reads while serving a request, which cannot happen before the server
	// goroutine starts, so the write is ordered ahead of every read.
	var (
		doraAggregator *aggregator.Aggregator
		backgroundWG   *sync.WaitGroup
	)

	// Data availability travels with every metrics response, so a client can tell
	// "nothing was deployed" from "nothing is being collected".
	deliveryInsightsService := service.NewDeliveryInsightsService(
		deliveryInsightsStore, uidResolver, logger.With("component", "delivery-insights-service"),
		cfg.DeliveryInsights.Enabled,
		func() bool { return doraAggregator.EventsActive() },
	)

	// Wrap services with authorization checks.
	// Both the API handler and MCP handler share the same authz-wrapped instances
	// so authorization logic is enforced once, in the service layer.
	authzLogsService := service.NewLogsServiceWithAuthz(logsService, pdp, logger.With("component", "authz-logs"))
	authzPlatformLogsService := service.NewPlatformLogsServiceWithAuthz(
		service.NewPlatformLogsService(concreteLogsAdapter, logger.With("component", "platform-logs")),
		pdp, logger.With("component", "authz-platform-logs"))
	authzAuditLogsService := service.NewAuditLogsServiceWithAuthz(
		service.NewAuditLogsService(concreteLogsAdapter, logger.With("component", "audit-logs")),
		pdp, logger.With("component", "authz-audit-logs"))
	authzEventsService := service.NewEventsServiceWithAuthz(
		eventsService, pdp, logger.With("component", "authz-events"))
	authzMetricsService := service.NewMetricsServiceWithAuthz(
		metricsService, pdp, logger.With("component", "authz-metrics"))
	authzTracesService := service.NewTracesServiceWithAuthz(
		tracesService, pdp, logger.With("component", "authz-traces"))
	authzFinOpsService := service.NewFinOpsServiceWithAuthz(
		finopsAdapter, pdp, logger.With("component", "authz-finops"))
	authzAlertIncidentService := service.NewAlertIncidentServiceWithAuthz(
		alertService, pdp, logger.With("component", "authz-alerts-incidents"))
	authzDeliveryInsightsService := service.NewDeliveryInsightsServiceWithAuthz(
		deliveryInsightsService, pdp, logger.With("component", "authz-delivery-insights"))

	// Initialize new API handler
	newAPIHandler := apihandler.NewHandler(
		healthService,
		authzLogsService,
		authzPlatformLogsService,
		authzAuditLogsService,
		authzEventsService,
		authzMetricsService,
		authzAlertIncidentService,
		authzTracesService,
		authzFinOpsService,
		oauthMetadataConfig(logger),
		authzDeliveryInsightsService,
		logger.With("component", "api-handler"),
	)

	// Initialize internal handler for alert CRUD and webhook (no auth, port 8081)
	internalHandler := apihandler.NewInternalHandler(
		alertService,
		logger.With("component", "internal-handler"),
	)

	// ===== Initialize Middlewares =====

	// Global middlewares - applied to the non-spec routes below. The generated
	// routes get their own composed chain from apihandler.ObserverMiddlewares
	// and apihandler.InternalMiddlewares.
	loggerMiddleware := apilogger.Middleware(logger)
	recoveryMiddleware := observermiddleware.Recovery(logger)

	// One Emitter shared across all three surfaces, so one policy applies to
	// every one of them. The middlewares that consume it are built inside the
	// composers, mirroring openriti-api's OpenAPIMiddlewares.
	auditEmitter, err := initAuditEmitter(cfg)
	if err != nil {
		logger.Error("Failed to initialize audit", "error", err)
		os.Exit(1)
	}
	auditMiddlewareConfig := cfg.Audit.MiddlewareConfig()

	// Initialize JWT middleware
	jwtAuth := initJWTMiddleware(cfg, logger)

	// ===== Non-spec routes =====
	//
	// /mcp cannot be a spec operation: it is streaming JSON-RPC rather than
	// request/response, and the generated chain's wrapped ResponseWriter breaks
	// the http.Hijacker it needs. It is registered on the base mux before the
	// generated routes are layered on.
	//
	// The generated routes carry their middleware via HandlerWithOptions, so
	// anything registered directly on the mux must be wrapped here or it gets no
	// logger and no recovery, turning a handler panic into a dropped connection.
	routes := middleware.NewRouteBuilder(mux).With(loggerMiddleware, recoveryMiddleware)

	// Initialize new MCP handler backed by the authz-wrapped service layer
	newMCPHandler, err := observermcp.NewMCPHandler(
		healthService,
		authzLogsService,
		authzPlatformLogsService,
		authzEventsService,
		authzMetricsService,
		authzAlertIncidentService,
		authzTracesService,
		authzFinOpsService,
		authzAuditLogsService,
		authzDeliveryInsightsService,
		logger.With("component", "mcp-handler"),
	)
	if err != nil {
		log.Fatalf("Failed to create MCP handler: %v", err)
	}
	// The DORA tools list the namespace's environments to default to production.
	newMCPHandler.WithEnvironmentLister(uidResolver)

	mcpBindings, err := observeraudit.MCPBindings()
	if err != nil {
		logger.Error("Failed to build MCP audit bindings", "error", err)
		os.Exit(1)
	}
	newMCPServer, err := observermcp.NewHTTPServer(newMCPHandler, mcpaudit.MiddlewareOptions{
		Emitter:  auditEmitter,
		Bindings: mcpBindings,
		Config:   auditMiddlewareConfig,
	})
	if err != nil {
		logger.Error("Failed to create MCP server", "error", err)
		os.Exit(1)
	}

	// MCP endpoint. Ordering lives in apihandler.MCPMiddlewares, matching the
	// two generated-route composers — main.go supplies dependencies only.
	mcpMiddlewares, err := apihandler.MCPMiddlewares(apihandler.MCPMiddlewareOptions{
		Auth401: initMCPMiddleware(logger),
		JWTAuth: jwtAuth,
	})
	if err != nil {
		logger.Error("Failed to build MCP middlewares", "error", err)
		os.Exit(1)
	}
	routes.Group(mcpMiddlewares...).Handle("/mcp", newMCPServer)

	// ===== Public API routes (port 9097) =====
	//
	// Registered by generated code from openapi/observer-api.yaml, layered onto
	// the same mux carrying the non-spec routes above.
	//
	// Authentication is spec-driven: auth.OpenAPIAuth reads the scopes context
	// key the generated wrapper sets, so the operations marked `security: []`
	// stay public and the rest require a Bearer token. No route is selected by
	// hand here.
	publicAPILogger := logger.With("component", "public-api")
	authMiddleware := auth.OpenAPIAuth(jwtAuth, gen.BearerAuthScopes)

	observerMiddlewares, err := apihandler.ObserverMiddlewares(apihandler.ObserverMiddlewareOptions{
		Logger:         publicAPILogger,
		AuthMiddleware: authMiddleware,
		AuditEmitter:   auditEmitter,
		AuditConfig:    auditMiddlewareConfig,

		RawQueryMaxRequestBytes: cfg.Adapters.TracingRawQueryMaxRequestBytes,
	})
	if err != nil {
		logger.Error("Failed to build observer middlewares", "error", err)
		os.Exit(1)
	}

	publicStrictHandler := gen.NewStrictHandlerWithOptions(
		newAPIHandler,
		nil,
		gen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  apihandler.StrictRequestErrorHandler(publicAPILogger),
			ResponseErrorHandlerFunc: apihandler.StrictResponseErrorHandler(publicAPILogger),
		},
	)

	publicHTTPHandler := gen.HandlerWithOptions(publicStrictHandler, gen.StdHTTPServerOptions{
		BaseRouter:  mux,
		Middlewares: observerMiddlewares,
		// Parameter binding rejects a request before the handler runs; without
		// this hook that response is plain text rather than gen.ErrorResponse.
		ErrorHandlerFunc: apihandler.ParamBindingErrorHandler(publicAPILogger),
	})

	// Create HTTP server
	// CORS wraps the entire mux so it intercepts OPTIONS preflight requests
	// before the mux's method-based routing returns 405.
	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	//
	// Raw trace queries may run up to their own timeout, which can be longer than
	// the server's write timeout, so that one route gets a longer write deadline.
	// The deadline starts when the request arrives, and the adapter's timeout
	// only when the query is forwarded, so it also covers the work before
	// forwarding: reading the body and the authorization check. It never
	// shortens the server's own write timeout.
	rawQueryWriteDeadline := max(cfg.Server.WriteTimeout, cfg.Server.ReadTimeout+cfg.Authz.Timeout+
		cfg.Adapters.TracingRawQueryTimeout+2*service.RawQueryDeadlineMargin)
	server := &http.Server{
		Addr: addr,
		Handler: observermiddleware.ExtendWriteDeadline(
			http.MethodPost, apihandler.RawTracesQueryPath, rawQueryWriteDeadline, publicAPILogger,
		)(observermiddleware.CORS(cfg.CORS.AllowedOrigins)(publicHTTPHandler)),
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	// ===== Internal Server (port 8081) — v1alpha1 alert CRUD =====
	//
	// Registered by generated code from openapi/observer-internal-api.yaml.
	//
	// No auth middleware: the internal spec declares no security scheme because
	// this port has none, and the ObservabilityAlertRule controller that calls
	// it sends no Authorization header.
	internalAPILogger := logger.With("component", "internal-api")
	internalMux := http.NewServeMux()

	// The error hooks are supplied explicitly so a malformed body returns
	// gen.ErrorResponse JSON rather than the generated default's plain text.
	internalStrictHandler := internalgen.NewStrictHandlerWithOptions(
		internalHandler,
		nil,
		internalgen.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  apihandler.StrictRequestErrorHandler(internalAPILogger),
			ResponseErrorHandlerFunc: apihandler.StrictResponseErrorHandler(internalAPILogger),
		},
	)

	// Middleware ordering lives in apihandler.InternalMiddlewares; main.go
	// supplies dependencies only.
	internalMiddlewares, err := apihandler.InternalMiddlewares(apihandler.InternalMiddlewareOptions{
		Logger:       internalAPILogger,
		AuditEmitter: auditEmitter,
		AuditConfig:  auditMiddlewareConfig,
	})
	if err != nil {
		logger.Error("Failed to build internal middlewares", "error", err)
		os.Exit(1)
	}

	internalHTTPHandler := internalgen.HandlerWithOptions(internalStrictHandler, internalgen.StdHTTPServerOptions{
		BaseRouter:       internalMux,
		Middlewares:      internalMiddlewares,
		ErrorHandlerFunc: apihandler.ParamBindingErrorHandler(internalAPILogger),
	})

	internalAddr := fmt.Sprintf(":%d", cfg.Server.InternalPort)
	internalServer := &http.Server{
		Addr:         internalAddr,
		Handler:      internalHTTPHandler,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	// Graceful shutdown using signal context (also stops background workers)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Start the DORA aggregator, which folds delivery signals into the delivery insights store.
	backgroundWG, doraAggregator = startDoraAggregator(
		ctx, cfg, deliveryInsightsStore, incidentEntryStore, concreteLogsAdapter, logger)

	// Mark alert notifications that a stopped observer left pending as interrupted.
	go alertService.RunStaleDeliverySweep(ctx, staleDeliverySweepInterval)

	// Start main server
	go func() {
		logger.Info("Starting server", "address", addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	// Start internal server
	go func() {
		logger.Info("Starting internal server", "address", internalAddr)
		if err := internalServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Failed to start internal server: %v", err)
		}
	}()

	// Wait for interrupt signal
	<-ctx.Done()

	logger.Info("Shutting down server...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()

	shutdownServers(shutdownCtx, server, internalServer, backgroundWG, logger)

	// The servers no longer accept alerts, so let the notifications in flight finish.
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), alertService.MaxDispatchDuration())
	defer cancelDrain()
	alertService.DrainNotifications(drainCtx)
	logger.Info("Server shutdown complete")
}

// shutdownServers drains both HTTP servers and the background workers under one
// deadline. Split out of main so its four failure branches do not sit in main's
// control flow.
//
// Background workers are drained alongside server shutdown rather than before
// it, and bounded by the same timeout: an in-flight aggregator tick must not
// hold the process past the deadline, or the pod is SIGKILLed before
// connections drain.
func shutdownServers(
	shutdownCtx context.Context,
	server, internalServer *http.Server,
	backgroundWG *sync.WaitGroup,
	logger *slog.Logger,
) {
	var wg sync.WaitGroup
	wg.Add(3)

	go func() {
		defer wg.Done()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("Main server forced to shutdown: %v", err)
		}
	}()

	go func() {
		defer wg.Done()
		if err := internalServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("Internal server forced to shutdown: %v", err)
		}
	}()

	go func() {
		defer wg.Done()
		if !waitForGroup(shutdownCtx, backgroundWG) {
			logger.Warn("Background workers did not finish before the shutdown timeout")
		}
	}()

	wg.Wait()
}

// newDeliveryInsightsStore opens the delivery insights store and applies its
// migrations, returning the store and the function that closes it. The caller
// defers that function.
//
// It never fails the Observer. Delivery Insights is one optional feature, on by
// default, and the alert and incident stores -- set up just before, on the same
// database by default -- have already shown that database is reachable. What can
// still fail here is the feature's own: a migration, a role without the
// privilege to create its tables, a separately configured store, a schema left
// by a newer Observer, or settings that did not validate. Each turns Delivery
// Insights off, with one error line naming the cause, and leaves logs, alerts,
// traces and MCP running. A restart retries, which is what fixing any of those
// needs anyway.
//
// Off is the state the rest of startup already handles: with
// cfg.DeliveryInsights.Enabled false the aggregator is not started and the read
// API reports nothing collected.
//
// The alert and incident stores are initialized inline in main, and this would
// read better beside them. It cannot be: main sits at exactly the gocyclo limit
// of 30.
func newDeliveryInsightsStore(
	cfg *config.Config,
	logger *slog.Logger,
) (deliveryinsights.Store, func()) {
	noStore := func() {}
	if reason := cfg.DeliveryInsights.DisabledReason; reason != nil {
		logger.Error(deliveryInsightsDisabledMessage+" Its configuration is invalid.", "error", reason)
		return nil, noStore
	}
	// With the flag off, nothing is set up and nothing is written, which the read
	// API reports as not collecting.
	if !cfg.DeliveryInsights.Enabled {
		return nil, noStore
	}

	store, err := deliveryinsights.New(cfg.DeliveryInsights.StoreBackend, cfg.DeliveryInsights.StoreDSN, logger)
	if err != nil {
		disableDeliveryInsights(cfg, logger, "Its store could not be opened.", err)
		return nil, noStore
	}
	if err := store.Initialize(context.Background()); err != nil {
		disableDeliveryInsights(cfg, logger, "Its store schema could not be set up.", err)
		if closeErr := store.Close(); closeErr != nil {
			logger.Error("Failed to close delivery insights store", "error", closeErr)
		}
		return nil, noStore
	}
	return store, func() {
		if closeErr := store.Close(); closeErr != nil {
			logger.Error("Failed to close delivery insights store", "error", closeErr)
		}
	}
}

// deliveryInsightsDisabledMessage opens every line that reports Delivery Insights
// turning itself off, so one search finds them all.
const deliveryInsightsDisabledMessage = "Delivery Insights is disabled until the Observer restarts; " +
	"everything else is unaffected."

// disableDeliveryInsights turns the feature off for the rest of the process and
// says why.
func disableDeliveryInsights(cfg *config.Config, logger *slog.Logger, cause string, err error) {
	cfg.DeliveryInsights.Enabled = false
	logger.Error(deliveryInsightsDisabledMessage+" "+cause, "error", err)
}

// startDoraAggregator starts the DORA aggregator, which folds incidents and delivery
// events into the delivery insights store. It returns a WaitGroup that completes once
// the aggregator has stopped; when aggregation is disabled the group is already done.
func startDoraAggregator(
	ctx context.Context,
	cfg *config.Config,
	store deliveryinsights.Store,
	incidents incidententry.IncidentEntryStore,
	logsAdapter aggregator.EventsSource,
	logger *slog.Logger,
) (*sync.WaitGroup, *aggregator.Aggregator) {
	var wg sync.WaitGroup
	if !cfg.DeliveryInsights.Enabled {
		logger.Info("Delivery Insights is disabled (FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED=false)")
		return &wg, nil
	}

	// The sweep is always attempted. Whether the deployed adapter can serve it is
	// discovered from a 501 on the first tick, not declared up front.
	eventsSource := logsAdapter

	doraAggregator := aggregator.New(
		store,
		incidents,
		eventsSource,
		aggregator.Config{
			Interval:          cfg.DeliveryInsights.AggregationInterval,
			Overlap:           cfg.DeliveryInsights.AggregationOverlap,
			AttributionWindow: cfg.DeliveryInsights.AttributionWindow,
			IncidentLookback:  cfg.DeliveryInsights.IncidentLookback,
		},
		logger.With("component", "dora-aggregator"),
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		doraAggregator.Run(ctx)
	}()
	return &wg, doraAggregator
}

// waitForGroup waits for wg, returning false if ctx is done first.
func waitForGroup(ctx context.Context, wg *sync.WaitGroup) bool {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// sanitizeURL strips userinfo (user:password) from a URL so it can be safely logged.
// On parse failure, returns "<invalid url>" rather than the raw string to avoid leaking
// credentials embedded in a malformed URL.
func sanitizeURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid url>"
	}
	u.User = nil
	return u.String()
}

func initLogger(level string) *slog.Logger {
	var logLevel slog.Level

	switch level {
	case "debug":
		logLevel = slog.LevelDebug
	case "info":
		logLevel = slog.LevelInfo
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{
		Level: logLevel,
	}

	// Use JSON handler for production, text handler for debug
	var handler slog.Handler
	if level == "debug" {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}

	return slog.New(handler)
}

// createBootstrapLogger creates a minimal logger for early initialization
func createBootstrapLogger() *slog.Logger {
	opts := &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}

	// Use JSON handler for structured logging
	handler := slog.NewJSONHandler(os.Stderr, opts)
	return slog.New(handler)
}

// initJWTMiddleware initializes the JWT authentication middleware with configuration from environment
func initJWTMiddleware(cfg *config.Config, logger *slog.Logger) func(http.Handler) http.Handler {
	jwtDisabled := !jwtEnabled()
	jwksURL := os.Getenv(apiconfig.EnvJWKSURL)
	jwtIssuer := os.Getenv(apiconfig.EnvJWTIssuer)
	jwtAudience := os.Getenv(apiconfig.EnvJWTAudience)
	jwksURLTLSInsecureSkipVerify := os.Getenv(apiconfig.EnvJWKSURLTLSInsecureSkipVerify) == "true"

	// Convert single audience string to slice (for backward compatibility)
	var jwtAudiences []string
	if jwtAudience != "" {
		jwtAudiences = []string{jwtAudience}
	}

	// Create subject type detector from configuration
	var detector *jwt.Resolver
	if len(cfg.Auth.SubjectTypes) > 0 {
		var err error
		detector, err = jwt.NewResolver(cfg.Auth.SubjectTypes)
		if err != nil {
			logger.Error("Failed to create JWT subject resolver", "error", err)
		} else {
			logger.Info("JWT subject resolver initialized", "subject_types_count", len(cfg.Auth.SubjectTypes))
		}
	}

	// Configure JWT middleware
	jwtConfig := jwt.Config{
		Disabled:                     jwtDisabled,
		JWKSURL:                      jwksURL,
		ValidateIssuer:               jwtIssuer,
		ValidateAudiences:            jwtAudiences,
		JWKSURLTLSInsecureSkipVerify: jwksURLTLSInsecureSkipVerify,
		Detector:                     detector,
		Logger:                       logger,
	}

	return jwt.Middleware(jwtConfig)
}

// initMCPMiddleware initializes the MCP middleware that adds WWW-Authenticate header to 401 responses
// initAuditEmitter validates the generated audit table against the specs
// observer actually serves, then builds the single Emitter every surface
// shares.
//
// The partition check comes first and is fatal: OperationsIn filters the table
// per spec, so an operation matching neither spec would be dropped from both
// ports and silently never audited. Failing at startup matches how the
// middleware composers treat a nil emitter or an unresolvable
// RESTResourceParam.
func initAuditEmitter(cfg *config.Config) (*audit.Emitter, error) {
	publicSwagger, err := gen.GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("failed to load public OpenAPI spec: %w", err)
	}
	internalSwagger, err := internalgen.GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("failed to load internal OpenAPI spec: %w", err)
	}
	if err := observeraudit.VerifyOperationsPartition(publicSwagger, internalSwagger); err != nil {
		return nil, err
	}

	auditPolicies, err := cfg.Audit.BuildPolicySet(
		auditconfig.NewVocabulary(observeraudit.GetOperations()), cfg.Auth.KnownActorTypes())
	if err != nil {
		return nil, fmt.Errorf("failed to build audit policy set: %w", err)
	}
	return audit.NewEmitter("observer", auditPolicies, audit.NewLogger(os.Stdout))
}

func initMCPMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	// Get observer base URL from environment variables
	observerBaseURL := os.Getenv("OBSERVER_BASE_URL")
	if observerBaseURL == "" {
		// Default to localhost for development
		observerBaseURL = "http://localhost:9097"
		logger.Warn("OBSERVER_BASE_URL not set, using default", "url", observerBaseURL)
	}
	resourceMetadataURL := observerBaseURL + "/.well-known/oauth-protected-resource"

	return mcpmiddleware.Auth401Interceptor(resourceMetadataURL, mcpOAuthScopes())
}

// oauthMetadataConfig resolves what the RFC 9728 protected-resource metadata
// advertises. apihandler.GetOAuthProtectedResourceMetadata renders it; this
// only supplies the values.
func oauthMetadataConfig(logger *slog.Logger) apihandler.OAuthMetadataConfig {
	// Get configuration from environment variables
	observerBaseURL := os.Getenv("OBSERVER_BASE_URL")
	if observerBaseURL == "" {
		// Default to localhost for development
		observerBaseURL = "http://localhost:9097"
		logger.Warn("OBSERVER_BASE_URL not set, using default", "url", observerBaseURL)
	}

	authServerBaseURL := os.Getenv(apiconfig.EnvAuthServerBaseURL)
	if authServerBaseURL == "" {
		authServerBaseURL = apiconfig.DefaultThunderBaseURL
	}

	return apihandler.OAuthMetadataConfig{
		ResourceName: "OpenRiti Observer MCP Server",
		ResourceURL:  observerBaseURL + "/mcp",
		AuthorizationServers: []string{
			authServerBaseURL,
		},
		ScopesSupported: mcpOAuthScopes(),
		SecurityEnabled: jwtEnabled(),
	}
}

// jwtEnabled reports whether the JWT middleware will enforce authentication.
// Shared by initJWTMiddleware and the protected-resource metadata so the two
// cannot disagree about it.
func jwtEnabled() bool {
	return os.Getenv(apiconfig.EnvJWTDisabled) != "true"
}

// mcpOAuthScopes returns the OAuth scopes to advertise for the MCP endpoint.
// Operators can override via MCP_OAUTH_SCOPES (space-delimited) when an
// authorization server's scopes_supported doesn't match what the app client
// actually allows (see issue #3217).
func mcpOAuthScopes() []string {
	raw := os.Getenv(apiconfig.EnvMCPOAuthScopes)
	if raw == "" {
		return []string{"openid", "profile", "email"}
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return []string{"openid", "profile", "email"}
	}
	return fields
}

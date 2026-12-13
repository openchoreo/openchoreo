// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-viper/mapstructure/v2"
	koanfyaml "github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
	"gopkg.in/yaml.v3"

	"github.com/openchoreo/openchoreo/internal/auditconfig"
	coreconfig "github.com/openchoreo/openchoreo/internal/config"
	observeraudit "github.com/openchoreo/openchoreo/internal/observer/audit"
	"github.com/openchoreo/openchoreo/internal/observer/notifications/destination"
	"github.com/openchoreo/openchoreo/internal/server/middleware/auth/subject"
)

// MaxLimit is the maximum number of results that can be returned by any query endpoint.
// This matches the OpenAPI spec's maximum for the limit field.
const MaxLimit = 1000

// Supported SQL store backends for the alert/incident and delivery insights stores.
const (
	storeBackendSQLite     = "sqlite"
	storeBackendPostgreSQL = "postgresql"
)

// defaultAlertStoreDSN is the SQLite file the alert store uses by default.
const defaultAlertStoreDSN = "file:/data/alerts.db?_journal=WAL"

// Config holds all configuration for the logging service
type Config struct {
	Server           ServerConfig           `koanf:"server"`
	Auth             AuthConfig             `koanf:"auth"`
	Authz            AuthzConfig            `koanf:"authz"`
	Logging          LoggingConfig          `koanf:"logging"`
	Alerting         AlertingConfig         `koanf:"alerting"`
	DeliveryInsights DeliveryInsightsConfig `koanf:"deliveryinsights"`
	Adapters         AdaptersConfig         `koanf:"adapters"`
	UIDResolver      UIDResolverConfig      `koanf:"uid_resolver"`
	CORS             CORSConfig             `koanf:"cors"`
	LogLevel         string                 `koanf:"loglevel"`
	// Audit defines audit logging settings. Loaded from the audit: key of the
	// same supplementary YAML file auth.subject_types comes from — see
	// loadAuditConfig — since audit.policies is a nested list the flat
	// env-var mapping below can't represent.
	Audit auditconfig.AuditConfig `koanf:"-"`
}

// AdaptersConfig holds adapter configuration
type AdaptersConfig struct {
	LogsAdapterURL     string        `koanf:"logs.adapter.url"`
	LogsAdapterTimeout time.Duration `koanf:"logs.adapter.timeout"`

	TracingAdapterURL     string        `koanf:"tracing.adapter.url"`
	TracingAdapterTimeout time.Duration `koanf:"tracing.adapter.timeout"`

	// Raw trace queries run in the tracing backend's own query language, so
	// they are bounded by these limits rather than by a scope.
	TracingRawQueryTimeout          time.Duration `koanf:"tracing.rawquery.timeout"`
	TracingRawQueryMaxRequestBytes  int64         `koanf:"tracing.rawquery.max.request.bytes"`
	TracingRawQueryMaxResponseBytes int64         `koanf:"tracing.rawquery.max.response.bytes"`
	// Limits on how many raw trace queries run at once and how often each
	// caller may run them, per Observer replica. Zero turns a limit off.
	TracingRawQueryMaxConcurrent     int `koanf:"tracing.rawquery.max.concurrent"`
	TracingRawQueryRequestsPerMinute int `koanf:"tracing.rawquery.requests.per.minute"`
	TracingRawQueryBurst             int `koanf:"tracing.rawquery.burst"`

	MetricsAdapterURL     string        `koanf:"metrics.adapter.url"`
	MetricsAdapterTimeout time.Duration `koanf:"metrics.adapter.timeout"`

	FinOpsAdapterURL     string        `koanf:"finops.adapter.url"`
	FinOpsAdapterTimeout time.Duration `koanf:"finops.adapter.timeout"`
}

// ServerConfig holds HTTP server configuration
type ServerConfig struct {
	Port            int           `koanf:"port"`
	InternalPort    int           `koanf:"internal.port"`
	ReadTimeout     time.Duration `koanf:"read.timeout"`
	WriteTimeout    time.Duration `koanf:"write.timeout"`
	ShutdownTimeout time.Duration `koanf:"shutdown.timeout"`
}

// CORSConfig holds CORS configuration
type CORSConfig struct {
	AllowedOrigins []string `koanf:"allowed.origins"`
}

// AuthConfig holds authentication configuration
type AuthConfig struct {
	JWTSecret    string                   `koanf:"jwt.secret"`
	EnableAuth   bool                     `koanf:"enable.auth"`
	RequiredRole string                   `koanf:"required.role"`
	SubjectTypes []subject.UserTypeConfig `koanf:"subject_types"`
}

// AuthzConfig holds authorization configuration
type AuthzConfig struct {
	ServiceURL            string        `koanf:"service.url"`
	Timeout               time.Duration `koanf:"timeout"`
	TLSInsecureSkipVerify bool          `koanf:"tls.insecure.skip.verify"`
	// Disabled skips all PDP authorization checks (mirrors JWT_DISABLED).
	// Development/demo affordance only — never enable in production.
	Disabled bool `koanf:"disabled"`
}

// LoggingConfig holds application logging configuration
type LoggingConfig struct {
	MaxLogLimit          int `koanf:"max.log.limit"`
	DefaultLogLimit      int `koanf:"default.log.limit"`
	DefaultBuildLogLimit int `koanf:"default.build.log.limit"`
	MaxLogLinesPerFile   int `koanf:"max.log.lines.per.file"`
}

// AlertingConfig holds configuration related to alerting features
type AlertingConfig struct {
	// RCAServiceURL is the base URL for the AI RCA (Root Cause Analysis) service.
	// Used for health checks and triggering RCA analysis.
	RCAServiceURL string `koanf:"rca.service.url"`
	// AIRCAEnabled controls whether AI-powered root cause analysis is enabled.
	AIRCAEnabled bool `koanf:"ai.rca.enabled"`
	// ObservabilityNamespace is the Kubernetes namespace where openchoreo-observability-plane is deployed.
	// Used for creating/listing PrometheusRule CRs for metric-based alerting.
	ObservabilityNamespace string `koanf:"observability.namespace"`
	// AlertStoreBackend controls where fired alert entries are persisted.
	// Supported values: sqlite (default), postgresql.
	AlertStoreBackend string `koanf:"alert.store.backend"`
	// AlertStoreDSN is the SQL connection string for alert entry storage.
	AlertStoreDSN string `koanf:"alert.store.dsn"`
	// AlertSuppressionWindow is the duration within which duplicate alerts
	// for the same alert rule are suppressed. Set to 0 to disable suppression.
	AlertSuppressionWindow time.Duration `koanf:"alert.suppression.window"`
	// NotificationMaxAttempts is how many times a notification is sent to a channel before it is
	// recorded as failed. Only temporary failures are retried.
	NotificationMaxAttempts int `koanf:"notification.max.attempts"`
	// NotificationAttemptTimeout bounds one attempt to send a notification to a channel.
	NotificationAttemptTimeout time.Duration `koanf:"notification.attempt.timeout"`
	// NotificationRetryBackoff is the delay before the first retry. It doubles for each later retry.
	NotificationRetryBackoff time.Duration `koanf:"notification.retry.backoff"`
	// NotificationPrivateDestinations are the private addresses that notifications may be sent to,
	// besides public ones. Read from ALERT_NOTIFICATION_PRIVATE_DESTINATIONS, a comma-separated
	// list of IP addresses, CIDRs and host names.
	NotificationPrivateDestinations destination.Entries `koanf:"-"`
	// NotificationProtectedHosts are hosts that notifications never reach, besides the adapters
	// and agents the observer uses: the observer's own services. Read from
	// ALERT_NOTIFICATION_PROTECTED_HOSTS, a comma-separated list.
	NotificationProtectedHosts []string `koanf:"-"`
	// FinOpsAgentURL is the base URL for the FinOps agent service.
	// Used for triggering AI cost analysis for budget alerts.
	FinOpsAgentURL string `koanf:"finops.agent.url"`
	// FinOpsAgentEnabled controls whether FinOps agent integration is enabled.
	FinOpsAgentEnabled bool `koanf:"finops.agent.enabled"`
}

// DeliveryInsightsConfig holds configuration for the Delivery Insights (DORA metrics) store.
type DeliveryInsightsConfig struct {
	// StoreBackend controls where delivery facts and metric rollups are persisted.
	// Supported values: sqlite, postgresql. Empty inherits the alert store backend.
	StoreBackend string `koanf:"store.backend"`
	// StoreDSN is the SQL connection string for delivery insights storage.
	// Empty inherits the alert store DSN so all observer stores share one database,
	// which keeps incident↔deployment attribution a local SQL join.
	StoreDSN string `koanf:"store.dsn"`
	// Enabled runs the DORA aggregator in the observer process: the background loop
	// that folds delivery lifecycle events and incidents into the durable facts and
	// rollups the Delivery Insights API reads. Reads are served whether or not it
	// runs; this only controls whether new facts are derived.
	//
	// This is the whole feature's switch. There is deliberately no separate
	// control for the delivery event sweep: metrics derived from only some of
	// their sources are not a state worth offering. Whether the deployed logs
	// adapter can serve that sweep is discovered at runtime -- one that cannot
	// answers 501 and the aggregator stands the sweep down -- rather than being
	// something an operator has to know about their logging backend and declare
	// here.
	Enabled bool `koanf:"enabled"`
	// AggregationInterval is the aggregator tick interval.
	AggregationInterval time.Duration `koanf:"aggregation.interval"`
	// AggregationOverlap re-reads this much of the previous window each tick to
	// absorb source ingest lag.
	AggregationOverlap time.Duration `koanf:"aggregation.overlap"`
	// AttributionWindow caps how long after a deployment an incident may trigger
	// and still count against it (change failure attribution).
	AttributionWindow time.Duration `koanf:"aggregation.attribution.window"`
	// IncidentLookback is the rolling incident window rescanned every tick (late
	// incident resolutions do not bump ingestion timestamps, so pure watermark
	// increments would miss them).
	IncidentLookback time.Duration `koanf:"aggregation.incident.lookback"`
	// DisabledReason is why Delivery Insights was turned off although Enabled was
	// set: its configuration did not validate. Nil otherwise. Not loaded from
	// anything; validation sets it, and startup logs it.
	DisabledReason error `koanf:"-"`
}

// UIDResolverConfig holds configuration for the resource UID resolver
// which resolves resource names to UIDs via the openchoreo-api
type UIDResolverConfig struct {
	// OpenChoreoAPIURL is the base URL for the openchoreo-api service
	OpenChoreoAPIURL string `koanf:"openchoreo.api.url"`
	// OAuthTokenURL is the OAuth2 token endpoint URL for client credentials grant
	OAuthTokenURL string `koanf:"oauth.token.url"`
	// OAuthClientID is the OAuth2 client ID for authentication
	OAuthClientID string `koanf:"oauth.client.id"`
	// OAuthClientSecret is the OAuth2 client secret for authentication.
	// Ignored when OAuthClientAssertionFile is set.
	OAuthClientSecret string `koanf:"oauth.client.secret"`
	// OAuthClientAssertionFile is the path to a file holding a JWT client assertion
	// (RFC 7523) presented instead of a client secret. Set this to authenticate with a
	// platform-projected identity token, such as Azure Workload Identity or EKS IRSA.
	// Environment variable references are expanded, so ${AZURE_FEDERATED_TOKEN_FILE}
	// follows the path the Azure Workload Identity webhook injects.
	OAuthClientAssertionFile string `koanf:"oauth.client.assertion.file"`
	// OAuthScope is the optional OAuth2 scope to request in the token request
	OAuthScope string `koanf:"oauth.scope"`
	// TLSInsecureSkipVerify skips TLS certificate verification (for development)
	TLSInsecureSkipVerify bool `koanf:"tls.insecure.skip.verify"`
	// Timeout is the HTTP client timeout for API calls
	Timeout time.Duration `koanf:"timeout"`
	// MaxAuthRetry is the maximum number of additional attempts after a 401
	// response from openchoreo-api when resolving a resource UID.
	MaxAuthRetry int `koanf:"max.auth.retry"`
}

// Load loads configuration from environment variables and defaults
func Load() (*Config, error) {
	k := koanf.New(".")

	// Load defaults first
	if err := k.Load(confmap.Provider(getDefaults(), "."), nil); err != nil {
		return nil, fmt.Errorf("failed to load defaults: %w", err)
	}

	// Load auth config file for JWT subject resolution
	authConfigPath := os.Getenv("OBSERVER_AUTH_CONFIG_PATH")
	if authConfigPath == "" {
		authConfigPath = "auth-config.yaml"
	}

	var authCfg struct {
		Auth struct {
			SubjectTypes []subject.UserTypeConfig `yaml:"subject_types"`
		} `yaml:"auth"`
	}
	if _, err := os.Stat(authConfigPath); err == nil {
		data, err := os.ReadFile(authConfigPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read auth config file: %w", err)
		}
		if err := yaml.Unmarshal(data, &authCfg); err != nil {
			return nil, fmt.Errorf("failed to parse auth config file: %w", err)
		}
	}

	// Load environment variables for specific keys we care about
	envOverrides := make(map[string]interface{})

	// Define environment variable mappings
	envMappings := map[string]string{
		"SERVER_PORT":                               "server.port",
		"SERVER_INTERNAL_PORT":                      "server.internal.port",
		"SERVER_READ_TIMEOUT":                       "server.read.timeout",
		"SERVER_WRITE_TIMEOUT":                      "server.write.timeout",
		"SERVER_SHUTDOWN_TIMEOUT":                   "server.shutdown.timeout",
		"AUTH_JWT_SECRET":                           "auth.jwt.secret",
		"AUTH_ENABLE_AUTH":                          "auth.enable.auth",
		"AUTH_REQUIRED_ROLE":                        "auth.required.role",
		"AUTHZ_SERVICE_URL":                         "authz.service.url",
		"AUTHZ_TIMEOUT":                             "authz.timeout",
		"AUTHZ_TLS_INSECURE_SKIP_VERIFY":            "authz.tls.insecure.skip.verify",
		"LOGGING_MAX_LOG_LIMIT":                     "logging.max.log.limit",
		"LOGGING_DEFAULT_LOG_LIMIT":                 "logging.default.log.limit",
		"LOGGING_DEFAULT_BUILD_LOG_LIMIT":           "logging.default.build.log.limit",
		"LOGGING_MAX_LOG_LINES_PER_FILE":            "logging.max.log.lines.per.file",
		"RCA_SERVICE_URL":                           "alerting.rca.service.url",
		"AI_RCA_ENABLED":                            "alerting.ai.rca.enabled",
		"OBSERVABILITY_NAMESPACE":                   "alerting.observability.namespace",
		"ALERT_STORE_BACKEND":                       "alerting.alert.store.backend",
		"ALERT_STORE_DSN":                           "alerting.alert.store.dsn",
		"ALERT_SUPPRESSION_WINDOW":                  "alerting.alert.suppression.window",
		"ALERT_NOTIFICATION_MAX_ATTEMPTS":           "alerting.notification.max.attempts",
		"ALERT_NOTIFICATION_ATTEMPT_TIMEOUT":        "alerting.notification.attempt.timeout",
		"ALERT_NOTIFICATION_RETRY_BACKOFF":          "alerting.notification.retry.backoff",
		"FINOPS_AGENT_URL":                          "alerting.finops.agent.url",
		"FINOPS_AGENT_ENABLED":                      "alerting.finops.agent.enabled",
		"DELIVERY_INSIGHTS_STORE_BACKEND":           "deliveryinsights.store.backend",
		"DELIVERY_INSIGHTS_STORE_DSN":               "deliveryinsights.store.dsn",
		"FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED": "deliveryinsights.enabled",
		"DELIVERY_INSIGHTS_AGGREGATION_INTERVAL":    "deliveryinsights.aggregation.interval",
		"DELIVERY_INSIGHTS_AGGREGATION_OVERLAP":     "deliveryinsights.aggregation.overlap",
		"DELIVERY_INSIGHTS_ATTRIBUTION_WINDOW":      "deliveryinsights.aggregation.attribution.window",
		"DELIVERY_INSIGHTS_INCIDENT_LOOKBACK":       "deliveryinsights.aggregation.incident.lookback",
		"AUTHZ_DISABLED":                            "authz.disabled",
		"LOG_LEVEL":                                 "loglevel",
		"PORT":                                      "server.port",           // Common alias
		"INTERNAL_PORT":                             "server.internal.port",  // Common alias
		"JWT_SECRET":                                "auth.jwt.secret",       // Common alias
		"ENABLE_AUTH":                               "auth.enable.auth",      // Common alias
		"MAX_LOG_LIMIT":                             "logging.max.log.limit", // Common alias
		"LOGS_ADAPTER_URL":                          "adapters.logs.adapter.url",
		"LOGS_ADAPTER_TIMEOUT":                      "adapters.logs.adapter.timeout",
		"TRACING_ADAPTER_URL":                       "adapters.tracing.adapter.url",
		"TRACING_ADAPTER_TIMEOUT":                   "adapters.tracing.adapter.timeout",
		"TRACING_RAW_QUERY_TIMEOUT":                 "adapters.tracing.rawquery.timeout",
		"TRACING_RAW_QUERY_MAX_REQUEST_BYTES":       "adapters.tracing.rawquery.max.request.bytes",
		"TRACING_RAW_QUERY_MAX_RESPONSE_BYTES":      "adapters.tracing.rawquery.max.response.bytes",
		"TRACING_RAW_QUERY_MAX_CONCURRENT":          "adapters.tracing.rawquery.max.concurrent",
		"TRACING_RAW_QUERY_REQUESTS_PER_MINUTE":     "adapters.tracing.rawquery.requests.per.minute",
		"TRACING_RAW_QUERY_BURST":                   "adapters.tracing.rawquery.burst",
		"METRICS_ADAPTER_URL":                       "adapters.metrics.adapter.url",
		"METRICS_ADAPTER_TIMEOUT":                   "adapters.metrics.adapter.timeout",
		"FINOPS_ADAPTER_URL":                        "adapters.finops.adapter.url",
		"FINOPS_ADAPTER_TIMEOUT":                    "adapters.finops.adapter.timeout",
		"UID_RESOLVER_OPENCHOREO_API_URL":           "uid_resolver.openchoreo.api.url",
		"UID_RESOLVER_OAUTH_TOKEN_URL":              "uid_resolver.oauth.token.url",
		"UID_RESOLVER_OAUTH_CLIENT_ID":              "uid_resolver.oauth.client.id",
		"UID_RESOLVER_OAUTH_CLIENT_SECRET":          "uid_resolver.oauth.client.secret",
		"UID_RESOLVER_OAUTH_CLIENT_ASSERTION_FILE":  "uid_resolver.oauth.client.assertion.file",
		"UID_RESOLVER_OAUTH_SCOPE":                  "uid_resolver.oauth.scope",
		"UID_RESOLVER_TLS_INSECURE_SKIP_VERIFY":     "uid_resolver.tls.insecure.skip.verify",
		"UID_RESOLVER_TIMEOUT":                      "uid_resolver.timeout",
		"UID_RESOLVER_MAX_AUTH_RETRY":               "uid_resolver.max.auth.retry",
	}

	// Check for environment variables and map them to nested structure
	for envKey, configKey := range envMappings {
		if value := os.Getenv(envKey); value != "" {
			var parsedValue interface{} = value

			// Split the config key and create nested structure
			parts := strings.Split(configKey, ".")
			if len(parts) == 1 {
				// Top-level key
				envOverrides[configKey] = parsedValue
			} else if len(parts) == 2 {
				// Nested key like "server.port"
				section := parts[0]
				key := parts[1]
				if envOverrides[section] == nil {
					envOverrides[section] = make(map[string]interface{})
				}
				envOverrides[section].(map[string]interface{})[key] = parsedValue
			} else if len(parts) >= 3 {
				// Handle multi-part keys like "logging.max.log.limit"
				section := parts[0]
				key := strings.Join(parts[1:], ".")
				if envOverrides[section] == nil {
					envOverrides[section] = make(map[string]interface{})
				}
				envOverrides[section].(map[string]interface{})[key] = parsedValue
			}
		}
	}

	// Load environment overrides
	if len(envOverrides) > 0 {
		if err := k.Load(confmap.Provider(envOverrides, "."), nil); err != nil {
			return nil, fmt.Errorf("failed to load environment overrides: %w", err)
		}
	}

	// Before decoding, which fails the whole Load on one unparseable value.
	enabledMalformed, malformedDeliveryInsights := dropMalformedDeliveryInsightsValues(k)

	var cfg Config
	if err := k.Unmarshal("", &cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	if malformedDeliveryInsights != nil && (cfg.DeliveryInsights.Enabled || enabledMalformed) {
		cfg.DeliveryInsights.Enabled = false
		cfg.DeliveryInsights.DisabledReason = malformedDeliveryInsights
	}

	// Parse CORS allowed origins from comma-separated env var
	if origins := os.Getenv("CORS_ALLOWED_ORIGINS"); origins != "" {
		for _, o := range strings.Split(origins, ",") {
			o = strings.TrimSpace(o)
			if o != "" {
				cfg.CORS.AllowedOrigins = append(cfg.CORS.AllowedOrigins, o)
			}
		}
	}

	private, err := destination.ParseEntries(splitList(os.Getenv("ALERT_NOTIFICATION_PRIVATE_DESTINATIONS")))
	if err != nil {
		return nil, fmt.Errorf("ALERT_NOTIFICATION_PRIVATE_DESTINATIONS: %w", err)
	}
	cfg.Alerting.NotificationPrivateDestinations = private
	cfg.Alerting.NotificationProtectedHosts = defaultNotificationProtectedHosts
	if hosts, ok := os.LookupEnv("ALERT_NOTIFICATION_PROTECTED_HOSTS"); ok {
		cfg.Alerting.NotificationProtectedHosts = splitList(hosts)
	}

	// Assign subject types from separately loaded auth config
	cfg.Auth.SubjectTypes = authCfg.Auth.SubjectTypes

	// Validate and sort subject types configuration
	if len(cfg.Auth.SubjectTypes) > 0 {
		if err := subject.ValidateConfig(cfg.Auth.SubjectTypes); err != nil {
			return nil, fmt.Errorf("invalid subject type config: %w", err)
		}
		subject.SortByPriority(cfg.Auth.SubjectTypes)
	}

	if err := loadAuditConfig(authConfigPath, &cfg.Audit); err != nil {
		return nil, fmt.Errorf("failed to load audit config: %w", err)
	}

	// Validate configuration
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return &cfg, nil
}

// loadAuditConfig seeds auditCfg with its defaults, then decodes an audit:
// top-level key from path over it — a missing file or key leaves auditCfg at
// its defaults (enabled, publish everything).
//
// Uses koanf rather than the yaml.Unmarshal the auth section uses: koanf's
// mapstructure decode matches the koanf tag literally, where yaml.v3's
// default field matching would mangle actor_types to "actortypes". ErrorUnused
// rejects a typo'd match selector instead of silently matching everything.
func loadAuditConfig(path string, auditCfg *auditconfig.AuditConfig) error {
	*auditCfg = auditconfig.AuditDefaults()

	// Only an absent file falls back to defaults. Any other stat failure — a
	// permission error, an IO fault — is reported: swallowing it would make a
	// real policy file that cannot be read indistinguishable from no file at
	// all, silently dropping the operator's policies and running on defaults.
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("failed to stat audit config file %q: %w", path, err)
	}

	ak := koanf.New(".")
	if err := ak.Load(file.Provider(path), koanfyaml.Parser()); err != nil {
		return fmt.Errorf("failed to read audit config file: %w", err)
	}
	return ak.UnmarshalWithConf("audit", auditCfg, koanf.UnmarshalConf{
		DecoderConfig: &mapstructure.DecoderConfig{
			WeaklyTypedInput: true,
			ErrorUnused:      true,
		},
	})
}

// getDefaults returns the default configuration values
func getDefaults() map[string]interface{} {
	return map[string]interface{}{
		"server": map[string]interface{}{
			"port":             9097,
			"internal.port":    8081,
			"read.timeout":     "30s",
			"write.timeout":    "30s",
			"shutdown.timeout": "10s",
		},
		"auth": map[string]interface{}{
			"enable.auth":   false,
			"jwt.secret":    "default-secret",
			"required.role": "user",
		},
		"authz": map[string]interface{}{
			"service.url":              "http://localhost:8080",
			"timeout":                  "30s",
			"tls.insecure.skip.verify": false,
		},
		"logging": map[string]interface{}{
			"max.log.limit":           10000,
			"default.log.limit":       100,
			"default.build.log.limit": 3000,
			"max.log.lines.per.file":  600000,
		},
		"alerting": map[string]interface{}{
			"rca.service.url":              "http://sre-agent:8080",
			"ai.rca.enabled":               false,
			"observability.namespace":      "openchoreo-observability-plane",
			"alert.store.backend":          "sqlite",
			"alert.store.dsn":              defaultAlertStoreDSN,
			"alert.suppression.window":     "1h",
			"notification.max.attempts":    3,
			"notification.attempt.timeout": "10s",
			"notification.retry.backoff":   "1s",
			"finops.agent.url":             "http://finops-agent:8080",
			"finops.agent.enabled":         false,
		},
		"deliveryinsights": map[string]interface{}{
			"store.backend":                  "",
			"store.dsn":                      "",
			"enabled":                        true,
			"aggregation.interval":           "5m",
			"aggregation.overlap":            "10m",
			"aggregation.attribution.window": "24h",
			"aggregation.incident.lookback":  "720h", // 30 days
		},
		"adapters": map[string]interface{}{
			"logs.adapter.url":        "http://logs-adapter:9098",
			"logs.adapter.timeout":    "30s",
			"tracing.adapter.url":     "http://tracing-adapter:9100",
			"tracing.adapter.timeout": "30s",

			"tracing.rawquery.timeout":            "30s",
			"tracing.rawquery.max.request.bytes":  1024 * 1024,
			"tracing.rawquery.max.response.bytes": 10 * 1024 * 1024,
			"metrics.adapter.url":                 "http://metrics-adapter:9099",
			"metrics.adapter.timeout":             "30s",
			"finops.adapter.url":                  "http://finops-adapter:9101",
			"finops.adapter.timeout":              "30s",

			// Raw trace query limits, per Observer replica; 0 turns a limit off.
			"tracing.rawquery.max.concurrent":      4,
			"tracing.rawquery.requests.per.minute": 10,
			"tracing.rawquery.burst":               5,
		},
		"uid_resolver": map[string]interface{}{
			"openchoreo.api.url":       "http://api.openchoreo.localhost:9099",
			"oauth.token.url":          "http://thunder.openchoreo.localhost:8080/oauth2/token",
			"oauth.client.id":          "openchoreo-observer-resource-reader-client",
			"oauth.client.secret":      "openchoreo-observer-resource-reader-client-secret",
			"tls.insecure.skip.verify": false,
			"timeout":                  "30s",
			"max.auth.retry":           2,
		},
		"loglevel": "info",
	}
}

// defaultNotificationProtectedHosts are the observer's own services, as the Helm chart names them.
var defaultNotificationProtectedHosts = []string{"observer", "observer-internal"}

// splitList splits a comma-separated list, dropping empty items.
func splitList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// NotificationProtectedHostList returns the hosts that notifications never reach: the adapters
// and agents the observer uses, and NotificationProtectedHosts.
func (c *Config) NotificationProtectedHostList() []string {
	var hosts []string
	for _, raw := range []string{
		c.Adapters.LogsAdapterURL,
		c.Adapters.MetricsAdapterURL,
		c.Adapters.TracingAdapterURL,
		c.Adapters.FinOpsAdapterURL,
		c.Alerting.RCAServiceURL,
		c.Alerting.FinOpsAgentURL,
	} {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			hosts = append(hosts, destination.NormalizeHost(u.Hostname()))
		}
	}
	for _, host := range c.Alerting.NotificationProtectedHosts {
		hosts = append(hosts, destination.NormalizeHost(host))
	}
	return hosts
}

// validateAlertNotifications checks the retry, timeout and destination settings of alert
// notifications.
func (c *Config) validateAlertNotifications() error {
	if c.Alerting.NotificationMaxAttempts < 1 {
		return fmt.Errorf("alerting.notification.max.attempts must be at least 1")
	}
	if c.Alerting.NotificationAttemptTimeout <= 0 {
		return fmt.Errorf("alerting.notification.attempt.timeout must be positive")
	}
	if c.Alerting.NotificationRetryBackoff < 0 {
		return fmt.Errorf("alerting.notification.retry.backoff must not be negative")
	}
	protected := c.NotificationProtectedHostList()
	for _, host := range c.Alerting.NotificationPrivateDestinations.Hosts {
		if slices.Contains(protected, host) {
			return fmt.Errorf("ALERT_NOTIFICATION_PRIVATE_DESTINATIONS: %q is a service the observer itself uses, "+
				"which notifications never reach", host)
		}
	}
	return nil
}

// validateDeliveryInsightsStore normalizes the delivery insights store backend and
// DSN. The store defaults to sharing the alert store database so that
// incident↔deployment attribution stays a local SQL join.
// validateAlertStore normalizes the alert store backend and fills in its default
// DSN. Split out of validate to keep that function under the complexity limit.
func (c *Config) validateAlertStore() error {
	c.Alerting.AlertStoreBackend = strings.ToLower(strings.TrimSpace(c.Alerting.AlertStoreBackend))
	switch c.Alerting.AlertStoreBackend {
	case "", storeBackendSQLite:
		c.Alerting.AlertStoreBackend = storeBackendSQLite
		if strings.TrimSpace(c.Alerting.AlertStoreDSN) == "" {
			c.Alerting.AlertStoreDSN = defaultAlertStoreDSN
		}
		// The delivery insights store shares this file by default, so both handles need
		// wait on each other's write lock rather than failing with SQLITE_BUSY.
		c.Alerting.AlertStoreDSN = ensureSQLiteBusyTimeout(c.Alerting.AlertStoreDSN)
	case storeBackendPostgreSQL:
		// The SQLite default still being here means no DSN was configured for PostgreSQL.
		if dsn := strings.TrimSpace(c.Alerting.AlertStoreDSN); dsn == "" || dsn == defaultAlertStoreDSN {
			return fmt.Errorf("alert.store.dsn is required when alert.store.backend=postgresql")
		}
	default:
		return fmt.Errorf("alert.store.backend must be 'sqlite' or 'postgresql'")
	}
	return nil
}

func (c *Config) validateDeliveryInsightsStore() error {
	c.DeliveryInsights.StoreBackend = strings.ToLower(strings.TrimSpace(c.DeliveryInsights.StoreBackend))
	if c.DeliveryInsights.StoreBackend == "" {
		c.DeliveryInsights.StoreBackend = c.Alerting.AlertStoreBackend
	}
	switch c.DeliveryInsights.StoreBackend {
	case storeBackendSQLite, storeBackendPostgreSQL:
	default:
		return fmt.Errorf("deliveryinsights.store.backend must be 'sqlite' or 'postgresql'")
	}
	if strings.TrimSpace(c.DeliveryInsights.StoreDSN) == "" {
		if c.DeliveryInsights.StoreBackend != c.Alerting.AlertStoreBackend {
			return fmt.Errorf(
				"deliveryinsights.store.dsn is required when deliveryinsights.store.backend differs from alert.store.backend")
		}
		c.DeliveryInsights.StoreDSN = c.Alerting.AlertStoreDSN
	}
	if c.DeliveryInsights.StoreBackend == storeBackendSQLite {
		c.DeliveryInsights.StoreDSN = ensureSQLiteBusyTimeout(c.DeliveryInsights.StoreDSN)
	}
	return nil
}

// sqliteBusyTimeoutMs is how long a SQLite writer waits for a competing writer's lock
// before giving up with SQLITE_BUSY. By default the delivery insights store and the alert store
// open separate handles to the same file, and SQLite permits only one writer at a time,
// so without a busy timeout a write from either handle can fail outright.
const sqliteBusyTimeoutMs = 5000

// ensureSQLiteBusyTimeout appends a busy_timeout pragma to a SQLite DSN that lacks one,
// leaving an explicitly configured timeout untouched.
func ensureSQLiteBusyTimeout(dsn string) string {
	if strings.Contains(dsn, "busy_timeout") {
		return dsn
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	return fmt.Sprintf("%s%s_pragma=busy_timeout(%d)", dsn, separator, sqliteBusyTimeoutMs)
}

// deliveryInsightsDurationKeys are the delivery insights settings decoded as
// durations, and deliveryInsightsEnabledKey the one decoded as a bool.
var deliveryInsightsDurationKeys = []string{
	"deliveryinsights.aggregation.interval",
	"deliveryinsights.aggregation.overlap",
	"deliveryinsights.aggregation.attribution.window",
	"deliveryinsights.aggregation.incident.lookback",
}

const deliveryInsightsEnabledKey = "deliveryinsights.enabled"

// dropMalformedDeliveryInsightsValues removes every delivery insights value that
// would not decode, and returns what was wrong with them. Decoding fails Load on
// a single unparseable value -- an interval of "5ss" stopped the Observer, even
// with the feature off -- so they are taken out first and the feature turned off
// in their place, the way an invalid but parseable value is. enabledMalformed
// reports that the switch itself was unparseable, which turns the feature off
// rather than leaving it as nobody set it.
func dropMalformedDeliveryInsightsValues(k *koanf.Koanf) (enabledMalformed bool, err error) {
	for _, key := range deliveryInsightsDurationKeys {
		value, ok := k.Get(key).(string)
		if !ok {
			continue
		}
		if _, parseErr := time.ParseDuration(value); parseErr != nil {
			k.Delete(key)
			err = errors.Join(err, fmt.Errorf("%s: %q is not a duration", key, value))
		}
	}
	if value, ok := k.Get(deliveryInsightsEnabledKey).(string); ok {
		if _, parseErr := strconv.ParseBool(value); parseErr != nil {
			k.Delete(deliveryInsightsEnabledKey)
			err = errors.Join(err, fmt.Errorf("%s: %q is not true or false", deliveryInsightsEnabledKey, value))
			enabledMalformed = true
		}
	}
	return enabledMalformed, err
}

// disableInvalidDeliveryInsights validates the delivery insights section and, when
// it does not validate, turns the feature off instead of failing the Observer.
// Delivery Insights is one optional feature on by default; a typo in one of its
// settings must not take logs, alerts, traces and MCP down with it. The error is
// kept in DisabledReason for startup to log.
func (c *Config) disableInvalidDeliveryInsights() {
	err := c.validateDeliveryInsightsStore()
	if err == nil {
		err = c.validateDeliveryInsights()
	}
	if err != nil && c.DeliveryInsights.Enabled {
		c.DeliveryInsights.Enabled = false
		c.DeliveryInsights.DisabledReason = err
	}
}

// validateDeliveryInsights normalizes and validates the delivery insights section.
func (c *Config) validateDeliveryInsights() error {
	if !c.DeliveryInsights.Enabled {
		return nil
	}
	if c.DeliveryInsights.AggregationInterval <= 0 {
		return fmt.Errorf("deliveryinsights.aggregation.interval must be positive")
	}
	if c.DeliveryInsights.AggregationOverlap < 0 {
		return fmt.Errorf("deliveryinsights.aggregation.overlap must be non-negative")
	}
	if c.DeliveryInsights.AttributionWindow <= 0 {
		return fmt.Errorf("deliveryinsights.aggregation.attribution.window must be positive")
	}
	if c.DeliveryInsights.IncidentLookback <= 0 {
		return fmt.Errorf("deliveryinsights.aggregation.incident.lookback must be positive")
	}
	return nil
}

// validateUIDResolver checks the UID resolver's own settings. Split out of
// validate() to keep that function under the cyclomatic limit; these six checks
// are one cohesive group and read better together than inline.
func (c *Config) validateUIDResolver() error {
	if c.UIDResolver.OpenChoreoAPIURL == "" {
		return fmt.Errorf("uid resolver openchoreo API URL is required")
	}
	if c.UIDResolver.OAuthTokenURL == "" {
		return fmt.Errorf("uid resolver oauth token URL is required")
	}
	if c.UIDResolver.OAuthClientID == "" {
		return fmt.Errorf("uid resolver oauth client ID is required")
	}
	if c.UIDResolver.OAuthClientSecret == "" && c.UIDResolver.OAuthClientAssertionFile == "" {
		return fmt.Errorf("uid resolver oauth client secret or client assertion file is required")
	}
	if c.UIDResolver.Timeout <= 0 {
		return fmt.Errorf("uid resolver timeout must be positive")
	}
	if c.UIDResolver.MaxAuthRetry < 0 {
		return fmt.Errorf("uid resolver max.auth.retry must be non-negative")
	}
	return nil
}

func (c *Config) validateTracingRawQuery() error {
	if c.Adapters.TracingRawQueryTimeout <= 0 {
		return fmt.Errorf("tracing raw query timeout must be positive")
	}
	if c.Adapters.TracingRawQueryMaxRequestBytes <= 0 {
		return fmt.Errorf("tracing raw query max request bytes must be positive")
	}
	if c.Adapters.TracingRawQueryMaxResponseBytes <= 0 {
		return fmt.Errorf("tracing raw query max response bytes must be positive")
	}
	if c.Adapters.TracingRawQueryMaxConcurrent < 0 {
		return fmt.Errorf("tracing raw query max concurrent must not be negative")
	}
	if c.Adapters.TracingRawQueryRequestsPerMinute < 0 {
		return fmt.Errorf("tracing raw query requests per minute must not be negative")
	}
	if c.Adapters.TracingRawQueryBurst < 0 {
		return fmt.Errorf("tracing raw query burst must not be negative")
	}
	if c.Adapters.TracingRawQueryRequestsPerMinute > 0 && c.Adapters.TracingRawQueryBurst < 1 {
		return fmt.Errorf("tracing raw query burst must be at least 1 when requests per minute is set")
	}
	return nil
}

func (c *Config) validate() error {
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("invalid server port: %d", c.Server.Port)
	}

	if c.Server.InternalPort <= 0 || c.Server.InternalPort > 65535 {
		return fmt.Errorf("invalid server internal port: %d", c.Server.InternalPort)
	}

	if c.Server.InternalPort == c.Server.Port {
		return fmt.Errorf("server internal port must differ from server port: %d", c.Server.Port)
	}

	if c.Logging.MaxLogLimit <= 0 {
		return fmt.Errorf("max log limit must be positive")
	}

	if c.Authz.ServiceURL == "" {
		return fmt.Errorf("authz service URL is required")
	}
	if c.Authz.Timeout <= 0 {
		return fmt.Errorf("authz timeout must be positive")
	}

	if err := c.validateUIDResolver(); err != nil {
		return err
	}

	if err := c.validateAlertStore(); err != nil {
		return err
	}
	if err := c.validateAlertNotifications(); err != nil {
		return err
	}
	c.disableInvalidDeliveryInsights()

	if err := c.validateTracingRawQuery(); err != nil {
		return err
	}

	// Validate and normalize MetricsAdapter configuration
	if c.Adapters.MetricsAdapterURL == "" {
		return fmt.Errorf("metrics adapter URL is required")
	}
	// Strip trailing slash to prevent double slashes in client paths
	c.Adapters.MetricsAdapterURL = strings.TrimRight(c.Adapters.MetricsAdapterURL, "/")

	if c.Adapters.MetricsAdapterTimeout <= 0 {
		return fmt.Errorf("metrics adapter timeout must be positive")
	}

	// Validate and normalize FinOpsAdapter configuration
	// Strip surrounding whitespace and trailing slashes first, then reject empty,
	// so whitespace-only or slash-only URLs cannot pass validation.
	c.Adapters.FinOpsAdapterURL = strings.TrimRight(strings.TrimSpace(c.Adapters.FinOpsAdapterURL), "/")
	if c.Adapters.FinOpsAdapterURL == "" {
		return fmt.Errorf("FinOps adapter URL is required")
	}
	parsedFinOpsURL, err := url.Parse(c.Adapters.FinOpsAdapterURL)
	if err != nil {
		return fmt.Errorf("FinOps adapter URL is invalid: %w", err)
	}
	if !parsedFinOpsURL.IsAbs() || parsedFinOpsURL.Host == "" ||
		(parsedFinOpsURL.Scheme != "http" && parsedFinOpsURL.Scheme != "https") {
		return fmt.Errorf("FinOps adapter URL must be an absolute http(s) URL with a host")
	}

	if c.Adapters.FinOpsAdapterTimeout <= 0 {
		return fmt.Errorf("FinOps adapter timeout must be positive")
	}

	vocab := auditconfig.NewVocabulary(observeraudit.GetOperations())
	if errs := c.Audit.Validate(coreconfig.NewPath("audit"), vocab, c.Auth.KnownActorTypes()); len(errs) > 0 {
		return errs
	}

	return nil
}

// KnownActorTypes returns every actor.Type value audit.ExtractActor can
// produce for observer: "anonymous", "user" (ExtractActor's fallback when no
// Type is configured), and each distinct Type across configured subject
// types. Validates audit.policies[].match.actor_types against this same set,
// so a typo there doesn't silently produce a selector that never matches.
func (c *AuthConfig) KnownActorTypes() []string {
	types := []string{"anonymous", "user"}
	seen := map[string]bool{"anonymous": true, "user": true}
	var extra []string
	for _, st := range c.SubjectTypes {
		if st.Type != "" && !seen[st.Type] {
			seen[st.Type] = true
			extra = append(extra, st.Type)
		}
	}
	sort.Strings(extra)
	return append(types, extra...)
}

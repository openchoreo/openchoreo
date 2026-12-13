// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_WithDefaults(t *testing.T) {
	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, 9097, cfg.Server.Port)
	assert.Equal(t, 30*time.Second, cfg.Server.ReadTimeout)
	assert.Equal(t, "info", cfg.LogLevel)
	assert.False(t, cfg.Auth.EnableAuth)
	assert.Equal(t, 10000, cfg.Logging.MaxLogLimit)
	assert.Equal(t, "http://logs-adapter:9098", cfg.Adapters.LogsAdapterURL)
	assert.Equal(t, "http://tracing-adapter:9100", cfg.Adapters.TracingAdapterURL)
	assert.Equal(t, "http://metrics-adapter:9099", cfg.Adapters.MetricsAdapterURL)
	assert.Equal(t, "http://finops-adapter:9101", cfg.Adapters.FinOpsAdapterURL)
	assert.Equal(t, 30*time.Second, cfg.Adapters.FinOpsAdapterTimeout)
}

func TestLoad_AlertNotificationDefaults(t *testing.T) {
	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, 3, cfg.Alerting.NotificationMaxAttempts)
	assert.Equal(t, 10*time.Second, cfg.Alerting.NotificationAttemptTimeout)
	assert.Equal(t, time.Second, cfg.Alerting.NotificationRetryBackoff)
}

func TestLoad_AlertNotificationEnvOverride(t *testing.T) {
	t.Setenv("ALERT_NOTIFICATION_MAX_ATTEMPTS", "5")
	t.Setenv("ALERT_NOTIFICATION_ATTEMPT_TIMEOUT", "4s")
	t.Setenv("ALERT_NOTIFICATION_RETRY_BACKOFF", "500ms")

	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, 5, cfg.Alerting.NotificationMaxAttempts)
	assert.Equal(t, 4*time.Second, cfg.Alerting.NotificationAttemptTimeout)
	assert.Equal(t, 500*time.Millisecond, cfg.Alerting.NotificationRetryBackoff)
}

func TestLoad_AlertNotificationDestinations(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		cfg, err := Load()
		require.NoError(t, err)
		assert.True(t, cfg.Alerting.NotificationPrivateDestinations.IsEmpty())
		assert.Equal(t, []string{
			"logs-adapter", "metrics-adapter", "tracing-adapter", "finops-adapter", "sre-agent", "finops-agent",
			"observer", "observer-internal",
		}, cfg.NotificationProtectedHostList())
	})

	t.Run("listed private destinations", func(t *testing.T) {
		t.Setenv("ALERT_NOTIFICATION_PRIVATE_DESTINATIONS", " 10.43.0.0/16, 10.0.12.5 ,,Relay.Corp.Internal")
		t.Setenv("ALERT_NOTIFICATION_PROTECTED_HOSTS", "observer-internal")
		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, []netip.Prefix{
			netip.MustParsePrefix("10.43.0.0/16"),
			netip.MustParsePrefix("10.0.12.5/32"),
		}, cfg.Alerting.NotificationPrivateDestinations.Prefixes)
		assert.Equal(t, []string{"relay.corp.internal"}, cfg.Alerting.NotificationPrivateDestinations.Hosts)
		assert.Equal(t, []string{"observer-internal"}, cfg.Alerting.NotificationProtectedHosts)
	})

	t.Run("invalid entry", func(t *testing.T) {
		t.Setenv("ALERT_NOTIFICATION_PRIVATE_DESTINATIONS", "10.43.0.0/16,169.254.169.254")
		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"169.254.169.254"`)
	})

	t.Run("a listed host the observer itself uses", func(t *testing.T) {
		t.Setenv("ALERT_NOTIFICATION_PRIVATE_DESTINATIONS", "logs-adapter")
		_, err := Load()
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"logs-adapter"`)
	})
}

func TestLoad_FinOpsAdapterEnvOverride(t *testing.T) {
	t.Setenv("FINOPS_ADAPTER_URL", "http://custom-finops:1234")
	t.Setenv("FINOPS_ADAPTER_TIMEOUT", "45s")

	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, "http://custom-finops:1234", cfg.Adapters.FinOpsAdapterURL)
	assert.Equal(t, 45*time.Second, cfg.Adapters.FinOpsAdapterTimeout)
}

func TestLoad_TracingRawQueryDefaults(t *testing.T) {
	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, 30*time.Second, cfg.Adapters.TracingRawQueryTimeout)
	assert.Equal(t, int64(1<<20), cfg.Adapters.TracingRawQueryMaxRequestBytes)
	assert.Equal(t, int64(10<<20), cfg.Adapters.TracingRawQueryMaxResponseBytes)
	assert.Equal(t, 4, cfg.Adapters.TracingRawQueryMaxConcurrent)
	assert.Equal(t, 10, cfg.Adapters.TracingRawQueryRequestsPerMinute)
	assert.Equal(t, 5, cfg.Adapters.TracingRawQueryBurst)
}

func TestLoad_TracingRawQueryEnvOverride(t *testing.T) {
	t.Setenv("TRACING_RAW_QUERY_TIMEOUT", "20s")
	t.Setenv("TRACING_RAW_QUERY_MAX_REQUEST_BYTES", "4096")
	t.Setenv("TRACING_RAW_QUERY_MAX_RESPONSE_BYTES", "1048576")
	t.Setenv("TRACING_RAW_QUERY_MAX_CONCURRENT", "0")
	t.Setenv("TRACING_RAW_QUERY_REQUESTS_PER_MINUTE", "30")
	t.Setenv("TRACING_RAW_QUERY_BURST", "10")

	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, 20*time.Second, cfg.Adapters.TracingRawQueryTimeout)
	assert.Equal(t, int64(4096), cfg.Adapters.TracingRawQueryMaxRequestBytes)
	assert.Equal(t, int64(1<<20), cfg.Adapters.TracingRawQueryMaxResponseBytes)
	assert.Equal(t, 0, cfg.Adapters.TracingRawQueryMaxConcurrent)
	assert.Equal(t, 30, cfg.Adapters.TracingRawQueryRequestsPerMinute)
	assert.Equal(t, 10, cfg.Adapters.TracingRawQueryBurst)
}

func TestLoad_WithEnvironmentVariables(t *testing.T) {
	t.Setenv("SERVER_PORT", "8080")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("AUTH_ENABLE_AUTH", "true")
	t.Setenv("LOGGING_MAX_LOG_LIMIT", "5000")

	cfg, err := Load()
	require.NoError(t, err, "Failed to load config")

	assert.Equal(t, 8080, cfg.Server.Port)
	assert.Equal(t, "debug", cfg.LogLevel)
	assert.True(t, cfg.Auth.EnableAuth)
	assert.Equal(t, 5000, cfg.Logging.MaxLogLimit)
}

func TestLoad_CORSAllowedOrigins(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		expected []string
	}{
		{
			name:     "simple comma-separated origins",
			envValue: "http://localhost:3000,http://example.com",
			expected: []string{"http://localhost:3000", "http://example.com"},
		},
		{
			name:     "whitespace is trimmed",
			envValue: " http://a.com , http://b.com ",
			expected: []string{"http://a.com", "http://b.com"},
		},
		{
			name:     "trailing comma produces no empty items",
			envValue: "http://a.com,http://b.com,",
			expected: []string{"http://a.com", "http://b.com"},
		},
		{
			name:     "multiple trailing commas",
			envValue: "http://a.com,,http://b.com,,",
			expected: []string{"http://a.com", "http://b.com"},
		},
		{
			name:     "whitespace-only entries are filtered",
			envValue: "http://a.com, , ,http://b.com",
			expected: []string{"http://a.com", "http://b.com"},
		},
		{
			name:     "single origin",
			envValue: "http://localhost:3000",
			expected: []string{"http://localhost:3000"},
		},
		{
			name:     "unset env var leaves empty slice",
			envValue: "",
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.envValue != "" {
				t.Setenv("CORS_ALLOWED_ORIGINS", tt.envValue)
			} else {
				os.Unsetenv("CORS_ALLOWED_ORIGINS")
			}

			cfg, err := Load()
			require.NoError(t, err, "Failed to load config")

			require.Len(t, cfg.CORS.AllowedOrigins, len(tt.expected))
			for i, want := range tt.expected {
				assert.Equal(t, want, cfg.CORS.AllowedOrigins[i], "Origin[%d]", i)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	baseValidConfig := func() Config {
		return Config{
			Server: ServerConfig{
				Port:         8080,
				InternalPort: 8081,
			},
			Logging: LoggingConfig{
				MaxLogLimit: 1000,
			},
			Authz: AuthzConfig{
				ServiceURL: "http://localhost:8081",
				Timeout:    30 * time.Second,
			},
			Alerting: AlertingConfig{
				NotificationMaxAttempts:    3,
				NotificationAttemptTimeout: 10 * time.Second,
				NotificationRetryBackoff:   time.Second,
			},
			UIDResolver: UIDResolverConfig{
				OpenChoreoAPIURL:  "http://localhost:9099",
				OAuthTokenURL:     "http://localhost:8080/oauth2/token",
				OAuthClientID:     "test-client",
				OAuthClientSecret: "test-secret",
				Timeout:           30 * time.Second,
			},
			Adapters: AdaptersConfig{
				MetricsAdapterURL:                "http://localhost:9090",
				MetricsAdapterTimeout:            30 * time.Second,
				FinOpsAdapterURL:                 "http://localhost:9101",
				FinOpsAdapterTimeout:             30 * time.Second,
				TracingRawQueryTimeout:           30 * time.Second,
				TracingRawQueryMaxRequestBytes:   1 << 20,
				TracingRawQueryMaxResponseBytes:  10 << 20,
				TracingRawQueryMaxConcurrent:     4,
				TracingRawQueryRequestsPerMinute: 10,
				TracingRawQueryBurst:             5,
			},
		}
	}

	tests := []struct {
		name      string
		mutate    func(c *Config)
		expectErr bool
	}{
		{
			name:      "valid config",
			mutate:    func(c *Config) {},
			expectErr: false,
		},
		{
			name:      "notification max attempts must be at least 1",
			mutate:    func(c *Config) { c.Alerting.NotificationMaxAttempts = 0 },
			expectErr: true,
		},
		{
			name:      "notification attempt timeout must be positive",
			mutate:    func(c *Config) { c.Alerting.NotificationAttemptTimeout = 0 },
			expectErr: true,
		},
		{
			name:      "notification retry backoff must not be negative",
			mutate:    func(c *Config) { c.Alerting.NotificationRetryBackoff = -time.Second },
			expectErr: true,
		},
		{
			name:      "notification retry backoff may be zero",
			mutate:    func(c *Config) { c.Alerting.NotificationRetryBackoff = 0 },
			expectErr: false,
		},
		{
			name:      "raw trace query timeout must be positive",
			mutate:    func(c *Config) { c.Adapters.TracingRawQueryTimeout = 0 },
			expectErr: true,
		},
		{
			name:      "raw trace query max request bytes must be positive",
			mutate:    func(c *Config) { c.Adapters.TracingRawQueryMaxRequestBytes = 0 },
			expectErr: true,
		},
		{
			name:      "raw trace query max response bytes must be positive",
			mutate:    func(c *Config) { c.Adapters.TracingRawQueryMaxResponseBytes = 0 },
			expectErr: true,
		},
		{
			name: "raw trace query limits may be turned off",
			mutate: func(c *Config) {
				c.Adapters.TracingRawQueryMaxConcurrent = 0
				c.Adapters.TracingRawQueryRequestsPerMinute = 0
				c.Adapters.TracingRawQueryBurst = 0
			},
			expectErr: false,
		},
		{
			name:      "raw trace query max concurrent must not be negative",
			mutate:    func(c *Config) { c.Adapters.TracingRawQueryMaxConcurrent = -1 },
			expectErr: true,
		},
		{
			name:      "raw trace query requests per minute must not be negative",
			mutate:    func(c *Config) { c.Adapters.TracingRawQueryRequestsPerMinute = -1 },
			expectErr: true,
		},
		{
			name:      "raw trace query burst must not be negative",
			mutate:    func(c *Config) { c.Adapters.TracingRawQueryBurst = -1 },
			expectErr: true,
		},
		{
			name: "raw trace query burst must be at least 1 with a rate",
			mutate: func(c *Config) {
				c.Adapters.TracingRawQueryRequestsPerMinute = 10
				c.Adapters.TracingRawQueryBurst = 0
			},
			expectErr: true,
		},
		{
			name:      "invalid port - too low",
			mutate:    func(c *Config) { c.Server.Port = 0 },
			expectErr: true,
		},
		{
			name:      "invalid port - too high",
			mutate:    func(c *Config) { c.Server.Port = 99999 },
			expectErr: true,
		},
		{
			name:      "invalid max log limit",
			mutate:    func(c *Config) { c.Logging.MaxLogLimit = 0 },
			expectErr: true,
		},
		{
			name:      "missing authz service URL",
			mutate:    func(c *Config) { c.Authz.ServiceURL = "" },
			expectErr: true,
		},
		{
			name:      "invalid authz timeout",
			mutate:    func(c *Config) { c.Authz.Timeout = 0 },
			expectErr: true,
		},
		{
			name:      "missing both client secret and client assertion file",
			mutate:    func(c *Config) { c.UIDResolver.OAuthClientSecret = "" },
			expectErr: true,
		},
		{
			name: "client assertion file replaces client secret",
			mutate: func(c *Config) {
				c.UIDResolver.OAuthClientSecret = ""
				c.UIDResolver.OAuthClientAssertionFile = "${AZURE_FEDERATED_TOKEN_FILE}"
			},
			expectErr: false,
		},
		{
			name:      "missing metrics adapter URL",
			mutate:    func(c *Config) { c.Adapters.MetricsAdapterURL = "" },
			expectErr: true,
		},
		{
			name:      "invalid metrics adapter timeout",
			mutate:    func(c *Config) { c.Adapters.MetricsAdapterTimeout = 0 },
			expectErr: true,
		},
		{
			name:      "missing finops adapter URL",
			mutate:    func(c *Config) { c.Adapters.FinOpsAdapterURL = "" },
			expectErr: true,
		},
		{
			name:      "invalid finops adapter timeout",
			mutate:    func(c *Config) { c.Adapters.FinOpsAdapterTimeout = 0 },
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := baseValidConfig()
			tt.mutate(&cfg)
			err := cfg.validate()
			if tt.expectErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestDeliveryInsightsDefaultsTurnTheFeatureOn pins that a chart or install which does
// not mention Delivery Insights gets it enabled, and that the flag still turns it off.
func TestDeliveryInsightsDefaultsTurnTheFeatureOn(t *testing.T) {
	// Load() reads the process environment, and anyone working on this feature is
	// likely to have DELIVERY_INSIGHTS_* set in their shell -- which would make this assert
	// their environment rather than the defaults. Load() skips empty values, so
	// setting each to "" neutralizes it; t.Setenv restores the originals.
	for _, key := range []string{
		"DELIVERY_INSIGHTS_STORE_BACKEND",
		"DELIVERY_INSIGHTS_STORE_DSN",
		"FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED",
		"DELIVERY_INSIGHTS_AGGREGATION_INTERVAL",
		"DELIVERY_INSIGHTS_AGGREGATION_OVERLAP",
		"DELIVERY_INSIGHTS_ATTRIBUTION_WINDOW",
		"DELIVERY_INSIGHTS_INCIDENT_LOOKBACK",
	} {
		t.Setenv(key, "")
	}

	cfg, err := Load()
	require.NoError(t, err)

	assert.True(t, cfg.DeliveryInsights.Enabled,
		"Delivery Insights must default on")

	t.Setenv("FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED", "false")
	cfg, err = Load()
	require.NoError(t, err)
	assert.False(t, cfg.DeliveryInsights.Enabled,
		"FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED=false must still turn it off")
}

func TestLoad_AlertStoreDSN(t *testing.T) {
	// Keep the shell's store settings out of Load(); it skips empty values.
	for _, key := range []string{
		"ALERT_STORE_BACKEND",
		"ALERT_STORE_DSN",
		"DELIVERY_INSIGHTS_STORE_BACKEND",
		"DELIVERY_INSIGHTS_STORE_DSN",
	} {
		t.Setenv(key, "")
	}

	t.Run("postgresql without a DSN is rejected", func(t *testing.T) {
		t.Setenv("ALERT_STORE_BACKEND", "postgresql")
		_, err := Load()
		require.Error(t, err, "a missing DSN must fail config validation, not the first connection attempt")
		assert.Contains(t, err.Error(), "alert.store.dsn is required when alert.store.backend=postgresql")
	})

	t.Run("sqlite without a DSN gets the default file, shared with delivery insights", func(t *testing.T) {
		cfg, err := Load()
		require.NoError(t, err)
		const want = "file:/data/alerts.db?_journal=WAL&_pragma=busy_timeout(5000)"
		assert.Equal(t, "sqlite", cfg.Alerting.AlertStoreBackend)
		assert.Equal(t, want, cfg.Alerting.AlertStoreDSN)
		assert.Equal(t, "sqlite", cfg.DeliveryInsights.StoreBackend)
		assert.Equal(t, want, cfg.DeliveryInsights.StoreDSN)
	})

	t.Run("a postgresql DSN is shared with delivery insights", func(t *testing.T) {
		t.Setenv("ALERT_STORE_BACKEND", "postgresql")
		t.Setenv("ALERT_STORE_DSN", "postgres://alerts")
		cfg, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "postgres://alerts", cfg.Alerting.AlertStoreDSN)
		assert.Equal(t, "postgresql", cfg.DeliveryInsights.StoreBackend)
		assert.Equal(t, "postgres://alerts", cfg.DeliveryInsights.StoreDSN)
	})
}

func TestValidateDeliveryInsightsStore(t *testing.T) {
	// newConfig returns a config whose only interesting fields are the store ones,
	// with aggregation off so validation stops after the store checks.
	newConfig := func(alertBackend, alertDSN, deliveryInsightsBackend, deliveryInsightsDSN string) *Config {
		c := &Config{}
		c.Alerting.AlertStoreBackend = alertBackend
		c.Alerting.AlertStoreDSN = alertDSN
		c.DeliveryInsights.StoreBackend = deliveryInsightsBackend
		c.DeliveryInsights.StoreDSN = deliveryInsightsDSN
		return c
	}

	t.Run("backend and DSN are inherited from the alert store when unset", func(t *testing.T) {
		c := newConfig("postgresql", "postgres://alerts", "", "")
		require.NoError(t, c.validateDeliveryInsightsStore())
		assert.Equal(t, "postgresql", c.DeliveryInsights.StoreBackend)
		assert.Equal(t, "postgres://alerts", c.DeliveryInsights.StoreDSN,
			"sharing the alert store is the default, so its DSN carries over")
	})

	t.Run("a differing backend with no DSN is rejected", func(t *testing.T) {
		c := newConfig("sqlite", "file:/data/alerts.db", "postgresql", "")
		err := c.validateDeliveryInsightsStore()
		require.Error(t, err, "inheriting a SQLite DSN into a PostgreSQL store would be nonsense")
		assert.Contains(t, err.Error(), "deliveryinsights.store.dsn is required")
	})

	t.Run("an unknown backend is rejected", func(t *testing.T) {
		c := newConfig("sqlite", "file:/data/alerts.db", "mysql", "mysql://x")
		err := c.validateDeliveryInsightsStore()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "must be 'sqlite' or 'postgresql'")
	})

	t.Run("backend is normalised", func(t *testing.T) {
		c := newConfig("sqlite", "file:/data/alerts.db", "  SQLite  ", "file:/data/x.db")
		require.NoError(t, c.validateDeliveryInsightsStore())
		assert.Equal(t, "sqlite", c.DeliveryInsights.StoreBackend)
	})

	t.Run("a SQLite DSN gains a busy timeout", func(t *testing.T) {
		c := newConfig("sqlite", "file:/data/alerts.db", "sqlite", "file:/data/insights.db")
		require.NoError(t, c.validateDeliveryInsightsStore())
		assert.Contains(t, c.DeliveryInsights.StoreDSN, "busy_timeout",
			"both stores may share one file, so a writer must wait rather than fail with SQLITE_BUSY")
	})

	t.Run("an existing busy timeout is preserved", func(t *testing.T) {
		dsn := "file:/data/insights.db?_pragma=busy_timeout(120000)"
		c := newConfig("sqlite", "file:/data/alerts.db", "sqlite", dsn)
		require.NoError(t, c.validateDeliveryInsightsStore())
		assert.Equal(t, dsn, c.DeliveryInsights.StoreDSN, "an operator's own timeout must not be overridden")
	})

	t.Run("a PostgreSQL DSN is left alone", func(t *testing.T) {
		c := newConfig("postgresql", "postgres://alerts", "postgresql", "postgres://insights")
		require.NoError(t, c.validateDeliveryInsightsStore())
		assert.Equal(t, "postgres://insights", c.DeliveryInsights.StoreDSN)
	})
}

func TestEnsureSQLiteBusyTimeout(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
		want string
	}{
		{"appends with ? when the DSN has no query", "file:/data/x.db",
			"file:/data/x.db?_pragma=busy_timeout(5000)"},
		{"appends with & when the DSN already has a query", "file:/data/x.db?_journal=WAL",
			"file:/data/x.db?_journal=WAL&_pragma=busy_timeout(5000)"},
		{"leaves an existing timeout untouched", "file:/data/x.db?_pragma=busy_timeout(1)",
			"file:/data/x.db?_pragma=busy_timeout(1)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ensureSQLiteBusyTimeout(tt.dsn))
		})
	}
}

func TestValidateDeliveryInsightsAggregation(t *testing.T) {
	newConfig := func(interval, overlap time.Duration) *Config {
		c := &Config{}
		c.Alerting.AlertStoreBackend = "sqlite"
		c.Alerting.AlertStoreDSN = "file:/data/alerts.db"
		c.DeliveryInsights.Enabled = true
		c.DeliveryInsights.AggregationInterval = interval
		c.DeliveryInsights.AggregationOverlap = overlap
		// Valid values for the bounds this case is not exercising, so a failure
		// names the field under test rather than the first unset one.
		c.DeliveryInsights.AttributionWindow = 24 * time.Hour
		c.DeliveryInsights.IncidentLookback = 30 * 24 * time.Hour
		return c
	}

	t.Run("aggregation bounds are not checked while it is disabled", func(t *testing.T) {
		c := newConfig(0, -time.Second)
		c.DeliveryInsights.Enabled = false
		require.NoError(t, c.validateDeliveryInsights(),
			"an install that never enables aggregation must not have to supply its timings")
	})

	t.Run("a non-positive interval is rejected", func(t *testing.T) {
		err := newConfig(0, time.Minute).validateDeliveryInsights()
		require.Error(t, err, "a zero tick would spin or never fire")
		assert.Contains(t, err.Error(), "deliveryinsights.aggregation.interval must be positive")
	})

	t.Run("a negative overlap is rejected", func(t *testing.T) {
		err := newConfig(5*time.Minute, -time.Second).validateDeliveryInsights()
		require.Error(t, err, "a negative overlap would move the window backwards")
		assert.Contains(t, err.Error(), "deliveryinsights.aggregation.overlap must be non-negative")
	})

	t.Run("a zero overlap is allowed", func(t *testing.T) {
		require.NoError(t, newConfig(5*time.Minute, 0).validateDeliveryInsights())
	})

	t.Run("a non-positive attribution window is rejected", func(t *testing.T) {
		c := newConfig(5*time.Minute, time.Minute)
		c.DeliveryInsights.AttributionWindow = 0
		err := c.validateDeliveryInsights()
		require.Error(t, err, "a zero window would attribute no incident to any deployment")
		assert.Contains(t, err.Error(), "deliveryinsights.aggregation.attribution.window must be positive")
	})

	t.Run("a non-positive incident lookback is rejected", func(t *testing.T) {
		c := newConfig(5*time.Minute, time.Minute)
		c.DeliveryInsights.IncidentLookback = 0
		err := c.validateDeliveryInsights()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "deliveryinsights.aggregation.incident.lookback must be positive")
	})
}

// TestInvalidDeliveryInsightsSettingsDisableOnlyThatFeature pins that a Delivery
// Insights setting that does not validate turns the feature off rather than
// failing Load, which would stop the whole Observer.
func TestInvalidDeliveryInsightsSettingsDisableOnlyThatFeature(t *testing.T) {
	for _, tc := range []struct {
		name, key, value, wantReason string
	}{
		{"zero interval", "DELIVERY_INSIGHTS_AGGREGATION_INTERVAL", "0s",
			"deliveryinsights.aggregation.interval must be positive"},
		{"unknown store backend", "DELIVERY_INSIGHTS_STORE_BACKEND", "mysql",
			"deliveryinsights.store.backend must be 'sqlite' or 'postgresql'"},
		{"separate backend without a DSN", "DELIVERY_INSIGHTS_STORE_BACKEND", "postgresql",
			"deliveryinsights.store.dsn is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []string{
				"DELIVERY_INSIGHTS_STORE_BACKEND", "DELIVERY_INSIGHTS_STORE_DSN",
				"FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED", "DELIVERY_INSIGHTS_AGGREGATION_INTERVAL",
				"DELIVERY_INSIGHTS_AGGREGATION_OVERLAP", "DELIVERY_INSIGHTS_ATTRIBUTION_WINDOW",
				"DELIVERY_INSIGHTS_INCIDENT_LOOKBACK",
			} {
				t.Setenv(key, "")
			}
			t.Setenv(tc.key, tc.value)

			cfg, err := Load()
			require.NoError(t, err, "an invalid Delivery Insights setting must not fail the Observer")
			assert.False(t, cfg.DeliveryInsights.Enabled)
			require.Error(t, cfg.DeliveryInsights.DisabledReason)
			assert.Contains(t, cfg.DeliveryInsights.DisabledReason.Error(), tc.wantReason)

			// Turned off on purpose, the same setting is not reported: nothing was disabled.
			t.Setenv("FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED", "false")
			cfg, err = Load()
			require.NoError(t, err)
			assert.NoError(t, cfg.DeliveryInsights.DisabledReason)
		})
	}
}

// TestMalformedDeliveryInsightsValuesDisableOnlyThatFeature covers values that do
// not even decode. Decoding fails Load on one of them, so an interval of "5ss"
// stopped the Observer -- with the feature off as well as on.
func TestMalformedDeliveryInsightsValuesDisableOnlyThatFeature(t *testing.T) {
	clearEnv := func(t *testing.T) {
		for _, key := range []string{
			"DELIVERY_INSIGHTS_STORE_BACKEND", "DELIVERY_INSIGHTS_STORE_DSN",
			"FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED", "DELIVERY_INSIGHTS_AGGREGATION_INTERVAL",
			"DELIVERY_INSIGHTS_AGGREGATION_OVERLAP", "DELIVERY_INSIGHTS_ATTRIBUTION_WINDOW",
			"DELIVERY_INSIGHTS_INCIDENT_LOOKBACK",
		} {
			t.Setenv(key, "")
		}
	}

	t.Run("a malformed duration with the feature on", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("DELIVERY_INSIGHTS_AGGREGATION_INTERVAL", "5ss")
		t.Setenv("DELIVERY_INSIGHTS_ATTRIBUTION_WINDOW", "a day")

		cfg, err := Load()
		require.NoError(t, err, "a malformed Delivery Insights value must not fail the Observer")
		assert.False(t, cfg.DeliveryInsights.Enabled)
		require.Error(t, cfg.DeliveryInsights.DisabledReason)
		reason := cfg.DeliveryInsights.DisabledReason.Error()
		assert.Contains(t, reason, `deliveryinsights.aggregation.interval: "5ss" is not a duration`)
		assert.Contains(t, reason, `deliveryinsights.aggregation.attribution.window: "a day" is not a duration`)
		assert.Positive(t, cfg.Server.Port, "the rest of the config still decodes")
	})

	t.Run("a malformed duration with the feature off", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED", "false")
		t.Setenv("DELIVERY_INSIGHTS_AGGREGATION_INTERVAL", "5ss")

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.DeliveryInsights.Enabled)
		assert.NoError(t, cfg.DeliveryInsights.DisabledReason, "nothing was disabled; it was off already")
	})

	t.Run("a malformed switch", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("FEATURE_PREVIEW_DELIVERY_INSIGHTS_ENABLED", "yes-please")

		cfg, err := Load()
		require.NoError(t, err)
		assert.False(t, cfg.DeliveryInsights.Enabled, "an unreadable switch turns the feature off")
		require.Error(t, cfg.DeliveryInsights.DisabledReason)
		assert.Contains(t, cfg.DeliveryInsights.DisabledReason.Error(), `"yes-please" is not true or false`)
	})
}

// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"

	"github.com/spf13/pflag"

	"github.com/openriti-platform/openriti/internal/auditconfig"
	coreconfig "github.com/openriti-platform/openriti/internal/config"
	apiaudit "github.com/openriti-platform/openriti/internal/openriti-api/audit"
)

// Config is the top-level configuration for openriti-api.
type Config struct {
	// Server defines HTTP server settings.
	Server ServerConfig `koanf:"server"`
	// Security defines authentication and authorization settings.
	Security SecurityConfig `koanf:"security"`
	// Identity defines identity provider settings.
	Identity IdentityConfig `koanf:"identity"`
	// MCP defines Model Context Protocol server settings.
	MCP MCPConfig `koanf:"mcp"`
	// SecretManagement toggles the Secret management API endpoints.
	SecretManagement SecretManagementConfig `koanf:"secret_management"`
	// Logging defines logging settings.
	Logging LoggingConfig `koanf:"logging"`
	// ClusterGateway defines cluster gateway connection settings.
	ClusterGateway ClusterGatewayConfig `koanf:"cluster_gateway"`
	// Audit defines audit logging settings.
	Audit AuditConfig `koanf:"audit"`
	// RemoteConnect defines the `occ remote` resolve endpoint settings.
	RemoteConnect RemoteConnectConfig `koanf:"remote_connect"`

	// ResourceTree defines how the release resource tree walks from a root
	// workload resource down to its children.
	ResourceTree ResourceTreeConfig `koanf:"resource_tree"`
}

// Defaults returns the default configuration.
func Defaults() Config {
	return Config{
		Server:           ServerDefaults(),
		Security:         SecurityDefaults(),
		Identity:         IdentityDefaults(),
		MCP:              MCPDefaults(),
		SecretManagement: SecretManagementDefaults(),
		Logging:          LoggingDefaults(),
		ClusterGateway:   ClusterGatewayDefaults(),
		Audit:            AuditDefaults(),
		RemoteConnect:    RemoteConnectDefaults(),
		ResourceTree:     ResourceTreeDefaults(),
	}
}

// flagMappings maps CLI flag names to config paths.
var flagMappings = map[string]string{
	"server-bind-address": "server.bind_address",
	"server-port":         "server.port",
	"log-level":           "logging.level",
}

// NewLoader creates a configuration loader with all sources loaded.
// Loading priority (highest to lowest):
//  1. CLI flags (only if explicitly set)
//  2. Environment variables (OPENRITI_API__SERVER__PORT -> server.port)
//  3. Config file (YAML)
//  4. Struct defaults
//
// If configPath is empty, no config file is loaded.
// If flags is nil, no flag overrides are applied.
func NewLoader(configPath string, flags *pflag.FlagSet) (*coreconfig.Loader, error) {
	loader := coreconfig.NewLoader("OPENRITI_API")

	if err := loader.LoadWithDefaults(Defaults(), configPath); err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	if flags != nil {
		if err := loader.LoadFlags(flags, flagMappings); err != nil {
			return nil, fmt.Errorf("failed to load flags: %w", err)
		}
	}

	// A typo under audit.policies[].match (e.g. actor_typos) would otherwise
	// be silently dropped by the lenient decode, leaving the selector empty
	// and matching everything instead of nothing. This is the one config
	// section where a typo changes behavior instead of just leaving a field
	// unset, so it alone gets a strict, unknown-key-rejecting decode.
	if err := loader.UnmarshalStrict("audit", new(AuditConfig)); err != nil {
		return nil, fmt.Errorf("invalid audit config: %w", err)
	}

	return loader, nil
}

// ValidateWithRaw reports every configuration defect in one pass: the checks on
// the unmarshaled config, plus the resource_tree unknown-key check that has to
// read the raw config, since unmarshaling silently drops keys this binary does
// not know and a typo would otherwise take effect as its default.
//
// This is the entry point a binary calls at startup; Validate alone cannot see
// the raw section, so which sections need a raw pass — and how the two error
// sets merge — is decided here rather than in wiring code.
func (c *Config) ValidateWithRaw(loader *coreconfig.Loader) error {
	errs := c.ResourceTree.validateRawKeys(loader.RawAt("resource_tree"))

	err := c.Validate()
	var validationErrs coreconfig.ValidationErrors
	if errors.As(err, &validationErrs) {
		return append(errs, validationErrs...)
	}
	return errors.Join(errs.OrNil(), err)
}

// Validate validates the configuration.
func (c *Config) Validate() error {
	var errs coreconfig.ValidationErrors

	errs = append(errs, c.Server.Validate(coreconfig.NewPath("server"))...)
	errs = append(errs, c.Security.Validate(coreconfig.NewPath("security"))...)
	errs = append(errs, c.Identity.Validate(coreconfig.NewPath("identity"))...)
	errs = append(errs, c.MCP.ValidateMCPConfig(coreconfig.NewPath("mcp"))...)
	errs = append(errs, c.Logging.Validate(coreconfig.NewPath("logging"))...)
	errs = append(errs, c.ClusterGateway.Validate(coreconfig.NewPath("cluster_gateway"))...)
	errs = append(errs, c.Audit.Validate(
		coreconfig.NewPath("audit"), auditconfig.NewVocabulary(apiaudit.GetOperations()), c.Security.KnownActorTypes())...)
	errs = append(errs, c.RemoteConnect.Validate(coreconfig.NewPath("remote_connect"))...)
	errs = append(errs, c.ResourceTree.Validate(coreconfig.NewPath("resource_tree"))...)
	errs = append(errs, c.SecretManagement.Validate(coreconfig.NewPath("secret_management"))...)

	return errs.OrNil()
}

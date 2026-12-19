// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openriti-platform/openriti/internal/auditconfig"
	apiaudit "github.com/openriti-platform/openriti/internal/openriti-api/audit"
)

func TestAuditConfig_ValidPoliciesRoundTrip(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  enabled: true
  observability_plane_ref:
    kind: ClusterObservabilityPlane
    name: default
  defaults:
    publish: true
  policies:
    - match:
        categories: [authorization]
      set:
        publish: false
    - match:
        actions: [create_project]
        actor_types: [user]
      set:
        publish: false
`)

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want none", err)
	}

	ps, err := cfg.Audit.BuildPolicySet(auditconfig.NewVocabulary(apiaudit.GetOperations()), cfg.Security.KnownActorTypes())
	if err != nil {
		t.Fatalf("BuildPolicySet() error = %v", err)
	}
	if ps == nil {
		t.Fatal("BuildPolicySet() returned nil PolicySet with no error")
	}
}

// TestAuditConfig_ExecAndWirelogsAreSelectable guards against exec/wirelogs
// silently falling outside the policy vocabulary: they're audited via a
// hand-declared route map rather than the OpenAPI spec (see
// apiaudit.nonSpecOperationDefs), so it would be easy for them to never
// reach apiaudit.GetOperations() and become the one action no operator can
// write a policy for despite being the highest-sensitivity one in the API.
func TestAuditConfig_ExecAndWirelogsAreSelectable(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  enabled: true
  observability_plane_ref:
    kind: ClusterObservabilityPlane
    name: default
  defaults:
    publish: true
  policies:
    - match:
        operations: [Exec]
        actions: [exec_component]
      set:
        publish: true
    - match:
        operations: [Wirelogs]
        actions: [view_wirelogs]
      set:
        publish: true
`)

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v, want none — Exec/Wirelogs must be valid operations/actions", err)
	}
}

func TestAuditConfig_ActorIDClaim(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{name: "defaults to sub", yaml: "audit:\n  enabled: false\n", want: "sub"},
		{name: "decodes a configured claim", yaml: "audit:\n  actor:\n    id_claim: email\n", want: "email"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := loadAuditTestConfig(t, tt.yaml)
			if got := cfg.Audit.Actor.IDClaim; got != tt.want {
				t.Errorf("Audit.Actor.IDClaim = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAuditConfig_RejectsCategoryInSet(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        actions: [create_project]
      set:
        category: management
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for a category key inside set")
	}
	if !strings.Contains(err.Error(), "not operator-configurable") {
		t.Errorf("Validate() error = %q, want it to mention 'not operator-configurable'", err.Error())
	}
}

func TestAuditConfig_RejectsSuppressionByEntitlement(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        entitlements: [admin]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for entitlement-based suppression")
	}
	if !strings.Contains(err.Error(), "actors/entitlements") {
		t.Errorf("Validate() error = %q, want it to mention actors/entitlements", err.Error())
	}
}

// TestNewLoader_RejectsMistypedSelectorKey guards against a typo under
// audit.policies[].match silently widening a rule instead of erroring — an
// unrecognized key like actor_typos would otherwise leave the selector empty,
// matching everything instead of nothing.
func TestNewLoader_RejectsMistypedSelectorKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yamlContent := `
audit:
  policies:
    - match:
        actor_typos: [service_account]
      set:
        publish: false
`
	if err := os.WriteFile(path, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	_, err := NewLoader(path, nil)
	if err == nil {
		t.Fatal("NewLoader() = nil error, want a rejection of the unrecognized actor_typos key")
	}
	if !strings.Contains(err.Error(), "actor_typos") {
		t.Errorf("NewLoader() error = %q, want it to name the unrecognized key actor_typos", err.Error())
	}
}

func TestAuditConfig_RejectsInvalidCategoryValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        categories: [bogus]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized category value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

func TestAuditConfig_RejectsInvalidSurfaceValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        surfaces: [bogus]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized surface value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

func TestAuditConfig_RejectsInvalidResultValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        results: [bogus]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized result value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

// TestAuditConfig_RejectsInvalidResourceValue guards against a selector
// naming a resource type no Operation actually produces (e.g. a typo, or a
// resource kind that was renamed) from silently matching nothing forever.
func TestAuditConfig_RejectsInvalidResourceValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        resources: [projct]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized resource value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

// TestAuditConfig_RejectsInvalidOperationValue guards the operations selector
// the same way — it must key on a real OpenAPI operationId from
// apiaudit.GetOperations(), not an arbitrary string.
func TestAuditConfig_RejectsInvalidOperationValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        operations: [CreateProjct]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized operation value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

// TestAuditConfig_RejectsInvalidActionValue is the actions-selector
// equivalent of item 8's report: `actions: [create_projct]` used to build a
// rule that silently never matched instead of failing at startup.
func TestAuditConfig_RejectsInvalidActionValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        actions: [create_projct]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized action value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

// TestAuditConfig_RejectsInvalidActorTypeValue guards actor_types against the
// same set audit.ExtractActor actually produces (anonymous, user, and any
// configured security.subjects key) — see SecurityConfig.KnownActorTypes.
func TestAuditConfig_RejectsInvalidActorTypeValue(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        actor_types: [bogus]
      set:
        publish: false
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized actor_type value")
	}
	if !strings.Contains(err.Error(), "must be one of") {
		t.Errorf("Validate() error = %q, want it to mention the allowed values", err.Error())
	}
}

func TestAuditConfig_RejectsNonBooleanPublish(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        actions: [create_project]
      set:
        publish: "yes"
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for a non-boolean publish value")
	}
	if !strings.Contains(err.Error(), "must be a boolean") {
		t.Errorf("Validate() error = %q, want it to mention 'must be a boolean'", err.Error())
	}
}

func TestAuditConfig_RejectsUnknownSettingKey(t *testing.T) {
	cfg := loadAuditTestConfig(t, `
audit:
  policies:
    - match:
        actions: [create_project]
      set:
        bogus_setting: true
`)

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want an error for an unrecognized set key")
	}
	if !strings.Contains(err.Error(), "bogus_setting") {
		t.Errorf("Validate() error = %q, want it to name the unrecognized key bogus_setting", err.Error())
	}
}

func loadAuditTestConfig(t *testing.T, yamlContent string) Config {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}

	loader, err := NewLoader(path, nil)
	if err != nil {
		t.Fatalf("NewLoader() error = %v", err)
	}

	var cfg Config
	if err := loader.Unmarshal("", &cfg); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	return cfg
}

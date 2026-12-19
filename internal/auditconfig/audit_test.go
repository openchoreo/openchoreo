// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package auditconfig_test

import (
	"testing"

	"github.com/openriti-platform/openriti/internal/auditconfig"
	"github.com/openriti-platform/openriti/internal/config"
	apiaudit "github.com/openriti-platform/openriti/internal/openriti-api/audit"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

func TestValidate_AccessCategoryIsSelectable(t *testing.T) {
	cfg := auditconfig.AuditDefaults()
	cfg.Defaults.Publish = false
	cfg.Policies = []auditconfig.PolicyRuleConfig{{
		Match: auditconfig.SelectorConfig{Categories: []string{string(audit.CategoryAccess)}},
		Set:   map[string]any{"publish": true},
	}}
	vocab := auditconfig.NewVocabulary(apiaudit.GetOperations())
	if errs := cfg.Validate(config.NewPath("audit"), vocab, []string{"user"}); len(errs) > 0 {
		t.Errorf("categories: [access] was rejected: %v", errs)
	}
}

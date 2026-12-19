// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package bindingrevision

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

func TestChangedSincePreview_ActiveRevision(t *testing.T) {
	rev := func(n int64) *int64 { return &n }
	tests := []struct {
		name           string
		preview, check *int64
		want           string
	}{
		{"unchanged", rev(5), rev(5), ""},
		{"none at both", nil, nil, ""},
		{"went up", rev(3), rev(5), "the active revision changed from 3 to 5"},
		{"went down", rev(5), rev(3), "the active revision changed from 5 to 3"},
		{"none at preview", nil, rev(4), "the active revision changed from none to 4"},
		{"none at the check", rev(4), nil, "the active revision changed from 4 to none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := changedSincePreview(
				&gen.RollbackResponse{RevertedFrom: tt.preview},
				&gen.RollbackResponse{RevertedFrom: tt.check},
			)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestChangedSincePreview_ChangesAndWarnings(t *testing.T) {
	change := func(field string, target any) gen.RollbackSpecChange {
		return gen.RollbackSpecChange{Field: field, Target: target}
	}
	warning := func(code gen.RollbackWarningCode, message string) gen.RollbackWarning {
		return gen.RollbackWarning{Code: code, Message: message}
	}
	tests := []struct {
		name           string
		preview, check gen.RollbackResponse
		want           string
	}{
		{
			name:    "same changes and warnings",
			preview: gen.RollbackResponse{Changes: []gen.RollbackSpecChange{change("releaseName", "web-r1")}},
			check:   gen.RollbackResponse{Changes: []gen.RollbackSpecChange{change("releaseName", "web-r1")}},
		},
		{
			name:    "a change the preview did not show",
			preview: gen.RollbackResponse{Changes: []gen.RollbackSpecChange{change("releaseName", "web-r1")}},
			check: gen.RollbackResponse{Changes: []gen.RollbackSpecChange{change("releaseName", "web-r1"),
				change("componentTypeEnvironmentConfigs", map[string]any{"replicas": 3})}},
			want: "the changes the rollback makes are different",
		},
		{
			name:    "the same change to another value",
			preview: gen.RollbackResponse{Changes: []gen.RollbackSpecChange{change("releaseName", "web-r1")}},
			check:   gen.RollbackResponse{Changes: []gen.RollbackSpecChange{change("releaseName", "web-r2")}},
			want:    "the changes the rollback makes are different",
		},
		{
			name:    "a known warning code with another message",
			preview: gen.RollbackResponse{Warnings: []gen.RollbackWarning{warning("SecretReferenceDrift", "secret a")}},
			check:   gen.RollbackResponse{Warnings: []gen.RollbackWarning{warning("SecretReferenceDrift", "secret b")}},
			want:    "a new warning appeared (SecretReferenceDrift: secret b)",
		},
		{
			name:    "a warning the check no longer reports",
			preview: gen.RollbackResponse{Warnings: []gen.RollbackWarning{warning("SecretReferenceDrift", "secret a")}},
			check:   gen.RollbackResponse{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, changedSincePreview(&tt.preview, &tt.check))
		})
	}
}

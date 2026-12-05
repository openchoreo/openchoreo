// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package bindingrevision

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/openchoreo/openchoreo/internal/openchoreo-api/api/gen"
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

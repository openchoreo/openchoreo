// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package trait

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the trait service interface.
type Service interface {
	CreateTrait(ctx context.Context, namespaceName string, t *openritiv1alpha1.Trait) (*openritiv1alpha1.Trait, error)
	UpdateTrait(ctx context.Context, namespaceName string, t *openritiv1alpha1.Trait) (*openritiv1alpha1.Trait, error)
	ListTraits(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Trait], error)
	GetTrait(ctx context.Context, namespaceName, traitName string) (*openritiv1alpha1.Trait, error)
	DeleteTrait(ctx context.Context, namespaceName, traitName string) error
	GetTraitSchema(ctx context.Context, namespaceName, traitName string) (map[string]any, error)
}

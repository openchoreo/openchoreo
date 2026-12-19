// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package secretreference

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the secret reference service interface.
type Service interface {
	CreateSecretReference(ctx context.Context, namespaceName string, sr *openritiv1alpha1.SecretReference) (*openritiv1alpha1.SecretReference, error)
	UpdateSecretReference(ctx context.Context, namespaceName string, sr *openritiv1alpha1.SecretReference) (*openritiv1alpha1.SecretReference, error)
	ListSecretReferences(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.SecretReference], error)
	GetSecretReference(ctx context.Context, namespaceName, secretReferenceName string) (*openritiv1alpha1.SecretReference, error)
	DeleteSecretReference(ctx context.Context, namespaceName, secretReferenceName string) error
}

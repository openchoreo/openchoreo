// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"context"
	"log/slog"

	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// GenerateReleaseRequest contains the parameters for generating a component release.
type GenerateReleaseRequest struct {
	ReleaseName string
	ReleaseLine string
}

// Service defines the component service interface.
// Both the core service (no authz) and the authz-wrapped service implement this.
// Methods accept and return Kubernetes CRD types directly for alignment with
// the K8s-native API design (discussion #1716).
type Service interface {
	CreateComponent(ctx context.Context, namespaceName string, component *openritiv1alpha1.Component) (*openritiv1alpha1.Component, error)
	UpdateComponent(ctx context.Context, namespaceName string, component *openritiv1alpha1.Component) (*openritiv1alpha1.Component, error)
	ListComponents(ctx context.Context, namespaceName, projectName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.Component], error)
	GetComponent(ctx context.Context, namespaceName, componentName string) (*openritiv1alpha1.Component, error)
	DeleteComponent(ctx context.Context, namespaceName, componentName string) error
	GenerateRelease(ctx context.Context, namespaceName, componentName string, req *GenerateReleaseRequest) (*openritiv1alpha1.ComponentRelease, error)
	GetComponentSchema(ctx context.Context, namespaceName, componentName string) (*extv1.JSONSchemaProps, error)
	GetComponentReleaseSchema(ctx context.Context, namespaceName, releaseName, componentName string) (*extv1.JSONSchemaProps, error)
}

// ReleaseSpecBuilder builds the ComponentReleaseSpec that GenerateRelease would cut from
// live cluster state. A non-nil workload is used in place of the live Workload.
type ReleaseSpecBuilder interface {
	BuildReleaseSpec(ctx context.Context, namespaceName, componentName, releaseLine string, workload *openritiv1alpha1.WorkloadTemplateSpec) (*openritiv1alpha1.ComponentReleaseSpec, error)
}

var _ ReleaseSpecBuilder = (*componentService)(nil)

// NewReleaseSpecBuilder returns a ReleaseSpecBuilder backed by k8sClient. It performs no
// authorization checks; callers are responsible for them.
func NewReleaseSpecBuilder(k8sClient client.Client, logger *slog.Logger) ReleaseSpecBuilder {
	return newComponentService(k8sClient, logger)
}

// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package k8sresources

import (
	"context"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/models"
)

// GetEndpointResourceTree returns hierarchical views of all live Kubernetes
// resources deployed by the releases owned by an endpoint release binding.
func (s *k8sResourcesService) GetEndpointResourceTree(ctx context.Context, namespaceName, endpointReleaseBindingName string) (*K8sResourceTreeResult, error) {
	s.logger.Debug("Getting k8s resource tree", "namespace", namespaceName, "endpointReleaseBinding", endpointReleaseBindingName)

	if s.gatewayClient == nil {
		return nil, fmt.Errorf("gateway client is not configured")
	}

	releaseContexts, _, err := s.resolveEndpointReleaseContexts(ctx, namespaceName, endpointReleaseBindingName)
	if err != nil {
		return nil, err
	}

	return s.buildReleaseTrees(ctx, releaseContexts), nil
}

// GetEndpointResourceEvents returns Kubernetes events for a specific resource
// in the endpoint release binding's resource tree.
func (s *k8sResourcesService) GetEndpointResourceEvents(ctx context.Context, namespaceName, endpointReleaseBindingName, group, version, kind, name string) (*models.ResourceEventsResponse, error) {
	s.logger.Debug("Getting k8s resource events", "namespace", namespaceName, "endpointReleaseBinding", endpointReleaseBindingName,
		"group", group, "version", version, "kind", kind, "name", name)

	if s.gatewayClient == nil {
		return nil, fmt.Errorf("gateway client is not configured")
	}

	releaseContexts, dropped, err := s.resolveEndpointReleaseContexts(ctx, namespaceName, endpointReleaseBindingName)
	if err != nil {
		return nil, err
	}

	return s.resourceEvents(ctx, releaseContexts, dropped, group, version, kind, name)
}

// resolveEndpointReleaseContexts fetches the EndpointReleaseBinding and resolves
// the releases it owns, as resolveReleaseContexts does for a ReleaseBinding.
func (s *k8sResourcesService) resolveEndpointReleaseContexts(ctx context.Context, namespaceName, endpointReleaseBindingName string) ([]releaseContext, []*openchoreov1alpha1.RenderedRelease, error) {
	var erb openchoreov1alpha1.EndpointReleaseBinding
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: endpointReleaseBindingName}, &erb); err != nil {
		if client.IgnoreNotFound(err) == nil {
			return nil, nil, ErrEndpointReleaseBindingNotFound
		}
		return nil, nil, fmt.Errorf("failed to get endpoint release binding: %w", err)
	}

	return s.resolveOwnedReleaseContexts(ctx, namespaceName, &erb, erb.Spec.Environment)
}

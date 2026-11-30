// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package k8sresources

import (
	"context"
	"fmt"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	authz "github.com/openchoreo/openchoreo/internal/authz/core"
	"github.com/openchoreo/openchoreo/internal/clients/gateway"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/models"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
)

const (
	resourceTypeReleaseBinding = "releasebinding"
	resourceTypeComponent      = "component"
)

// k8sResourcesServiceWithAuthz wraps a Service and adds authorization checks.
type k8sResourcesServiceWithAuthz struct {
	internal  Service
	k8sClient client.Client
	authz     *services.AuthzChecker
}

var _ Service = (*k8sResourcesServiceWithAuthz)(nil)

// NewServiceWithAuthz creates a k8s resources service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, gatewayClient *gateway.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &k8sResourcesServiceWithAuthz{
		internal:  NewService(k8sClient, gatewayClient, logger),
		k8sClient: k8sClient,
		authz:     services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *k8sResourcesServiceWithAuthz) GetResourceTree(ctx context.Context, namespaceName, releaseBindingName string) (*K8sResourceTreeResult, error) {
	if err := s.checkReleaseBindingAuthz(ctx, namespaceName, releaseBindingName); err != nil {
		return nil, err
	}
	return s.internal.GetResourceTree(ctx, namespaceName, releaseBindingName)
}

func (s *k8sResourcesServiceWithAuthz) GetResourceEvents(ctx context.Context, namespaceName, releaseBindingName, group, version, kind, name string) (*models.ResourceEventsResponse, error) {
	if err := s.checkReleaseBindingAuthz(ctx, namespaceName, releaseBindingName); err != nil {
		return nil, err
	}
	return s.internal.GetResourceEvents(ctx, namespaceName, releaseBindingName, group, version, kind, name)
}

func (s *k8sResourcesServiceWithAuthz) GetResourceLogs(ctx context.Context, namespaceName, releaseBindingName, podName string, sinceSeconds *int64) (*models.ResourcePodLogsResponse, error) {
	rb, err := s.authorizeReleaseBinding(ctx, namespaceName, releaseBindingName, authz.ActionViewReleaseBinding)
	if err != nil {
		return nil, err
	}
	if err := s.checkOwnerComponentAuthz(ctx, namespaceName, rb, authz.ActionViewLogs); err != nil {
		return nil, err
	}
	return s.internal.GetResourceLogs(ctx, namespaceName, releaseBindingName, podName, sinceSeconds)
}

// checkReleaseBindingAuthz fetches the release binding and checks view authorization.
func (s *k8sResourcesServiceWithAuthz) checkReleaseBindingAuthz(ctx context.Context, namespaceName, releaseBindingName string) error {
	_, err := s.authorizeReleaseBinding(ctx, namespaceName, releaseBindingName, authz.ActionViewReleaseBinding)
	return err
}

// authorizeReleaseBinding fetches the release binding, checks the given action on it, and
// returns it so that a caller can make further checks without fetching it again.
func (s *k8sResourcesServiceWithAuthz) authorizeReleaseBinding(ctx context.Context, namespaceName, releaseBindingName, action string) (*openchoreov1alpha1.ReleaseBinding, error) {
	rb := &openchoreov1alpha1.ReleaseBinding{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: releaseBindingName}, rb); err != nil {
		if client.IgnoreNotFound(err) == nil {
			return nil, ErrReleaseBindingNotFound
		}
		return nil, fmt.Errorf("failed to get release binding: %w", err)
	}

	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       action,
		ResourceType: resourceTypeReleaseBinding,
		ResourceID:   releaseBindingName,
		Hierarchy:    releaseBindingHierarchy(namespaceName, rb),
		Context:      releaseBindingAuthzContext(namespaceName, rb),
	}); err != nil {
		return nil, err
	}
	return rb, nil
}

// checkOwnerComponentAuthz checks an action on the component that owns the release binding.
// Pod logs need logs:view on top of releasebinding:view. This is checked on the component, as
// the observer does for the logs it serves, so a role gets the same answer from both.
func (s *k8sResourcesServiceWithAuthz) checkOwnerComponentAuthz(ctx context.Context, namespaceName string, rb *openchoreov1alpha1.ReleaseBinding, action string) error {
	return s.authz.Check(ctx, services.CheckRequest{
		Action:       action,
		ResourceType: resourceTypeComponent,
		ResourceID:   rb.Spec.Owner.ComponentName,
		Hierarchy:    releaseBindingHierarchy(namespaceName, rb),
		Context:      releaseBindingAuthzContext(namespaceName, rb),
	})
}

// releaseBindingHierarchy is the ownership hierarchy of a release binding.
func releaseBindingHierarchy(namespaceName string, rb *openchoreov1alpha1.ReleaseBinding) authz.ResourceHierarchy {
	return authz.ResourceHierarchy{
		Namespace: namespaceName,
		Project:   rb.Spec.Owner.ProjectName,
		Component: rb.Spec.Owner.ComponentName,
	}
}

// releaseBindingAuthzContext carries the ABAC attributes of a release binding.
func releaseBindingAuthzContext(namespaceName string, rb *openchoreov1alpha1.ReleaseBinding) authz.Context {
	return authz.Context{
		// TODO: pass kind discriminator once ReleaseBindingSpec.Environment gains a kind field
		Resource: authz.ResourceAttribute{
			Environment: services.FormatDualScopedResourceName(namespaceName, rb.Spec.Environment, false),
		},
	}
}

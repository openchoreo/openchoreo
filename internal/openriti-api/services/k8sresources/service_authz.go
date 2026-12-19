// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package k8sresources

import (
	"context"
	"fmt"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/clients/gateway"
	"github.com/openriti-platform/openriti/internal/openriti-api/config"
	"github.com/openriti-platform/openriti/internal/openriti-api/models"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/server/middleware/audit"
)

const (
	resourceTypeReleaseBinding         = "releasebinding"
	resourceTypeComponent              = "component"
	resourceTypeEndpointReleaseBinding = "endpointreleasebinding"
	resourceTypeEndpoint               = "endpoint"
)

// k8sResourcesServiceWithAuthz wraps a Service and adds authorization checks.
type k8sResourcesServiceWithAuthz struct {
	internal  Service
	k8sClient client.Client
	authz     *services.AuthzChecker
}

var _ Service = (*k8sResourcesServiceWithAuthz)(nil)

// NewServiceWithAuthz creates a k8s resources service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, gatewayClient *gateway.Client, authzPDP authz.PDP, treeCfg config.ResourceTreeConfig, logger *slog.Logger) Service {
	return &k8sResourcesServiceWithAuthz{
		internal:  NewService(k8sClient, gatewayClient, treeCfg, logger),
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
	rb, err := s.authorizeReleaseBinding(ctx, namespaceName, releaseBindingName, authz.ActionViewReleaseBinding)
	if err != nil {
		return nil, err
	}
	if err := s.checkOwnerComponentAuthz(ctx, namespaceName, rb, authz.ActionViewEvents); err != nil {
		return nil, err
	}
	return s.internal.GetResourceEvents(ctx, namespaceName, releaseBindingName, group, version, kind, name)
}

func (s *k8sResourcesServiceWithAuthz) GetResourceLogs(ctx context.Context, namespaceName, releaseBindingName, podName, container string, sinceSeconds *int64) (*models.ResourcePodLogsResponse, error) {
	params := map[string]any{"podName": podName}
	if container != "" {
		params["container"] = container
	}
	if sinceSeconds != nil {
		params["sinceSeconds"] = *sinceSeconds
	}
	audit.SetRequest(ctx, params)

	rb, err := s.authorizeReleaseBinding(ctx, namespaceName, releaseBindingName, authz.ActionViewReleaseBinding)
	if err != nil {
		return nil, err
	}
	if err := s.checkOwnerComponentAuthz(ctx, namespaceName, rb, authz.ActionViewLogs); err != nil {
		return nil, err
	}
	resp, err := s.internal.GetResourceLogs(ctx, namespaceName, releaseBindingName, podName, container, sinceSeconds)
	if err != nil {
		return nil, err
	}
	audit.SetReturned(ctx, audit.Returned{Count: len(resp.LogEntries)})
	return resp, nil
}

func (s *k8sResourcesServiceWithAuthz) TriggerCronJob(ctx context.Context, namespaceName, releaseBindingName string, overrides *models.CronJobTriggerRequest) (*models.CronJobTriggerResponse, error) {
	// Triggering mutates the data plane, so it requires the update action rather than view.
	if err := s.checkReleaseBindingAuthzWithAction(ctx, namespaceName, releaseBindingName, authz.ActionUpdateReleaseBinding); err != nil {
		return nil, err
	}
	return s.internal.TriggerCronJob(ctx, namespaceName, releaseBindingName, overrides)
}

func (s *k8sResourcesServiceWithAuthz) GetEndpointResourceTree(ctx context.Context, namespaceName, endpointReleaseBindingName string) (*K8sResourceTreeResult, error) {
	if _, err := s.authorizeEndpointReleaseBinding(ctx, namespaceName, endpointReleaseBindingName); err != nil {
		return nil, err
	}
	return s.internal.GetEndpointResourceTree(ctx, namespaceName, endpointReleaseBindingName)
}

func (s *k8sResourcesServiceWithAuthz) GetEndpointResourceEvents(ctx context.Context, namespaceName, endpointReleaseBindingName, group, version, kind, name string) (*models.ResourceEventsResponse, error) {
	erb, err := s.authorizeEndpointReleaseBinding(ctx, namespaceName, endpointReleaseBindingName)
	if err != nil {
		return nil, err
	}
	// Events need events:view on top of endpointreleasebinding:view, as they do
	// for a release binding. An Endpoint sits under its project, so the check is
	// made on the Endpoint at project scope.
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewEvents,
		ResourceType: resourceTypeEndpoint,
		ResourceID:   erb.Spec.Owner.EndpointName,
		Hierarchy:    endpointReleaseBindingHierarchy(namespaceName, erb),
		Context:      endpointReleaseBindingAuthzContext(namespaceName, erb),
	}); err != nil {
		return nil, err
	}
	return s.internal.GetEndpointResourceEvents(ctx, namespaceName, endpointReleaseBindingName, group, version, kind, name)
}

// authorizeEndpointReleaseBinding fetches the endpoint release binding, checks
// view authorization on it, and returns it for further checks.
func (s *k8sResourcesServiceWithAuthz) authorizeEndpointReleaseBinding(ctx context.Context, namespaceName, endpointReleaseBindingName string) (*openritiv1alpha1.EndpointReleaseBinding, error) {
	erb := &openritiv1alpha1.EndpointReleaseBinding{}
	if err := s.k8sClient.Get(ctx, client.ObjectKey{Namespace: namespaceName, Name: endpointReleaseBindingName}, erb); err != nil {
		if client.IgnoreNotFound(err) == nil {
			return nil, ErrEndpointReleaseBindingNotFound
		}
		return nil, fmt.Errorf("failed to get endpoint release binding: %w", err)
	}

	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewEndpointReleaseBinding,
		ResourceType: resourceTypeEndpointReleaseBinding,
		ResourceID:   endpointReleaseBindingName,
		Hierarchy:    endpointReleaseBindingHierarchy(namespaceName, erb),
		Context:      endpointReleaseBindingAuthzContext(namespaceName, erb),
	}); err != nil {
		return nil, err
	}
	return erb, nil
}

// endpointReleaseBindingHierarchy is the ownership hierarchy of an endpoint
// release binding, as the endpointreleasebinding service checks it.
func endpointReleaseBindingHierarchy(namespaceName string, erb *openritiv1alpha1.EndpointReleaseBinding) authz.ResourceHierarchy {
	return authz.ResourceHierarchy{
		Namespace: namespaceName,
		Project:   erb.Spec.Owner.ProjectName,
	}
}

// endpointReleaseBindingAuthzContext carries the ABAC attributes of an endpoint release binding.
func endpointReleaseBindingAuthzContext(namespaceName string, erb *openritiv1alpha1.EndpointReleaseBinding) authz.Context {
	return authz.Context{
		Resource: authz.ResourceAttribute{
			Environment: services.FormatDualScopedResourceName(namespaceName, erb.Spec.Environment, false),
		},
	}
}

// checkReleaseBindingAuthz fetches the release binding and checks view authorization.
func (s *k8sResourcesServiceWithAuthz) checkReleaseBindingAuthz(ctx context.Context, namespaceName, releaseBindingName string) error {
	return s.checkReleaseBindingAuthzWithAction(ctx, namespaceName, releaseBindingName, authz.ActionViewReleaseBinding)
}

// checkReleaseBindingAuthzWithAction fetches the release binding and checks the given action.
func (s *k8sResourcesServiceWithAuthz) checkReleaseBindingAuthzWithAction(ctx context.Context, namespaceName, releaseBindingName, action string) error {
	_, err := s.authorizeReleaseBinding(ctx, namespaceName, releaseBindingName, action)
	return err
}

// authorizeReleaseBinding fetches the release binding, checks the given action on it, and
// returns it so that a caller can make further checks without fetching it again.
func (s *k8sResourcesServiceWithAuthz) authorizeReleaseBinding(ctx context.Context, namespaceName, releaseBindingName, action string) (*openritiv1alpha1.ReleaseBinding, error) {
	rb := &openritiv1alpha1.ReleaseBinding{}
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
// Pod logs and events need logs:view and events:view on top of releasebinding:view. These are
// checked on the component, as the observer does for the logs and events it serves, so a role
// gets the same answer from both. Only logs:view supports environment conditions today;
// events:view is not in the condition registry, but the environment is still passed so the
// audit record carries it.
func (s *k8sResourcesServiceWithAuthz) checkOwnerComponentAuthz(ctx context.Context, namespaceName string, rb *openritiv1alpha1.ReleaseBinding, action string) error {
	return s.authz.Check(ctx, services.CheckRequest{
		Action:       action,
		ResourceType: resourceTypeComponent,
		ResourceID:   rb.Spec.Owner.ComponentName,
		Hierarchy:    releaseBindingHierarchy(namespaceName, rb),
		Context:      releaseBindingAuthzContext(namespaceName, rb),
	})
}

// releaseBindingHierarchy is the ownership hierarchy of a release binding.
func releaseBindingHierarchy(namespaceName string, rb *openritiv1alpha1.ReleaseBinding) authz.ResourceHierarchy {
	return authz.ResourceHierarchy{
		Namespace: namespaceName,
		Project:   rb.Spec.Owner.ProjectName,
		Component: rb.Spec.Owner.ComponentName,
	}
}

// releaseBindingAuthzContext carries the ABAC attributes of a release binding.
func releaseBindingAuthzContext(namespaceName string, rb *openritiv1alpha1.ReleaseBinding) authz.Context {
	return authz.Context{
		// TODO: pass kind discriminator once ReleaseBindingSpec.Environment gains a kind field
		Resource: authz.ResourceAttribute{
			Environment: services.FormatDualScopedResourceName(namespaceName, rb.Spec.Environment, false),
			ReleaseLine: rb.Spec.Owner.ReleaseLine,
		},
	}
}

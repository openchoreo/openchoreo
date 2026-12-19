// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package observabilityalertsnotificationchannel

import (
	"context"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authz "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

const (
	resourceTypeObservabilityAlertsNotificationChannel = "observabilityAlertsNotificationChannel"
)

// observabilityAlertsNotificationChannelServiceWithAuthz wraps a Service and adds authorization checks.
// Handlers should use this. Other services should use the unwrapped Service directly.
type observabilityAlertsNotificationChannelServiceWithAuthz struct {
	internal Service
	authz    *services.AuthzChecker
}

var _ Service = (*observabilityAlertsNotificationChannelServiceWithAuthz)(nil)

// NewServiceWithAuthz creates an observability alerts notification channel service with authorization checks.
func NewServiceWithAuthz(k8sClient client.Client, authzPDP authz.PDP, logger *slog.Logger) Service {
	return &observabilityAlertsNotificationChannelServiceWithAuthz{
		internal: NewService(k8sClient, logger),
		authz:    services.NewAuthzChecker(authzPDP, logger),
	}
}

func (s *observabilityAlertsNotificationChannelServiceWithAuthz) CreateObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName string, nc *openritiv1alpha1.ObservabilityAlertsNotificationChannel) (*openritiv1alpha1.ObservabilityAlertsNotificationChannel, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionCreateObservabilityAlertsNotificationChannel,
		ResourceType: resourceTypeObservabilityAlertsNotificationChannel,
		ResourceID:   nc.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.CreateObservabilityAlertsNotificationChannel(ctx, namespaceName, nc)
}

func (s *observabilityAlertsNotificationChannelServiceWithAuthz) UpdateObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName string, nc *openritiv1alpha1.ObservabilityAlertsNotificationChannel) (*openritiv1alpha1.ObservabilityAlertsNotificationChannel, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionUpdateObservabilityAlertsNotificationChannel,
		ResourceType: resourceTypeObservabilityAlertsNotificationChannel,
		ResourceID:   nc.Name,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.UpdateObservabilityAlertsNotificationChannel(ctx, namespaceName, nc)
}

func (s *observabilityAlertsNotificationChannelServiceWithAuthz) ListObservabilityAlertsNotificationChannels(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ObservabilityAlertsNotificationChannel], error) {
	return services.FilteredList(ctx, opts, s.authz,
		func(ctx context.Context, pageOpts services.ListOptions) (*services.ListResult[openritiv1alpha1.ObservabilityAlertsNotificationChannel], error) {
			return s.internal.ListObservabilityAlertsNotificationChannels(ctx, namespaceName, pageOpts)
		},
		func(nc openritiv1alpha1.ObservabilityAlertsNotificationChannel) services.CheckRequest {
			return services.CheckRequest{
				Action:       authz.ActionViewObservabilityAlertsNotificationChannel,
				ResourceType: resourceTypeObservabilityAlertsNotificationChannel,
				ResourceID:   nc.Name,
				Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
			}
		},
	)
}

func (s *observabilityAlertsNotificationChannelServiceWithAuthz) GetObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) (*openritiv1alpha1.ObservabilityAlertsNotificationChannel, error) {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionViewObservabilityAlertsNotificationChannel,
		ResourceType: resourceTypeObservabilityAlertsNotificationChannel,
		ResourceID:   channelName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return nil, err
	}
	return s.internal.GetObservabilityAlertsNotificationChannel(ctx, namespaceName, channelName)
}

func (s *observabilityAlertsNotificationChannelServiceWithAuthz) DeleteObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) error {
	if err := s.authz.Check(ctx, services.CheckRequest{
		Action:       authz.ActionDeleteObservabilityAlertsNotificationChannel,
		ResourceType: resourceTypeObservabilityAlertsNotificationChannel,
		ResourceID:   channelName,
		Hierarchy:    authz.ResourceHierarchy{Namespace: namespaceName},
	}); err != nil {
		return err
	}
	return s.internal.DeleteObservabilityAlertsNotificationChannel(ctx, namespaceName, channelName)
}

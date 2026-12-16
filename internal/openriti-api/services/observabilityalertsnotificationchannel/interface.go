// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package observabilityalertsnotificationchannel

import (
	"context"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
)

// Service defines the observability alerts notification channel service interface.
type Service interface {
	CreateObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName string, nc *openritiv1alpha1.ObservabilityAlertsNotificationChannel) (*openritiv1alpha1.ObservabilityAlertsNotificationChannel, error)
	UpdateObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName string, nc *openritiv1alpha1.ObservabilityAlertsNotificationChannel) (*openritiv1alpha1.ObservabilityAlertsNotificationChannel, error)
	ListObservabilityAlertsNotificationChannels(ctx context.Context, namespaceName string, opts services.ListOptions) (*services.ListResult[openritiv1alpha1.ObservabilityAlertsNotificationChannel], error)
	GetObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) (*openritiv1alpha1.ObservabilityAlertsNotificationChannel, error)
	DeleteObservabilityAlertsNotificationChannel(ctx context.Context, namespaceName, channelName string) error
}

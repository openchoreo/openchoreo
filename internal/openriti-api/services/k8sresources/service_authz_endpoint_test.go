// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package k8sresources_test

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/models"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/k8sresources"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/k8sresources/mocks"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/testutil"
)

func newAuthzSvcWithERB(t *testing.T, pdp authzcore.PDP) (*mocks.MockService, k8sresources.Service) {
	t.Helper()
	erb := testutil.NewEndpointReleaseBinding("ns-1", "proj-1", "ep-1", "dev", "erb-1")
	fakeClient := testutil.NewFakeClient(erb)
	mockSvc := mocks.NewMockService(t)
	svc := k8sresources.NewTestServiceWithAuthz(mockSvc, fakeClient, pdp, testutil.TestLogger())
	return mockSvc, svc
}

// --- GetEndpointResourceTree ---

func TestGetEndpointResourceTree_AuthzCheck(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithERB(t, pdp)
		expected := &k8sresources.K8sResourceTreeResult{}
		mockSvc.On("GetEndpointResourceTree", mock.Anything, "ns-1", "erb-1").Return(expected, nil)

		result, err := svc.GetEndpointResourceTree(testutil.AuthzContext(), "ns-1", "erb-1")
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"endpointreleasebinding:view", "endpointreleasebinding", "erb-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[0].Context.Resource.Environment)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		_, svc := newAuthzSvcWithERB(t, pdp)

		_, err := svc.GetEndpointResourceTree(testutil.AuthzContext(), "ns-1", "erb-1")
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	t.Run("endpoint release binding not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newAuthzSvcWithERB(t, pdp)

		_, err := svc.GetEndpointResourceTree(testutil.AuthzContext(), "ns-1", "nonexistent")
		require.ErrorIs(t, err, k8sresources.ErrEndpointReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})
}

// --- GetEndpointResourceEvents ---

func TestGetEndpointResourceEvents_AuthzCheck(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithERB(t, pdp)
		expected := &models.ResourceEventsResponse{Events: []models.ResourceEvent{{Reason: "Accepted"}}}
		mockSvc.On("GetEndpointResourceEvents", mock.Anything, "ns-1", "erb-1",
			"gateway.networking.k8s.io", "v1", "HTTPRoute", "web").Return(expected, nil)

		result, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "erb-1",
			"gateway.networking.k8s.io", "v1", "HTTPRoute", "web")
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 2)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"endpointreleasebinding:view", "endpointreleasebinding", "erb-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1"})
		testutil.RequireEvalRequest(t, pdp.Captured[1],
			"events:view", "endpoint", "ep-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[1].Context.Resource.Environment)
	})

	t.Run("denied without events:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"endpointreleasebinding:view"}}
		_, svc := newAuthzSvcWithERB(t, pdp)

		_, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "erb-1", "", "v1", "Service", "web")
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 2)
		require.Equal(t, "events:view", pdp.Captured[1].Action)
	})

	t.Run("denied without endpointreleasebinding:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"events:view"}}
		_, svc := newAuthzSvcWithERB(t, pdp)

		_, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "erb-1", "", "v1", "Service", "web")
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 1, "events:view is not checked once the binding is denied")
	})

	t.Run("endpoint release binding not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newAuthzSvcWithERB(t, pdp)

		_, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "nonexistent", "", "v1", "Service", "web")
		require.ErrorIs(t, err, k8sresources.ErrEndpointReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})
}

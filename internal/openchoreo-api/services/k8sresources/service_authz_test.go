// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package k8sresources_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	authzcore "github.com/openchoreo/openchoreo/internal/authz/core"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/models"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/k8sresources"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/k8sresources/mocks"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/testutil"
)

func newAuthzSvcWithRB(t *testing.T, pdp authzcore.PDP) (*mocks.MockService, k8sresources.Service) {
	t.Helper()
	rb := testutil.NewReleaseBinding("ns-1", "proj-1", "comp-1", "dev", "rb-1")
	fakeClient := testutil.NewFakeClient(rb)
	mockSvc := mocks.NewMockService(t)
	svc := k8sresources.NewTestServiceWithAuthz(mockSvc, fakeClient, pdp, testutil.TestLogger())
	return mockSvc, svc
}

// actionPDP records every request like CapturingPDP, but allows only the listed actions.
type actionPDP struct {
	testutil.CapturingPDP
	allowed []string
}

func (p *actionPDP) Evaluate(_ context.Context, req *authzcore.EvaluateRequest) (*authzcore.Decision, error) {
	p.Captured = append(p.Captured, req)
	return &authzcore.Decision{Decision: slices.Contains(p.allowed, req.Action), Context: &authzcore.DecisionContext{}}, nil
}

// --- GetResourceTree ---

func TestGetResourceTree_AuthzCheck(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithRB(t, pdp)
		expected := &k8sresources.K8sResourceTreeResult{}
		mockSvc.On("GetResourceTree", mock.Anything, "ns-1", "rb-1").Return(expected, nil)

		result, err := svc.GetResourceTree(testutil.AuthzContext(), "ns-1", "rb-1")
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"releasebinding:view", "releasebinding", "rb-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1", Component: "comp-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[0].Context.Resource.Environment)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceTree(testutil.AuthzContext(), "ns-1", "rb-1")
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	t.Run("release binding not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceTree(testutil.AuthzContext(), "ns-1", "nonexistent")
		require.ErrorIs(t, err, k8sresources.ErrReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})

	t.Run("pdp error propagates", func(t *testing.T) {
		pdpErr := errors.New("pdp unavailable")
		pdp := testutil.ErrorPDP(pdpErr)
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceTree(testutil.AuthzContext(), "ns-1", "rb-1")
		require.Error(t, err)
		require.NotErrorIs(t, err, k8sresources.ErrReleaseBindingNotFound)
	})
}

// --- GetResourceEvents ---

func TestGetResourceEvents_AuthzCheck(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithRB(t, pdp)
		expected := &models.ResourceEventsResponse{Events: []models.ResourceEvent{{Reason: "Scheduled"}}}
		mockSvc.On("GetResourceEvents", mock.Anything, "ns-1", "rb-1", "apps", "v1", "Deployment", "web").
			Return(expected, nil)

		result, err := svc.GetResourceEvents(testutil.AuthzContext(), "ns-1", "rb-1", "apps", "v1", "Deployment", "web")
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 2)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"releasebinding:view", "releasebinding", "rb-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1", Component: "comp-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[0].Context.Resource.Environment)
		testutil.RequireEvalRequest(t, pdp.Captured[1],
			"events:view", "component", "comp-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1", Component: "comp-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[1].Context.Resource.Environment)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceEvents(testutil.AuthzContext(), "ns-1", "rb-1", "apps", "v1", "Deployment", "web")
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	// releasebinding:view alone used to be enough to read events.
	t.Run("denied without events:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"releasebinding:view"}}
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceEvents(testutil.AuthzContext(), "ns-1", "rb-1", "apps", "v1", "Deployment", "web")
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 2)
		require.Equal(t, "events:view", pdp.Captured[1].Action)
	})

	t.Run("denied without releasebinding:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"events:view"}}
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceEvents(testutil.AuthzContext(), "ns-1", "rb-1", "apps", "v1", "Deployment", "web")
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 1, "events:view is not checked once the binding is denied")
	})

	t.Run("release binding not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceEvents(testutil.AuthzContext(), "ns-1", "nonexistent", "apps", "v1", "Deployment", "web")
		require.ErrorIs(t, err, k8sresources.ErrReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})
}

// --- GetResourceLogs ---

func TestGetResourceLogs_AuthzCheck(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithRB(t, pdp)
		expected := &models.ResourcePodLogsResponse{LogEntries: []models.PodLogEntry{{Log: "hello"}}}
		mockSvc.On("GetResourceLogs", mock.Anything, "ns-1", "rb-1", "pod-1", "", (*int64)(nil)).
			Return(expected, nil)

		result, err := svc.GetResourceLogs(testutil.AuthzContext(), "ns-1", "rb-1", "pod-1", "", nil)
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 2)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"releasebinding:view", "releasebinding", "rb-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1", Component: "comp-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[0].Context.Resource.Environment)
		testutil.RequireEvalRequest(t, pdp.Captured[1],
			"logs:view", "component", "comp-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1", Component: "comp-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[1].Context.Resource.Environment)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceLogs(testutil.AuthzContext(), "ns-1", "rb-1", "pod-1", "", nil)
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	// releasebinding:view alone used to be enough to read pod logs.
	t.Run("denied without logs:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"releasebinding:view"}}
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceLogs(testutil.AuthzContext(), "ns-1", "rb-1", "pod-1", "", nil)
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 2)
		require.Equal(t, "logs:view", pdp.Captured[1].Action)
	})

	t.Run("denied without releasebinding:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"logs:view"}}
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceLogs(testutil.AuthzContext(), "ns-1", "rb-1", "pod-1", "", nil)
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 1, "logs:view is not checked once the binding is denied")
	})

	t.Run("release binding not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.GetResourceLogs(testutil.AuthzContext(), "ns-1", "nonexistent", "pod-1", "", nil)
		require.ErrorIs(t, err, k8sresources.ErrReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})

	t.Run("with sinceSeconds", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithRB(t, pdp)
		since := int64(300)
		expected := &models.ResourcePodLogsResponse{LogEntries: []models.PodLogEntry{{Log: "recent"}}}
		mockSvc.On("GetResourceLogs", mock.Anything, "ns-1", "rb-1", "pod-1", "", &since).
			Return(expected, nil)

		result, err := svc.GetResourceLogs(testutil.AuthzContext(), "ns-1", "rb-1", "pod-1", "", &since)
		require.NoError(t, err)
		require.Equal(t, expected, result)
	})
}

// --- TriggerCronJob ---

func TestTriggerCronJob_AuthzCheck(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithRB(t, pdp)
		expected := &models.CronJobTriggerResponse{JobName: "job-1"}
		mockSvc.On("TriggerCronJob", mock.Anything, "ns-1", "rb-1", (*models.CronJobTriggerRequest)(nil)).
			Return(expected, nil)

		result, err := svc.TriggerCronJob(testutil.AuthzContext(), "ns-1", "rb-1", nil)
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"releasebinding:update", "releasebinding", "rb-1",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1", Component: "comp-1"})
		require.Equal(t, "ns-1/dev", pdp.Captured[0].Context.Resource.Environment)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.TriggerCronJob(testutil.AuthzContext(), "ns-1", "rb-1", nil)
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	// Args ride on the same update action as a plain trigger; no extra check is made.
	t.Run("args use the same update action", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newAuthzSvcWithRB(t, pdp)
		overrides := &models.CronJobTriggerRequest{Args: []string{"--mode", "backfill"}}
		expected := &models.CronJobTriggerResponse{JobName: "job-1"}
		mockSvc.On("TriggerCronJob", mock.Anything, "ns-1", "rb-1", overrides).Return(expected, nil)

		result, err := svc.TriggerCronJob(testutil.AuthzContext(), "ns-1", "rb-1", overrides)
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 1)
		require.Equal(t, "releasebinding:update", pdp.Captured[0].Action)
	})

	t.Run("passes the binding's release line", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		rb := testutil.NewReleaseBinding("ns-1", "proj-1", "comp-1", "dev", "comp-1-next-dev")
		rb.Spec.Owner.ReleaseLine = "next"
		mockSvc := mocks.NewMockService(t)
		svc := k8sresources.NewTestServiceWithAuthz(mockSvc, testutil.NewFakeClient(rb), pdp, testutil.TestLogger())
		mockSvc.On("TriggerCronJob", mock.Anything, "ns-1", "comp-1-next-dev", (*models.CronJobTriggerRequest)(nil)).
			Return(&models.CronJobTriggerResponse{JobName: "job-1"}, nil)

		_, err := svc.TriggerCronJob(testutil.AuthzContext(), "ns-1", "comp-1-next-dev", nil)
		require.NoError(t, err)
		require.Len(t, pdp.Captured, 1)
		require.Equal(t, "next", pdp.Captured[0].Context.Resource.ReleaseLine)
	})

	t.Run("release binding not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newAuthzSvcWithRB(t, pdp)

		_, err := svc.TriggerCronJob(testutil.AuthzContext(), "ns-1", "nonexistent", nil)
		require.ErrorIs(t, err, k8sresources.ErrReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})
}

// --- GetEndpointResourceTree / GetEndpointResourceEvents ---

func TestGetEndpointResourceTree_AuthzCheck(t *testing.T) {
	newSvc := func(t *testing.T, pdp *testutil.CapturingPDP) (*mocks.MockService, k8sresources.Service) {
		erb := testutil.NewEndpointReleaseBinding("ns-1", "proj-1", "ep-1", "dev", "ep-1-dev")
		mockSvc := mocks.NewMockService(t)
		return mockSvc, k8sresources.NewTestServiceWithAuthz(mockSvc, testutil.NewFakeClient(erb), pdp, testutil.TestLogger())
	}

	t.Run("checks endpointreleasebinding:view in the binding's environment", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newSvc(t, pdp)
		expected := &k8sresources.K8sResourceTreeResult{}
		mockSvc.On("GetEndpointResourceTree", mock.Anything, "ns-1", "ep-1-dev").Return(expected, nil)

		result, err := svc.GetEndpointResourceTree(testutil.AuthzContext(), "ns-1", "ep-1-dev")
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"endpointreleasebinding:view", "endpointreleasebinding", "ep-1-dev",
			authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1"})
		require.Equal(t, services.FormatDualScopedResourceName("ns-1", "dev", false),
			pdp.Captured[0].Context.Resource.Environment)
	})

	t.Run("denied", func(t *testing.T) {
		_, svc := newSvc(t, testutil.DenyPDP())

		_, err := svc.GetEndpointResourceTree(testutil.AuthzContext(), "ns-1", "ep-1-dev")
		require.ErrorIs(t, err, services.ErrForbidden)
		_, err = svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "ep-1-dev", "", "v1", "Service", "ep-1")
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	t.Run("not found skips authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		_, svc := newSvc(t, pdp)

		_, err := svc.GetEndpointResourceTree(testutil.AuthzContext(), "ns-1", "nonexistent")
		require.ErrorIs(t, err, k8sresources.ErrEndpointReleaseBindingNotFound)
		require.Empty(t, pdp.Captured)
	})
}

func TestGetEndpointResourceEvents_AuthzCheck(t *testing.T) {
	newSvc := func(t *testing.T, pdp authzcore.PDP) (*mocks.MockService, k8sresources.Service) {
		erb := testutil.NewEndpointReleaseBinding("ns-1", "proj-1", "ep-1", "dev", "ep-1-dev")
		mockSvc := mocks.NewMockService(t)
		return mockSvc, k8sresources.NewTestServiceWithAuthz(mockSvc, testutil.NewFakeClient(erb), pdp, testutil.TestLogger())
	}

	t.Run("checks endpointreleasebinding:view, then events:view on the endpoint", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc, svc := newSvc(t, pdp)
		expected := &models.ResourceEventsResponse{}
		mockSvc.On("GetEndpointResourceEvents", mock.Anything, "ns-1", "ep-1-dev", "", "v1", "Service", "ep-1").Return(expected, nil)

		result, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "ep-1-dev", "", "v1", "Service", "ep-1")
		require.NoError(t, err)
		require.Equal(t, expected, result)
		require.Len(t, pdp.Captured, 2)
		hierarchy := authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "proj-1"}
		testutil.RequireEvalRequest(t, pdp.Captured[0],
			"endpointreleasebinding:view", "endpointreleasebinding", "ep-1-dev", hierarchy)
		testutil.RequireEvalRequest(t, pdp.Captured[1], "events:view", "endpoint", "ep-1", hierarchy)
		require.Equal(t, "ns-1/dev", pdp.Captured[1].Context.Resource.Environment)
	})

	t.Run("denied without events:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"endpointreleasebinding:view"}}
		_, svc := newSvc(t, pdp)

		_, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "ep-1-dev", "", "v1", "Service", "ep-1")
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 2)
		require.Equal(t, "events:view", pdp.Captured[1].Action)
	})

	t.Run("denied without endpointreleasebinding:view", func(t *testing.T) {
		pdp := &actionPDP{allowed: []string{"events:view"}}
		_, svc := newSvc(t, pdp)

		_, err := svc.GetEndpointResourceEvents(testutil.AuthzContext(), "ns-1", "ep-1-dev", "", "v1", "Service", "ep-1")
		require.ErrorIs(t, err, services.ErrForbidden)
		require.Len(t, pdp.Captured, 1, "events:view is not checked once the binding is denied")
	})
}

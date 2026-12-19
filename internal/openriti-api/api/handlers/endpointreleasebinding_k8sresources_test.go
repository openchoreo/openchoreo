// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/openriti-api/models"
	svcpkg "github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/handlerservices"
	k8sresourcessvc "github.com/openriti-platform/openriti/internal/openriti-api/services/k8sresources"
	k8sresourcesmocks "github.com/openriti-platform/openriti/internal/openriti-api/services/k8sresources/mocks"
)

func newK8sResourcesHandler(svc *k8sresourcesmocks.MockService) *Handler {
	return &Handler{
		services: &handlerservices.Services{K8sResourcesService: svc},
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestGetEndpointReleaseBindingK8sResourceTreeHandler_MapsErrors(t *testing.T) {
	ctx := testContext()

	tests := []struct {
		name    string
		svcErr  error
		wantTyp any
	}{
		{"forbidden -> 403", svcpkg.ErrForbidden, gen.GetEndpointReleaseBindingK8sResourceTree403JSONResponse{}},
		{"endpointreleasebinding not found -> 404", k8sresourcessvc.ErrEndpointReleaseBindingNotFound, gen.GetEndpointReleaseBindingK8sResourceTree404JSONResponse{}},
		{"environment not found -> 404", k8sresourcessvc.ErrEnvironmentNotFound, gen.GetEndpointReleaseBindingK8sResourceTree404JSONResponse{}},
		{"other -> 500", errors.New("boom"), gen.GetEndpointReleaseBindingK8sResourceTree500JSONResponse{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := k8sresourcesmocks.NewMockService(t)
			svc.EXPECT().GetEndpointResourceTree(mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.svcErr)

			resp, err := newK8sResourcesHandler(svc).GetEndpointReleaseBindingK8sResourceTree(ctx,
				gen.GetEndpointReleaseBindingK8sResourceTreeRequestObject{
					NamespaceName:              "test-ns",
					EndpointReleaseBindingName: "erb-1",
				})
			require.NoError(t, err)
			assert.IsType(t, tt.wantTyp, resp)
		})
	}
}

func TestGetEndpointReleaseBindingK8sResourceTreeHandler_ConvertsReleases(t *testing.T) {
	ctx := testContext()

	rendered := &openritiv1alpha1.RenderedRelease{}
	rendered.Name = "rr-1"
	rendered.Spec.Owner = openritiv1alpha1.RenderedReleaseOwner{ProjectName: "proj-1", EndpointName: "ep-1"}

	svc := k8sresourcesmocks.NewMockService(t)
	svc.EXPECT().GetEndpointResourceTree(mock.Anything, "test-ns", "erb-1").Return(&k8sresourcessvc.K8sResourceTreeResult{
		RenderedReleases: []k8sresourcessvc.ReleaseResourceTree{{
			Name:        "rr-1",
			TargetPlane: "dataplane",
			Nodes:       []models.ResourceNode{{Kind: "HTTPRoute", Name: "ep-route"}},
			Release:     rendered,
		}},
	}, nil)

	resp, err := newK8sResourcesHandler(svc).GetEndpointReleaseBindingK8sResourceTree(ctx,
		gen.GetEndpointReleaseBindingK8sResourceTreeRequestObject{
			NamespaceName:              "test-ns",
			EndpointReleaseBindingName: "erb-1",
		})
	require.NoError(t, err)

	ok, isOK := resp.(gen.GetEndpointReleaseBindingK8sResourceTree200JSONResponse)
	require.True(t, isOK)
	require.Len(t, ok.RenderedReleases, 1)
	assert.Equal(t, "rr-1", ok.RenderedReleases[0].Name)
	require.Len(t, ok.RenderedReleases[0].Nodes, 1)
	assert.Equal(t, "HTTPRoute", ok.RenderedReleases[0].Nodes[0].Kind)
	require.NotNil(t, ok.RenderedReleases[0].RenderedRelease)
	require.NotNil(t, ok.RenderedReleases[0].RenderedRelease.Spec)
	owner := ok.RenderedReleases[0].RenderedRelease.Spec.Owner
	assert.Equal(t, "proj-1", owner.ProjectName)
	require.NotNil(t, owner.EndpointName, "the endpoint that owns the release survives the conversion")
	assert.Equal(t, "ep-1", *owner.EndpointName)
	assert.Nil(t, owner.ComponentName)
}

func TestGetEndpointReleaseBindingK8sResourceEventsHandler_DefaultsGroupToEmptyString(t *testing.T) {
	ctx := testContext()

	svc := k8sresourcesmocks.NewMockService(t)
	svc.EXPECT().GetEndpointResourceEvents(mock.Anything, "test-ns", "erb-1", "", "v1", "Service", "ep-svc").
		Return(&models.ResourceEventsResponse{Events: []models.ResourceEvent{{Reason: "Synced"}}}, nil)

	resp, err := newK8sResourcesHandler(svc).GetEndpointReleaseBindingK8sResourceEvents(ctx,
		gen.GetEndpointReleaseBindingK8sResourceEventsRequestObject{
			NamespaceName:              "test-ns",
			EndpointReleaseBindingName: "erb-1",
			Params: gen.GetEndpointReleaseBindingK8sResourceEventsParams{
				Version: "v1",
				Kind:    "Service",
				Name:    "ep-svc",
			},
		})
	require.NoError(t, err)

	ok, isOK := resp.(gen.GetEndpointReleaseBindingK8sResourceEvents200JSONResponse)
	require.True(t, isOK)
	require.Len(t, ok.Events, 1)
	assert.Equal(t, "Synced", ok.Events[0].Reason)
}

func TestGetEndpointReleaseBindingK8sResourceEventsHandler_MapsErrors(t *testing.T) {
	ctx := testContext()

	tests := []struct {
		name    string
		svcErr  error
		wantTyp any
	}{
		{"forbidden -> 403", svcpkg.ErrForbidden, gen.GetEndpointReleaseBindingK8sResourceEvents403JSONResponse{}},
		{"endpointreleasebinding not found -> 404", k8sresourcessvc.ErrEndpointReleaseBindingNotFound, gen.GetEndpointReleaseBindingK8sResourceEvents404JSONResponse{}},
		{"environment not found -> 404", k8sresourcessvc.ErrEnvironmentNotFound, gen.GetEndpointReleaseBindingK8sResourceEvents404JSONResponse{}},
		{"resource not found -> 404", k8sresourcessvc.ErrResourceNotFound, gen.GetEndpointReleaseBindingK8sResourceEvents404JSONResponse{}},
		{"incomplete tree -> 500", k8sresourcessvc.ErrResourceTreeIncomplete, gen.GetEndpointReleaseBindingK8sResourceEvents500JSONResponse{}},
		{"ambiguous match -> 500", k8sresourcessvc.ErrResourceMatchAmbiguous, gen.GetEndpointReleaseBindingK8sResourceEvents500JSONResponse{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := k8sresourcesmocks.NewMockService(t)
			svc.EXPECT().GetEndpointResourceEvents(mock.Anything, mock.Anything, mock.Anything,
				mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.svcErr)

			resp, err := newK8sResourcesHandler(svc).GetEndpointReleaseBindingK8sResourceEvents(ctx,
				gen.GetEndpointReleaseBindingK8sResourceEventsRequestObject{
					NamespaceName:              "test-ns",
					EndpointReleaseBindingName: "erb-1",
					Params: gen.GetEndpointReleaseBindingK8sResourceEventsParams{
						Version: "v1",
						Kind:    "Service",
						Name:    "ep-svc",
					},
				})
			require.NoError(t, err)
			assert.IsType(t, tt.wantTyp, resp)
		})
	}
}

// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package k8sresources

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// testEndpointReleaseBinding creates an EndpointReleaseBinding fixture with an
// owner ref UID for matching.
func testEndpointReleaseBinding() *openchoreov1alpha1.EndpointReleaseBinding {
	return &openchoreov1alpha1.EndpointReleaseBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "erb-1",
			Namespace: testNamespace,
			UID:       "erb-1-uid",
		},
		Spec: openchoreov1alpha1.EndpointReleaseBindingSpec{
			Owner: openchoreov1alpha1.EndpointReleaseBindingOwner{
				ProjectName:  "proj-1",
				EndpointName: "ep-1",
			},
			Environment: "dev",
		},
	}
}

// testEndpointRenderedRelease creates a data-plane RenderedRelease controlled by
// the given EndpointReleaseBinding.
func testEndpointRenderedRelease(erb *openchoreov1alpha1.EndpointReleaseBinding,
	resources []openchoreov1alpha1.RenderedManifestStatus) *openchoreov1alpha1.RenderedRelease {
	return &openchoreov1alpha1.RenderedRelease{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "erb-rr-1",
			Namespace: testNamespace,
			OwnerReferences: []metav1.OwnerReference{
				{
					APIVersion: "openchoreo.dev/v1alpha1",
					Kind:       "EndpointReleaseBinding",
					Name:       erb.Name,
					UID:        erb.UID,
					Controller: boolPtr(true),
				},
			},
		},
		Spec: openchoreov1alpha1.RenderedReleaseSpec{
			Owner: openchoreov1alpha1.RenderedReleaseOwner{
				ProjectName: erb.Spec.Owner.ProjectName,
			},
			EnvironmentName: erb.Spec.Environment,
			TargetPlane:     planeTypeDataPlane,
		},
		Status: openchoreov1alpha1.RenderedReleaseStatus{
			Resources: resources,
		},
	}
}

func TestResolveEndpointReleaseContexts(t *testing.T) {
	t.Run("endpoint release binding not found", func(t *testing.T) {
		svc := &k8sResourcesService{k8sClient: newFakeClient(), rules: testRules(), logger: testLogger()}

		_, _, err := svc.resolveEndpointReleaseContexts(context.Background(), testNamespace, "nonexistent")
		require.ErrorIs(t, err, ErrEndpointReleaseBindingNotFound)
	})

	t.Run("only releases the binding controls", func(t *testing.T) {
		erb := testEndpointReleaseBinding()
		owned := testEndpointRenderedRelease(erb, []openchoreov1alpha1.RenderedManifestStatus{
			{ID: "svc", Version: "v1", Kind: "Service", Name: "ep-svc", Namespace: "dp-ns"},
		})
		// A component's release in the same namespace must not be picked up.
		other := testRenderedRelease(testReleaseBinding(), planeTypeDataPlane, nil)
		fc := newFakeClient(erb, owned, other, testEnvironment(), testDataPlane("default"))
		svc := &k8sResourcesService{k8sClient: fc, rules: testRules(), logger: testLogger()}

		contexts, dropped, err := svc.resolveEndpointReleaseContexts(context.Background(), testNamespace, "erb-1")
		require.NoError(t, err)
		require.Empty(t, dropped)
		require.Len(t, contexts, 1)
		assert.Equal(t, "erb-rr-1", contexts[0].release.Name)
		assert.Equal(t, "default-id", contexts[0].plane.planeID)
		assert.Equal(t, "dp-ns", contexts[0].namespace)
	})

	t.Run("environment not found", func(t *testing.T) {
		erb := testEndpointReleaseBinding()
		rr := testEndpointRenderedRelease(erb, []openchoreov1alpha1.RenderedManifestStatus{
			{ID: "svc", Version: "v1", Kind: "Service", Name: "ep-svc", Namespace: "dp-ns"},
		})
		svc := &k8sResourcesService{k8sClient: newFakeClient(erb, rr), rules: testRules(), logger: testLogger()}

		_, _, err := svc.resolveEndpointReleaseContexts(context.Background(), testNamespace, "erb-1")
		require.ErrorIs(t, err, ErrEnvironmentNotFound)
	})
}

func TestGetEndpointResourceTree(t *testing.T) {
	t.Run("nil gateway client returns error", func(t *testing.T) {
		svc := newTestService(newFakeClient(), nil)

		_, err := svc.GetEndpointResourceTree(context.Background(), testNamespace, "erb-1")
		require.ErrorContains(t, err, "gateway client is not configured")
	})

	t.Run("endpoint release binding not found", func(t *testing.T) {
		gc := testGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {})
		svc := newTestService(newFakeClient(), gc)

		_, err := svc.GetEndpointResourceTree(context.Background(), testNamespace, "nonexistent")
		require.ErrorIs(t, err, ErrEndpointReleaseBindingNotFound)
	})

	t.Run("empty tree when no owned releases", func(t *testing.T) {
		gc := testGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {})
		fc := newFakeClient(testEndpointReleaseBinding(), testEnvironment(), testDataPlane("default"))
		svc := newTestService(fc, gc)

		result, err := svc.GetEndpointResourceTree(context.Background(), testNamespace, "erb-1")
		require.NoError(t, err)
		assert.Empty(t, result.RenderedReleases)
	})

	t.Run("success returns resource tree with nodes", func(t *testing.T) {
		erb := testEndpointReleaseBinding()
		rr := testEndpointRenderedRelease(erb, []openchoreov1alpha1.RenderedManifestStatus{
			{ID: "svc", Version: "v1", Kind: "Service", Name: "ep-svc", Namespace: "dp-ns"},
		})
		fc := newFakeClient(erb, rr, testEnvironment(), testDataPlane("default"))
		svcObj := k8sObject("v1", "Service", "dp-ns", "ep-svc", "svc-uid-1")
		gc := testGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(jsonMarshal(t, svcObj))
		})
		svc := newTestService(fc, gc)

		result, err := svc.GetEndpointResourceTree(context.Background(), testNamespace, "erb-1")
		require.NoError(t, err)
		require.Len(t, result.RenderedReleases, 1)
		assert.Equal(t, "erb-rr-1", result.RenderedReleases[0].Name)
		require.Len(t, result.RenderedReleases[0].Nodes, 1)
		assert.Equal(t, "Service", result.RenderedReleases[0].Nodes[0].Kind)
		assert.Equal(t, "ep-svc", result.RenderedReleases[0].Nodes[0].Name)
	})
}

func TestGetEndpointResourceEvents(t *testing.T) {
	t.Run("nil gateway client returns error", func(t *testing.T) {
		svc := newTestService(newFakeClient(), nil)

		_, err := svc.GetEndpointResourceEvents(context.Background(), testNamespace, "erb-1", "", "v1", "Service", "ep-svc")
		require.ErrorContains(t, err, "gateway client is not configured")
	})

	t.Run("endpoint release binding not found", func(t *testing.T) {
		gc := testGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {})
		svc := newTestService(newFakeClient(), gc)

		_, err := svc.GetEndpointResourceEvents(context.Background(), testNamespace, "nonexistent", "", "v1", "Service", "ep-svc")
		require.ErrorIs(t, err, ErrEndpointReleaseBindingNotFound)
	})

	t.Run("success returns events", func(t *testing.T) {
		erb := testEndpointReleaseBinding()
		rr := testEndpointRenderedRelease(erb, []openchoreov1alpha1.RenderedManifestStatus{
			{ID: "svc", Version: "v1", Kind: "Service", Name: "ep-svc", Namespace: "dp-ns"},
		})
		fc := newFakeClient(erb, rr, testEnvironment(), testDataPlane("default"))
		svcObj := k8sObject("v1", "Service", "dp-ns", "ep-svc", "svc-uid-1")
		eventList := k8sList(map[string]any{
			"type":    "Normal",
			"reason":  "Synced",
			"message": "route synced",
			"source":  map[string]any{"component": "gateway"},
		})
		var eventsPath string
		gc := testGatewayServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			if strings.Contains(r.URL.Path, "/events") {
				eventsPath = r.URL.Path
				_, _ = w.Write(jsonMarshal(t, eventList))
				return
			}
			_, _ = w.Write(jsonMarshal(t, svcObj))
		})
		svc := newTestService(fc, gc)

		result, err := svc.GetEndpointResourceEvents(context.Background(), testNamespace, "erb-1", "", "v1", "Service", "ep-svc")
		require.NoError(t, err)
		require.Len(t, result.Events, 1)
		assert.Equal(t, "Synced", result.Events[0].Reason)
		assert.Contains(t, eventsPath, "api/v1/namespaces/dp-ns/events")
	})
}

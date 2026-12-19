// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resource

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	authzcore "github.com/openriti-platform/openriti/internal/authz/core"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/resource/mocks"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/testutil"
)

const (
	authzNamespace = "ns-a"
	authzProject   = "proj-1"
)

func newAuthzSvc(pdp *testutil.CapturingPDP, internal Service) Service {
	return &resourceServiceWithAuthz{
		internal: internal,
		authz:    testutil.NewTestAuthzChecker(pdp),
	}
}

func projectHierarchy(resourceName string) authzcore.ResourceHierarchy {
	return authzcore.ResourceHierarchy{
		Namespace: authzNamespace,
		Project:   authzProject,
		Resource:  resourceName,
	}
}

func newResourceFixture(name string) *openritiv1alpha1.Resource {
	return &openritiv1alpha1.Resource{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: authzNamespace},
		Spec: openritiv1alpha1.ResourceSpec{
			Owner: openritiv1alpha1.ResourceOwner{ProjectName: authzProject},
			Type: openritiv1alpha1.ResourceTypeRef{
				Kind: openritiv1alpha1.ResourceTypeRefKindResourceType,
				Name: "postgres",
			},
		},
	}
}

func TestCreateResource_AuthzCheck(t *testing.T) {
	resource := newResourceFixture("my-r")

	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("CreateResource", mock.Anything, authzNamespace, resource).Return(resource, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		result, err := svc.CreateResource(testutil.AuthzContext(), authzNamespace, resource)
		require.NoError(t, err)
		require.Equal(t, resource, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "resource:create", "resource", "my-r", projectHierarchy("my-r"))
		require.Equal(t, "ns-a/postgres", pdp.Captured[0].Context.Resource.ResourceType)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		mockSvc := mocks.NewMockService(t)
		svc := newAuthzSvc(pdp, mockSvc)
		_, err := svc.CreateResource(testutil.AuthzContext(), authzNamespace, resource)
		require.ErrorIs(t, err, services.ErrForbidden)
	})
}

func TestUpdateResource_AuthzCheck(t *testing.T) {
	resource := newResourceFixture("my-r")

	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("UpdateResource", mock.Anything, authzNamespace, resource).Return(resource, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		result, err := svc.UpdateResource(testutil.AuthzContext(), authzNamespace, resource)
		require.NoError(t, err)
		require.Equal(t, resource, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "resource:update", "resource", "my-r", projectHierarchy("my-r"))
		require.Equal(t, "ns-a/postgres", pdp.Captured[0].Context.Resource.ResourceType)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		mockSvc := mocks.NewMockService(t)
		svc := newAuthzSvc(pdp, mockSvc)
		_, err := svc.UpdateResource(testutil.AuthzContext(), authzNamespace, resource)
		require.ErrorIs(t, err, services.ErrForbidden)
	})
}

func TestGetResource_AuthzCheck(t *testing.T) {
	resource := newResourceFixture("my-r")

	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetResource", mock.Anything, authzNamespace, "my-r").Return(resource, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		result, err := svc.GetResource(testutil.AuthzContext(), authzNamespace, "my-r")
		require.NoError(t, err)
		require.Equal(t, resource, result)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "resource:view", "resource", "my-r", projectHierarchy("my-r"))
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetResource", mock.Anything, authzNamespace, "my-r").Return(resource, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		_, err := svc.GetResource(testutil.AuthzContext(), authzNamespace, "my-r")
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	t.Run("not found bypasses authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetResource", mock.Anything, authzNamespace, "missing").Return(nil, ErrResourceNotFound)
		svc := newAuthzSvc(pdp, mockSvc)
		_, err := svc.GetResource(testutil.AuthzContext(), authzNamespace, "missing")
		require.ErrorIs(t, err, ErrResourceNotFound)
		require.Len(t, pdp.Captured, 0, "PDP should not be queried when resource is not found")
	})
}

func TestDeleteResource_AuthzCheck(t *testing.T) {
	resource := newResourceFixture("my-r")

	t.Run("allowed", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetResource", mock.Anything, authzNamespace, "my-r").Return(resource, nil)
		mockSvc.On("DeleteResource", mock.Anything, authzNamespace, "my-r").Return(nil)
		svc := newAuthzSvc(pdp, mockSvc)
		err := svc.DeleteResource(testutil.AuthzContext(), authzNamespace, "my-r")
		require.NoError(t, err)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "resource:delete", "resource", "my-r", projectHierarchy("my-r"))
		require.Equal(t, "ns-a/postgres", pdp.Captured[0].Context.Resource.ResourceType)
	})

	t.Run("denied", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetResource", mock.Anything, authzNamespace, "my-r").Return(resource, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		err := svc.DeleteResource(testutil.AuthzContext(), authzNamespace, "my-r")
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	t.Run("not found bypasses authz", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetResource", mock.Anything, authzNamespace, "missing").Return(nil, ErrResourceNotFound)
		svc := newAuthzSvc(pdp, mockSvc)
		err := svc.DeleteResource(testutil.AuthzContext(), authzNamespace, "missing")
		require.ErrorIs(t, err, ErrResourceNotFound)
		require.Len(t, pdp.Captured, 0)
	})
}

func TestListResources_AuthzCheck(t *testing.T) {
	items := []openritiv1alpha1.Resource{
		*newResourceFixture("r-1"),
		*newResourceFixture("r-2"),
	}

	t.Run("all allowed — per-item check request fields", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("ListResources", mock.Anything, authzNamespace, "", mock.Anything).Return(&services.ListResult[openritiv1alpha1.Resource]{Items: items}, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		result, err := svc.ListResources(testutil.AuthzContext(), authzNamespace, "", services.ListOptions{Limit: 10})
		require.NoError(t, err)
		require.Len(t, result.Items, 2)
		require.Len(t, pdp.Captured, 2)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "resource:view", "resource", "r-1", projectHierarchy("r-1"))
		testutil.RequireEvalRequest(t, pdp.Captured[1], "resource:view", "resource", "r-2", projectHierarchy("r-2"))
	})

	t.Run("all denied — empty result", func(t *testing.T) {
		pdp := testutil.DenyPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("ListResources", mock.Anything, authzNamespace, "", mock.Anything).Return(&services.ListResult[openritiv1alpha1.Resource]{Items: items}, nil)
		svc := newAuthzSvc(pdp, mockSvc)
		result, err := svc.ListResources(testutil.AuthzContext(), authzNamespace, "", services.ListOptions{Limit: 10})
		require.NoError(t, err)
		require.Empty(t, result.Items)
	})
}

func TestFormatResourceTypeAttr(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		ref       openritiv1alpha1.ResourceTypeRef
		want      string
	}{
		{
			name:      "namespace-scoped ResourceType is prefixed with namespace",
			namespace: "ns-1",
			ref:       openritiv1alpha1.ResourceTypeRef{Kind: openritiv1alpha1.ResourceTypeRefKindResourceType, Name: "postgres"},
			want:      "ns-1/postgres",
		},
		{
			name:      "empty kind defaults to namespace-scoped (matches CRD default)",
			namespace: "ns-1",
			ref:       openritiv1alpha1.ResourceTypeRef{Name: "postgres"},
			want:      "ns-1/postgres",
		},
		{
			name:      "ClusterResourceType is not namespace-prefixed",
			namespace: "ns-1",
			ref:       openritiv1alpha1.ResourceTypeRef{Kind: openritiv1alpha1.ResourceTypeRefKindClusterResourceType, Name: "postgres"},
			want:      "postgres",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, formatResourceTypeAttr(tt.namespace, tt.ref))
		})
	}
}

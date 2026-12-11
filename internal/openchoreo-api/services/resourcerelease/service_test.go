// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package resourcerelease

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/localdevaddresses"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/testutil"
)

const (
	testNamespace    = "test-ns"
	testProjectName  = "test-project"
	testResourceName = "test-r"
	testReleaseName  = "test-r-abc123"
)

func newService(t *testing.T, objs ...client.Object) Service {
	t.Helper()
	return NewService(testutil.NewFakeClient(objs...), testutil.TestLogger())
}

func TestListResourceReleases(t *testing.T) {
	ctx := context.Background()

	t.Run("all without resource filter", func(t *testing.T) {
		rr1 := testutil.NewResourceRelease(testNamespace, testProjectName, "r-a", "rel-1")
		rr2 := testutil.NewResourceRelease(testNamespace, testProjectName, "r-b", "rel-2")
		svc := newService(t, rr1, rr2)

		result, err := svc.ListResourceReleases(ctx, testNamespace, "", services.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 2)
		for _, item := range result.Items {
			assert.Equal(t, resourceReleaseTypeMeta, item.TypeMeta)
		}
	})

	t.Run("with resource filter", func(t *testing.T) {
		rr1 := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, "rel-1")
		rr2 := testutil.NewResourceRelease(testNamespace, testProjectName, "other-r", "rel-2")
		svc := newService(t, rr1, rr2)

		result, err := svc.ListResourceReleases(ctx, testNamespace, testResourceName, services.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, testResourceName, result.Items[0].Spec.Owner.ResourceName)
	})

	t.Run("filtered path with limit", func(t *testing.T) {
		objs := make([]client.Object, 0, 5)
		for i := range 5 {
			rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, fmt.Sprintf("rel-%d", i))
			objs = append(objs, rr)
		}
		svc := newService(t, objs...)

		result, err := svc.ListResourceReleases(ctx, testNamespace, testResourceName, services.ListOptions{Limit: 2})
		require.NoError(t, err)
		assert.LessOrEqual(t, len(result.Items), 2)
	})

	t.Run("empty list", func(t *testing.T) {
		svc := newService(t)

		result, err := svc.ListResourceReleases(ctx, testNamespace, "", services.ListOptions{})
		require.NoError(t, err)
		assert.Empty(t, result.Items)
	})

	t.Run("invalid label selector", func(t *testing.T) {
		svc := newService(t)

		_, err := svc.ListResourceReleases(ctx, testNamespace, "", services.ListOptions{LabelSelector: "===invalid"})
		require.Error(t, err)
		var validationErr *services.ValidationError
		assert.ErrorAs(t, err, &validationErr)
	})

	t.Run("namespace isolation", func(t *testing.T) {
		rrInNs := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, "rel-in")
		rrOtherNs := testutil.NewResourceRelease("other-ns", testProjectName, testResourceName, "rel-out")
		svc := newService(t, rrInNs, rrOtherNs)

		result, err := svc.ListResourceReleases(ctx, testNamespace, "", services.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, "rel-in", result.Items[0].Name)
	})
}

func TestGetResourceRelease(t *testing.T) {
	ctx := context.Background()

	t.Run("found", func(t *testing.T) {
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		svc := newService(t, rr)

		result, err := svc.GetResourceRelease(ctx, testNamespace, testReleaseName)
		require.NoError(t, err)
		assert.Equal(t, resourceReleaseTypeMeta, result.TypeMeta)
		assert.Equal(t, testReleaseName, result.Name)
	})

	t.Run("not found", func(t *testing.T) {
		svc := newService(t)

		_, err := svc.GetResourceRelease(ctx, testNamespace, "nonexistent")
		require.ErrorIs(t, err, ErrResourceReleaseNotFound)
	})
}

func TestCreateResourceRelease(t *testing.T) {
	ctx := context.Background()

	// liveResource seeds the Resource and its ResourceType; the default fixtures make the
	// NewResourceRelease snapshot match what the Resource controller would cut.
	liveResource := func() []client.Object {
		return []client.Object{
			testutil.NewResource(testNamespace, testProjectName, testResourceName),
			testutil.NewResourceType(testNamespace, "mysql"),
		}
	}

	t.Run("success", func(t *testing.T) {
		svc := newService(t, liveResource()...)
		// Use the same fixture the controller-cut release would produce — fully populated
		// ResourceType.Spec — to keep the asserted shape consistent with runtime behavior.
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		// Clear the Namespace so we can assert the service applies it.
		rr.Namespace = ""

		result, err := svc.CreateResourceRelease(ctx, testNamespace, rr)
		require.NoError(t, err)
		assert.Equal(t, resourceReleaseTypeMeta, result.TypeMeta)
		assert.Equal(t, testNamespace, result.Namespace)
		assert.Equal(t, openchoreov1alpha1.ResourceReleaseStatus{}, result.Status)
	})

	t.Run("mismatched resource type spec is rejected", func(t *testing.T) {
		svc := newService(t, liveResource()...)
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		rr.Spec.ResourceType.Spec = openchoreov1alpha1.ResourceTypeSpec{
			Resources: []openchoreov1alpha1.ResourceTypeManifest{{
				ID:       "mismatch",
				Template: &runtime.RawExtension{Raw: []byte(`{"apiVersion":"v1","kind":"ConfigMap","data":{"key":"value"}}`)},
			}},
		}
		_, err := svc.CreateResourceRelease(ctx, testNamespace, rr)
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
	})

	t.Run("mismatched resource type name is rejected", func(t *testing.T) {
		svc := newService(t, liveResource()...)
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		rr.Spec.ResourceType.Name = "mismatch"
		_, err := svc.CreateResourceRelease(ctx, testNamespace, rr)
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
	})

	const liveAddresses = "database=outputs.host:outputs.port"
	annotatedLiveResource := func() []client.Object {
		rt := testutil.NewResourceType(testNamespace, "mysql")
		rt.Annotations = map[string]string{localdevaddresses.AnnotationKey: liveAddresses}
		return []client.Object{testutil.NewResource(testNamespace, testProjectName, testResourceName), rt}
	}
	createAndGet := func(t *testing.T, objs []client.Object, rr *openchoreov1alpha1.ResourceRelease) *openchoreov1alpha1.ResourceRelease {
		t.Helper()
		c := testutil.NewFakeClient(objs...)
		_, err := NewService(c, testutil.TestLogger()).CreateResourceRelease(ctx, testNamespace, rr)
		require.NoError(t, err)
		stored := &openchoreov1alpha1.ResourceRelease{}
		require.NoError(t, c.Get(ctx, client.ObjectKey{Name: testReleaseName, Namespace: testNamespace}, stored))
		return stored
	}

	t.Run("local-dev-addresses annotation differing from the type is replaced with the type's value", func(t *testing.T) {
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		rr.Annotations = map[string]string{
			localdevaddresses.AnnotationKey: "cache=outputs.host:outputs.port",
			"example.com/note":              "kept",
		}
		stored := createAndGet(t, annotatedLiveResource(), rr)
		assert.Equal(t, liveAddresses, stored.Annotations[localdevaddresses.AnnotationKey])
		assert.Equal(t, "kept", stored.Annotations["example.com/note"])
	})

	t.Run("local-dev-addresses annotation is removed when the type has none", func(t *testing.T) {
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		rr.Annotations = map[string]string{localdevaddresses.AnnotationKey: liveAddresses}
		stored := createAndGet(t, liveResource(), rr)
		assert.NotContains(t, stored.Annotations, localdevaddresses.AnnotationKey)
	})

	t.Run("local-dev-addresses annotation is set from the type when omitted", func(t *testing.T) {
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		stored := createAndGet(t, annotatedLiveResource(), rr)
		assert.Equal(t, liveAddresses, stored.Annotations[localdevaddresses.AnnotationKey])
	})

	t.Run("local-dev-addresses annotation is set from a cluster resource type when omitted", func(t *testing.T) {
		crt := testutil.NewClusterResourceType("mysql-cluster")
		crt.Annotations = map[string]string{localdevaddresses.AnnotationKey: liveAddresses}
		res := testutil.NewResource(testNamespace, testProjectName, testResourceName)
		res.Spec.Type = openchoreov1alpha1.ResourceTypeRef{
			Kind: openchoreov1alpha1.ResourceTypeRefKindClusterResourceType,
			Name: "mysql-cluster",
		}
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		rr.Spec.ResourceType = openchoreov1alpha1.ResourceReleaseResourceType{
			Kind: openchoreov1alpha1.ResourceTypeRefKindClusterResourceType,
			Name: "mysql-cluster",
			Spec: openchoreov1alpha1.ResourceTypeSpec(crt.Spec),
		}
		stored := createAndGet(t, []client.Object{res, crt}, rr)
		assert.Equal(t, liveAddresses, stored.Annotations[localdevaddresses.AnnotationKey])
	})

	t.Run("resource referenced by the release does not exist", func(t *testing.T) {
		svc := newService(t, testutil.NewResourceType(testNamespace, "mysql"))
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, "ghost", testReleaseName)
		_, err := svc.CreateResourceRelease(ctx, testNamespace, rr)
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
	})

	t.Run("nil input", func(t *testing.T) {
		svc := newService(t)

		_, err := svc.CreateResourceRelease(ctx, testNamespace, nil)
		require.ErrorIs(t, err, ErrResourceReleaseNil)
	})

	t.Run("already exists", func(t *testing.T) {
		existing := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		svc := newService(t, existing)
		dup := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)

		_, err := svc.CreateResourceRelease(ctx, testNamespace, dup)
		require.ErrorIs(t, err, ErrResourceReleaseAlreadyExists)
	})
}

func TestDeleteResourceRelease(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		rr := testutil.NewResourceRelease(testNamespace, testProjectName, testResourceName, testReleaseName)
		svc := newService(t, rr)

		err := svc.DeleteResourceRelease(ctx, testNamespace, testReleaseName)
		require.NoError(t, err)

		_, err = svc.GetResourceRelease(ctx, testNamespace, testReleaseName)
		require.ErrorIs(t, err, ErrResourceReleaseNotFound)
	})

	t.Run("not found", func(t *testing.T) {
		svc := newService(t)

		err := svc.DeleteResourceRelease(ctx, testNamespace, "nonexistent")
		require.ErrorIs(t, err, ErrResourceReleaseNotFound)
	})
}

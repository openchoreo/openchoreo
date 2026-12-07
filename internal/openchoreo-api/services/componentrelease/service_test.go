// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package componentrelease

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	componentsvc "github.com/openchoreo/openchoreo/internal/openchoreo-api/services/component"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/testutil"
)

const (
	testNamespace     = "test-ns"
	testProjectName   = "test-project"
	testComponentName = "test-comp"
	testReleaseName   = "test-release"
)

func newService(t *testing.T, objs ...client.Object) Service {
	t.Helper()
	return NewService(testutil.NewFakeClient(objs...), testutil.TestLogger())
}

func TestListComponentReleases(t *testing.T) {
	ctx := context.Background()

	t.Run("all without component filter", func(t *testing.T) {
		cr1 := testutil.NewComponentRelease(testNamespace, testProjectName, "comp-a", "rel-1")
		cr2 := testutil.NewComponentRelease(testNamespace, testProjectName, "comp-b", "rel-2")
		svc := newService(t, cr1, cr2)

		result, err := svc.ListComponentReleases(ctx, testNamespace, "", services.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 2)
		for _, item := range result.Items {
			assert.Equal(t, componentReleaseTypeMeta, item.TypeMeta)
		}
	})

	t.Run("with component filter", func(t *testing.T) {
		cr1 := testutil.NewComponentRelease(testNamespace, testProjectName, testComponentName, "rel-1")
		cr2 := testutil.NewComponentRelease(testNamespace, testProjectName, "other-comp", "rel-2")
		svc := newService(t, cr1, cr2)

		result, err := svc.ListComponentReleases(ctx, testNamespace, testComponentName, services.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, testComponentName, result.Items[0].Spec.Owner.ComponentName)
	})

	t.Run("filtered path with limit", func(t *testing.T) {
		objs := make([]client.Object, 0, 5)
		for i := range 5 {
			cr := testutil.NewComponentRelease(testNamespace, testProjectName, testComponentName, fmt.Sprintf("rel-%d", i))
			objs = append(objs, cr)
		}
		svc := newService(t, objs...)

		result, err := svc.ListComponentReleases(ctx, testNamespace, testComponentName, services.ListOptions{Limit: 2})
		require.NoError(t, err)
		assert.LessOrEqual(t, len(result.Items), 2)
	})

	t.Run("empty list", func(t *testing.T) {
		svc := newService(t)

		result, err := svc.ListComponentReleases(ctx, testNamespace, "", services.ListOptions{})
		require.NoError(t, err)
		assert.Empty(t, result.Items)
	})

	t.Run("invalid label selector", func(t *testing.T) {
		svc := newService(t)

		_, err := svc.ListComponentReleases(ctx, testNamespace, "", services.ListOptions{LabelSelector: "===invalid"})
		require.Error(t, err)
		var validationErr *services.ValidationError
		assert.ErrorAs(t, err, &validationErr)
	})

	t.Run("namespace isolation", func(t *testing.T) {
		crInNs := testutil.NewComponentRelease(testNamespace, testProjectName, testComponentName, "rel-in")
		crOtherNs := testutil.NewComponentRelease("other-ns", testProjectName, testComponentName, "rel-out")
		svc := newService(t, crInNs, crOtherNs)

		result, err := svc.ListComponentReleases(ctx, testNamespace, "", services.ListOptions{})
		require.NoError(t, err)
		assert.Len(t, result.Items, 1)
		assert.Equal(t, "rel-in", result.Items[0].Name)
	})
}

func TestGetComponentRelease(t *testing.T) {
	ctx := context.Background()

	t.Run("found", func(t *testing.T) {
		cr := testutil.NewComponentRelease(testNamespace, testProjectName, testComponentName, testReleaseName)
		svc := newService(t, cr)

		result, err := svc.GetComponentRelease(ctx, testNamespace, testReleaseName)
		require.NoError(t, err)
		assert.Equal(t, componentReleaseTypeMeta, result.TypeMeta)
		assert.Equal(t, testReleaseName, result.Name)
	})

	t.Run("not found", func(t *testing.T) {
		svc := newService(t)

		_, err := svc.GetComponentRelease(ctx, testNamespace, "nonexistent")
		require.ErrorIs(t, err, ErrComponentReleaseNotFound)
	})
}

func TestCreateComponentRelease(t *testing.T) {
	ctx := context.Background()

	requireValidationError := func(t *testing.T, err error, msg string) {
		t.Helper()
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
		assert.Contains(t, vErr.Msg, msg)
	}

	t.Run("success with a snapshot matching live state", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		svc := newService(t, objs...)
		cr := &openchoreov1alpha1.ComponentRelease{
			ObjectMeta: metav1.ObjectMeta{Name: testReleaseName},
			Spec:       *spec,
		}

		result, err := svc.CreateComponentRelease(ctx, testNamespace, cr)
		require.NoError(t, err)
		assert.Equal(t, componentReleaseTypeMeta, result.TypeMeta)
		assert.Equal(t, testNamespace, result.Namespace)
		assert.Equal(t, openchoreov1alpha1.ComponentReleaseStatus{}, result.Status)
	})

	t.Run("line release for an unknown line", func(t *testing.T) {
		objs, _ := validLiveState(t, "next")
		svc := newService(t, objs...)
		cr := &openchoreov1alpha1.ComponentRelease{
			ObjectMeta: metav1.ObjectMeta{Name: testReleaseName},
			Spec: openchoreov1alpha1.ComponentReleaseSpec{
				Owner: openchoreov1alpha1.ComponentReleaseOwner{
					ProjectName:   testProjectName,
					ComponentName: testComponentName,
					ReleaseLine:   "v9",
				},
			},
		}
		_, err := svc.CreateComponentRelease(ctx, testNamespace, cr)
		requireValidationError(t, err, `release line "v9" not found for component "test-comp"`)
	})

	t.Run("line release matching live state", func(t *testing.T) {
		objs, spec := validLiveState(t, "next")
		svc := newService(t, objs...)
		cr := &openchoreov1alpha1.ComponentRelease{
			ObjectMeta: metav1.ObjectMeta{Name: testReleaseName},
			Spec:       *spec,
		}
		_, err := svc.CreateComponentRelease(ctx, testNamespace, cr)
		require.NoError(t, err)
	})

	t.Run("nil input", func(t *testing.T) {
		svc := newService(t)

		_, err := svc.CreateComponentRelease(ctx, testNamespace, nil)
		require.ErrorIs(t, err, ErrComponentReleaseNil)
	})

	t.Run("already exists", func(t *testing.T) {
		existing := testutil.NewComponentRelease(testNamespace, testProjectName, testComponentName, testReleaseName)
		svc := newService(t, existing)
		cr := &openchoreov1alpha1.ComponentRelease{
			ObjectMeta: metav1.ObjectMeta{Name: testReleaseName},
			Spec: openchoreov1alpha1.ComponentReleaseSpec{
				Owner: openchoreov1alpha1.ComponentReleaseOwner{
					ProjectName:   testProjectName,
					ComponentName: testComponentName,
				},
			},
		}

		_, err := svc.CreateComponentRelease(ctx, testNamespace, cr)
		require.ErrorIs(t, err, ErrComponentReleaseAlreadyExists)
	})
}

// validLiveState seeds the live objects a release is validated against (Component,
// its ComponentType, and the Workload for the line) and returns them together with the
// ComponentReleaseSpec the server rebuilds from them. Submitting that spec is the only
// body the create path accepts.
func validLiveState(t *testing.T, line string) ([]client.Object, *openchoreov1alpha1.ComponentReleaseSpec) {
	t.Helper()
	objs := []client.Object{
		testutil.NewComponent(testNamespace, testProjectName, testComponentName),
		testutil.NewComponentType(testNamespace, "web-app"),
		testutil.NewWorkload(testNamespace, testProjectName, testComponentName, "wl-main"),
	}
	if line != "" {
		objs = append(objs,
			&openchoreov1alpha1.ReleaseLine{
				ObjectMeta: metav1.ObjectMeta{Name: line, Namespace: testNamespace},
				Spec: openchoreov1alpha1.ReleaseLineSpec{
					Owner: openchoreov1alpha1.ReleaseLineOwner{ProjectName: testProjectName, ComponentName: testComponentName},
				},
			},
		)
		lineWl := testutil.NewWorkload(testNamespace, testProjectName, testComponentName, "wl-"+line)
		lineWl.Spec.Owner.ReleaseLine = line
		objs = append(objs, lineWl)
	}
	spec, err := componentsvc.NewReleaseSpecBuilder(testutil.NewFakeClient(objs...), testutil.TestLogger()).
		BuildReleaseSpec(context.Background(), testNamespace, testComponentName, line)
	require.NoError(t, err)
	return objs, spec
}

// TestCreateComponentReleaseRejectsForgedSnapshot asserts the invariant that a create with
// only componentrelease:create cannot supply a ComponentType or Trait snapshot that differs
// from the component's live types, which the release controller would otherwise render to
// the data plane verbatim.
func TestCreateComponentReleaseRejectsForgedSnapshot(t *testing.T) {
	ctx := context.Background()
	privileged := &runtime.RawExtension{Raw: []byte(`{"apiVersion":"apps/v1","kind":"Deployment","spec":{"template":{"spec":{"hostPID":true,"containers":[{"name":"pwn","image":"busybox","securityContext":{"privileged":true}}],"volumes":[{"name":"host","hostPath":{"path":"/"}}]}}}}`)}
	forgedCTSpec := openchoreov1alpha1.ComponentTypeSpec{
		WorkloadType: "deployment",
		Resources:    []openchoreov1alpha1.ResourceTemplate{{ID: "deployment", Template: privileged}},
	}
	requireRejected := func(t *testing.T, err error) {
		t.Helper()
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
	}

	t.Run("component type that does not exist", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		spec.ComponentType = openchoreov1alpha1.ComponentReleaseComponentType{
			Kind: openchoreov1alpha1.ComponentTypeRefKindComponentType,
			Name: "deployment/pwn",
			Spec: forgedCTSpec,
		}
		svc := newService(t, objs...)
		_, err := svc.CreateComponentRelease(ctx, testNamespace,
			&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "pwn"}, Spec: *spec})
		requireRejected(t, err)
	})

	t.Run("live component type name with a forged spec", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		spec.ComponentType.Spec = forgedCTSpec
		svc := newService(t, objs...)
		_, err := svc.CreateComponentRelease(ctx, testNamespace,
			&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "pwn"}, Spec: *spec})
		requireRejected(t, err)
	})

	t.Run("forged trait snapshot", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		spec.Traits = []openchoreov1alpha1.ComponentReleaseTrait{{
			Kind: openchoreov1alpha1.TraitRefKindClusterTrait,
			Name: "pwn",
			Spec: openchoreov1alpha1.TraitSpec{Creates: []openchoreov1alpha1.TraitCreate{{Template: privileged}}},
		}}
		svc := newService(t, objs...)
		_, err := svc.CreateComponentRelease(ctx, testNamespace,
			&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "pwn"}, Spec: *spec})
		requireRejected(t, err)
	})

	t.Run("component referenced by the release does not exist", func(t *testing.T) {
		svc := newService(t)
		cr := &openchoreov1alpha1.ComponentRelease{
			ObjectMeta: metav1.ObjectMeta{Name: "pwn"},
			Spec: openchoreov1alpha1.ComponentReleaseSpec{
				Owner:         openchoreov1alpha1.ComponentReleaseOwner{ProjectName: testProjectName, ComponentName: "ghost"},
				ComponentType: openchoreov1alpha1.ComponentReleaseComponentType{Kind: openchoreov1alpha1.ComponentTypeRefKindComponentType, Name: "deployment/pwn", Spec: forgedCTSpec},
			},
		}
		_, err := svc.CreateComponentRelease(ctx, testNamespace, cr)
		requireRejected(t, err)
	})

	t.Run("owner project does not match the component", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		spec.Owner.ProjectName = "other-project"
		svc := newService(t, objs...)
		_, err := svc.CreateComponentRelease(ctx, testNamespace,
			&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "pwn"}, Spec: *spec})
		requireRejected(t, err)
	})

	t.Run("forged targetPlane on an otherwise matching snapshot", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		for i := range spec.ComponentType.Spec.Resources {
			spec.ComponentType.Spec.Resources[i].TargetPlane = openchoreov1alpha1.TargetPlaneObservabilityPlane
		}
		svc := newService(t, objs...)
		_, err := svc.CreateComponentRelease(ctx, testNamespace,
			&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "pwn"}, Spec: *spec})
		requireRejected(t, err)
	})

	t.Run("duplicate trait references", func(t *testing.T) {
		objs, spec := validLiveState(t, "")
		dup := openchoreov1alpha1.ComponentReleaseTrait{
			Kind: openchoreov1alpha1.TraitRefKindClusterTrait,
			Name: "dup",
			Spec: openchoreov1alpha1.TraitSpec{Creates: []openchoreov1alpha1.TraitCreate{{Template: privileged}}},
		}
		spec.Traits = []openchoreov1alpha1.ComponentReleaseTrait{dup, dup}
		svc := newService(t, objs...)
		_, err := svc.CreateComponentRelease(ctx, testNamespace,
			&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "pwn"}, Spec: *spec})
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
		require.Contains(t, vErr.Msg, "duplicate")
	})
}

// TestCreateComponentReleaseToleratesApiserverDefaults asserts that a faithful snapshot that
// omits a field the API server would default (here targetPlane on a live ComponentType) is
// accepted, so the offline `occ componentrelease generate` → `occ apply` flow keeps working.
func TestCreateComponentReleaseToleratesApiserverDefaults(t *testing.T) {
	ctx := context.Background()
	ct := testutil.NewComponentType(testNamespace, "web-app")
	for i := range ct.Spec.Resources {
		ct.Spec.Resources[i].TargetPlane = openchoreov1alpha1.TargetPlaneDataPlane
	}
	objs := []client.Object{
		testutil.NewComponent(testNamespace, testProjectName, testComponentName),
		ct,
		testutil.NewWorkload(testNamespace, testProjectName, testComponentName, "wl-main"),
	}
	spec, err := componentsvc.NewReleaseSpecBuilder(testutil.NewFakeClient(objs...), testutil.TestLogger()).
		BuildReleaseSpec(ctx, testNamespace, testComponentName, "")
	require.NoError(t, err)
	for i := range spec.ComponentType.Spec.Resources {
		spec.ComponentType.Spec.Resources[i].TargetPlane = ""
	}

	svc := newService(t, objs...)
	_, err = svc.CreateComponentRelease(ctx, testNamespace,
		&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "gen"}, Spec: *spec})
	require.NoError(t, err)
}

func TestDeleteComponentRelease(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		cr := testutil.NewComponentRelease(testNamespace, testProjectName, testComponentName, testReleaseName)
		svc := newService(t, cr)

		err := svc.DeleteComponentRelease(ctx, testNamespace, testReleaseName)
		require.NoError(t, err)

		_, err = svc.GetComponentRelease(ctx, testNamespace, testReleaseName)
		require.ErrorIs(t, err, ErrComponentReleaseNotFound)
	})

	t.Run("not found", func(t *testing.T) {
		svc := newService(t)

		err := svc.DeleteComponentRelease(ctx, testNamespace, "nonexistent")
		require.ErrorIs(t, err, ErrComponentReleaseNotFound)
	})
}

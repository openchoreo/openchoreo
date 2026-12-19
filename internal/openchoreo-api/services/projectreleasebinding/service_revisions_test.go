// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	authzcore "github.com/openchoreo/openchoreo/internal/authz/core"
	"github.com/openchoreo/openchoreo/internal/labels"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/bindingrevision"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/projectreleasebinding/mocks"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/testutil"
	"github.com/openchoreo/openchoreo/internal/revision"
)

const (
	prbUID          = types.UID("uid-test-prb")
	prbName         = "my-app-dev"
	prbEnvironment  = "dev"
	prReleaseA      = "my-app-aaa111"
	prReleaseB      = "my-app-bbb222"
	prbOtherProject = "no-such-project"
)

var prbT0 = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

func prbSpec(release string) openchoreov1alpha1.ProjectReleaseBindingSpec {
	return openchoreov1alpha1.ProjectReleaseBindingSpec{
		Owner:          openchoreov1alpha1.ProjectReleaseBindingOwner{ProjectName: testProjectName},
		Environment:    prbEnvironment,
		ProjectRelease: release,
	}
}

func prbRevision(t *testing.T, n int64, spec openchoreov1alpha1.ProjectReleaseBindingSpec,
	createdAt time.Time) *openchoreov1alpha1.ProjectReleaseBindingRevision {
	t.Helper()
	hash, err := revision.ProjectReleaseBindingSpecHash(&spec)
	require.NoError(t, err)
	return &openchoreov1alpha1.ProjectReleaseBindingRevision{
		ObjectMeta: metav1.ObjectMeta{
			Name: revision.Name(prbName, n), Namespace: testNamespace, CreationTimestamp: metav1.NewTime(createdAt),
			Labels: map[string]string{
				revision.LabelKeyBindingUID:    string(prbUID),
				labels.LabelKeyProjectName:     testProjectName,
				labels.LabelKeyEnvironmentName: prbEnvironment,
			},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: openchoreov1alpha1.GroupVersion.String(), Kind: "ProjectReleaseBinding",
				Name: prbName, UID: prbUID, Controller: ptr.To(true),
			}},
		},
		Spec: openchoreov1alpha1.ProjectReleaseBindingRevisionSpec{
			Revision: n, Cause: openchoreov1alpha1.RevisionCauseDeploy,
			SnapshotHash: hash, BindingSpec: spec,
		},
	}
}

// release returns a ProjectRelease whose project type declares the given
// resource template ids.
func release(name string, ids ...string) *openchoreov1alpha1.ProjectRelease {
	r := testutil.NewProjectRelease(testNamespace, testProjectName, name)
	r.Spec.ProjectType.Spec.Resources = nil
	for _, id := range ids {
		r.Spec.ProjectType.Spec.Resources = append(r.Spec.ProjectType.Spec.Resources,
			openchoreov1alpha1.ResourceTemplate{ID: id, Template: &runtime.RawExtension{Raw: []byte(`{}`)}})
	}
	return r
}

// prbObjects is a binding at r2 (releaseB) with r1 (releaseA, known-good)
// before it. releaseB adds a "cache" resource template to releaseA's
// "network-policy".
func prbObjects(t *testing.T, withReleaseA bool) []client.Object {
	t.Helper()
	binding := testutil.NewProjectReleaseBinding(testNamespace, testProjectName, prbEnvironment, prbName)
	binding.UID = prbUID
	binding.Generation = 2
	binding.Spec = prbSpec(prReleaseB)
	binding.Status.CurrentRevision = revision.Name(prbName, 2)
	binding.Status.HighestRevision = 2
	r1 := prbRevision(t, 1, prbSpec(prReleaseA), prbT0)
	r1.Status = openchoreov1alpha1.BindingRevisionStatus{Health: openchoreov1alpha1.RevisionHealthHealthy, KnownGood: true}
	r2 := prbRevision(t, 2, prbSpec(prReleaseB), prbT0.Add(time.Hour))
	objs := []client.Object{
		binding, r1, r2,
		testutil.NewProject(testNamespace, testProjectName),
		release(prReleaseB, "network-policy", "cache"),
	}
	if withReleaseA {
		objs = append(objs, release(prReleaseA, "network-policy"))
	}
	return objs
}

func getPRB(t *testing.T, c client.Client) *openchoreov1alpha1.ProjectReleaseBinding {
	t.Helper()
	b := &openchoreov1alpha1.ProjectReleaseBinding{}
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: testNamespace, Name: prbName}, b))
	return b
}

func TestRollbackProjectReleaseBinding(t *testing.T) {
	ctx := context.Background()

	t.Run("applies the target spec and points at the target", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		result, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1, Message: "Drop the cache"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), result.Revision, "no revision is created: r1 becomes active again")
		assert.Equal(t, prbName+"-r1", result.RevisionName)
		assert.Equal(t, testProjectName+"-r1", result.RevisionDisplayName)
		assert.Equal(t, ptr.To(int64(2)), result.RevertedFrom)

		b := getPRB(t, c)
		assert.Equal(t, prReleaseA, b.Spec.ProjectRelease)
		assert.Equal(t, "Drop the cache", b.Annotations[openchoreov1alpha1.AnnotationKeyChangeMessage])
	})

	t.Run("warns which resource templates the rollback removes", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		result, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1, DryRun: true})
		require.NoError(t, err)
		var removed *bindingrevision.Warning
		for i := range result.Warnings {
			if result.Warnings[i].Code == bindingrevision.WarningResourcesRemoved {
				removed = &result.Warnings[i]
			}
		}
		require.NotNil(t, removed, "warnings: %+v", result.Warnings)
		assert.Equal(t, `ProjectRelease "my-app-aaa111" does not declare 1 resource template that "my-app-bbb222" does `+
			`("cache"); the rollback removes what it rendered from the project's namespace`, removed.Message)
	})

	t.Run("no removal warning when the target keeps every template", func(t *testing.T) {
		objs := prbObjects(t, true)
		objs[len(objs)-1] = release(prReleaseA, "network-policy", "cache", "extra")
		c := testutil.NewFakeClient(objs...)
		result, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1, DryRun: true})
		require.NoError(t, err)
		for _, w := range result.Warnings {
			assert.NotEqual(t, bindingrevision.WarningResourcesRemoved, w.Code)
		}
	})

	t.Run("the binding's history limit is kept and is not a change", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		b := getPRB(t, c)
		b.Spec.RevisionHistoryLimit = ptr.To(int32(4))
		require.NoError(t, c.Update(ctx, b))

		result, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1})
		require.NoError(t, err)
		for _, change := range result.Changes {
			assert.NotContains(t, change.Field, "revisionHistoryLimit")
		}
		b = getPRB(t, c)
		assert.Equal(t, prReleaseA, b.Spec.ProjectRelease)
		assert.Equal(t, ptr.To(int32(4)), b.Spec.RevisionHistoryLimit)
	})

	t.Run("dry run returns the diff and writes nothing", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		before := getPRB(t, c)
		result, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1, DryRun: true})
		require.NoError(t, err)
		assert.True(t, result.DryRun)
		require.Len(t, result.Changes, 1)
		assert.Equal(t, "projectRelease", result.Changes[0].Field)
		assert.Equal(t, prReleaseB, result.Changes[0].Current)
		assert.Equal(t, prReleaseA, result.Changes[0].Target)
		assert.Equal(t, before.ResourceVersion, getPRB(t, c).ResourceVersion)
	})

	t.Run("environment configs are restored with the release", func(t *testing.T) {
		objs := prbObjects(t, true)
		spec := prbSpec(prReleaseA)
		spec.EnvironmentConfigs = &runtime.RawExtension{Raw: []byte(`{"quota":"small"}`)}
		objs[1] = prbRevision(t, 1, spec, prbT0)
		objs[0].(*openchoreov1alpha1.ProjectReleaseBinding).Spec.EnvironmentConfigs =
			&runtime.RawExtension{Raw: []byte(`{"quota":"large"}`)}
		c := testutil.NewFakeClient(objs...)
		_, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace, prbName,
			bindingrevision.RollbackRequest{Revision: 1})
		require.NoError(t, err)
		b := getPRB(t, c)
		assert.JSONEq(t, `{"quota":"small"}`, string(b.Spec.EnvironmentConfigs.Raw))
		assert.Equal(t, prReleaseA, b.Spec.ProjectRelease)
	})

	t.Run("deleted ProjectRelease is a conflict", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, false)...)
		_, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1})
		require.ErrorIs(t, err, bindingrevision.ErrReleaseDeleted)
		assert.Equal(t, prReleaseB, getPRB(t, c).Spec.ProjectRelease)
	})

	t.Run("unknown revision is not found", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		_, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 7})
		require.ErrorIs(t, err, bindingrevision.ErrRevisionNotFound)
	})

	t.Run("a binding in Observe mode is refused", func(t *testing.T) {
		objs := prbObjects(t, true)
		objs[0].(*openchoreov1alpha1.ProjectReleaseBinding).Spec.Mode = openchoreov1alpha1.BindingModeObserve
		c := testutil.NewFakeClient(objs...)
		_, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace,
			prbName, bindingrevision.RollbackRequest{Revision: 1, DryRun: true})
		var vErr *services.ValidationError
		require.ErrorAs(t, err, &vErr)
		assert.Contains(t, vErr.Msg, "Observe mode")
	})

	t.Run("a binding changed after the preview is refused", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		svc := NewService(c, testutil.TestLogger())
		preview, err := svc.RollbackProjectReleaseBinding(ctx, testNamespace, prbName,
			bindingrevision.RollbackRequest{Revision: 1, DryRun: true})
		require.NoError(t, err)
		changed := getPRB(t, c)
		changed.Spec.EnvironmentConfigs = &runtime.RawExtension{Raw: []byte(`{"quota":"large"}`)}
		changed.Generation++
		require.NoError(t, c.Update(ctx, changed))

		_, err = svc.RollbackProjectReleaseBinding(ctx, testNamespace, prbName,
			bindingrevision.RollbackRequest{Revision: 1, ExpectedBindingGeneration: preview.BindingGeneration})
		require.ErrorIs(t, err, bindingrevision.ErrBindingChanged)
		assert.Equal(t, prReleaseB, getPRB(t, c).Spec.ProjectRelease, "the change is not overwritten")
	})

	t.Run("without a revision it goes to the previously active one", func(t *testing.T) {
		objs := prbObjects(t, true)
		objs[1].(*openchoreov1alpha1.ProjectReleaseBindingRevision).Annotations = map[string]string{
			revision.AnnotationKeyBindingGeneration: "1", revision.AnnotationKeyPreviousRevision: "0"}
		objs[2].(*openchoreov1alpha1.ProjectReleaseBindingRevision).Annotations = map[string]string{
			revision.AnnotationKeyBindingGeneration: "2", revision.AnnotationKeyPreviousRevision: "1"}
		c := testutil.NewFakeClient(objs...)
		got, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace, prbName,
			bindingrevision.RollbackRequest{})
		require.NoError(t, err)
		assert.Equal(t, int64(1), got.TargetRevision)
		assert.Equal(t, prReleaseA, getPRB(t, c).Spec.ProjectRelease)
	})

	t.Run("a binding replaced since authorization is not found", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		_, err := NewService(c, testutil.TestLogger()).RollbackProjectReleaseBinding(ctx, testNamespace, prbName,
			bindingrevision.RollbackRequest{Revision: 1, BindingUID: "uid-of-the-deleted-binding"})
		require.ErrorIs(t, err, ErrProjectReleaseBindingNotFound)
		assert.Equal(t, prReleaseB, getPRB(t, c).Spec.ProjectRelease)
	})
}

func TestListProjectReleaseBindingRevisions(t *testing.T) {
	ctx := context.Background()
	svc := NewService(testutil.NewFakeClient(prbObjects(t, true)...), testutil.TestLogger())

	result, err := svc.ListProjectReleaseBindingRevisions(ctx, testNamespace, testProjectName, prbEnvironment, "", services.ListOptions{})
	require.NoError(t, err)
	require.Len(t, result.Items, 2)
	assert.Equal(t, int64(2), result.Items[0].Spec.Revision, "newest first")
	assert.Equal(t, projectReleaseBindingRevisionTypeMeta, result.Items[0].TypeMeta)

	result, err = svc.ListProjectReleaseBindingRevisions(ctx, testNamespace, testProjectName, "", "other-binding", services.ListOptions{})
	require.NoError(t, err)
	assert.Empty(t, result.Items, "filtered to another binding")

	_, err = svc.ListProjectReleaseBindingRevisions(ctx, testNamespace, prbOtherProject, "", "", services.ListOptions{})
	assert.ErrorIs(t, err, ErrProjectNotFound)

	rev, err := svc.GetProjectReleaseBindingRevision(ctx, testNamespace, prbName+"-r1")
	require.NoError(t, err)
	assert.Equal(t, prReleaseA, rev.Spec.BindingSpec.ProjectRelease)
	_, err = svc.GetProjectReleaseBindingRevision(ctx, testNamespace, prbName+"-r9")
	assert.ErrorIs(t, err, bindingrevision.ErrRevisionNotFound)
}

func TestDeleteProjectReleaseBindingRevision(t *testing.T) {
	ctx := context.Background()
	r1, r2 := revision.Name(prbName, 1), revision.Name(prbName, 2)
	notKnownGood := func(t *testing.T) []client.Object {
		objs := prbObjects(t, true)
		objs[1].(*openchoreov1alpha1.ProjectReleaseBindingRevision).Status.KnownGood = false
		return objs
	}

	t.Run("deletes an inactive revision", func(t *testing.T) {
		c := testutil.NewFakeClient(notKnownGood(t)...)
		got, err := NewService(c, testutil.TestLogger()).DeleteProjectReleaseBindingRevision(ctx, testNamespace, r1,
			bindingrevision.DeleteRequest{Binding: prbName})
		require.NoError(t, err)
		assert.Equal(t, &bindingrevision.DeleteResult{RevisionName: r1, RevisionDisplayName: testProjectName + "-r1", Revision: 1,
			Binding: prbName, Environment: prbEnvironment}, got)
		err = c.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: r1}, &openchoreov1alpha1.ProjectReleaseBindingRevision{})
		assert.True(t, apierrors.IsNotFound(err))
	})

	t.Run("dry run deletes nothing", func(t *testing.T) {
		c := testutil.NewFakeClient(notKnownGood(t)...)
		got, err := NewService(c, testutil.TestLogger()).DeleteProjectReleaseBindingRevision(ctx, testNamespace, r1,
			bindingrevision.DeleteRequest{DryRun: true})
		require.NoError(t, err)
		assert.True(t, got.DryRun)
		require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: r1}, &openchoreov1alpha1.ProjectReleaseBindingRevision{}))
	})

	t.Run("refuses the active revision", func(t *testing.T) {
		c := testutil.NewFakeClient(notKnownGood(t)...)
		_, err := NewService(c, testutil.TestLogger()).DeleteProjectReleaseBindingRevision(ctx, testNamespace, r2,
			bindingrevision.DeleteRequest{})
		require.ErrorIs(t, err, bindingrevision.ErrRevisionProtected)
		assert.EqualError(t, err, "cannot delete revision 2 because it is currently active")
	})

	t.Run("refuses the newest known-good revision", func(t *testing.T) {
		c := testutil.NewFakeClient(prbObjects(t, true)...)
		_, err := NewService(c, testutil.TestLogger()).DeleteProjectReleaseBindingRevision(ctx, testNamespace, r1,
			bindingrevision.DeleteRequest{})
		require.ErrorIs(t, err, bindingrevision.ErrRevisionProtected)
	})

	t.Run("a revision of another binding is not found", func(t *testing.T) {
		c := testutil.NewFakeClient(notKnownGood(t)...)
		_, err := NewService(c, testutil.TestLogger()).DeleteProjectReleaseBindingRevision(ctx, testNamespace, r1,
			bindingrevision.DeleteRequest{Binding: "other"})
		require.ErrorIs(t, err, bindingrevision.ErrRevisionNotFound)
	})
}

func TestProjectReleaseBindingRevisions_AuthzChecks(t *testing.T) {
	binding := testutil.NewProjectReleaseBinding("ns-1", "my-proj", "prod", "my-proj-prod")
	rev := &openchoreov1alpha1.ProjectReleaseBindingRevision{
		ObjectMeta: metav1.ObjectMeta{Name: "my-proj-prod-r1", Namespace: "ns-1"},
		Spec: openchoreov1alpha1.ProjectReleaseBindingRevisionSpec{Revision: 1,
			BindingSpec: openchoreov1alpha1.ProjectReleaseBindingSpec{
				Owner:       openchoreov1alpha1.ProjectReleaseBindingOwner{ProjectName: "my-proj"},
				Environment: "prod",
			}},
	}
	hierarchy := authzcore.ResourceHierarchy{Namespace: "ns-1", Project: "my-proj"}
	rollback := bindingrevision.RollbackRequest{Revision: 1}
	del := bindingrevision.DeleteRequest{}

	t.Run("rollback checks projectreleasebinding:rollback", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetProjectReleaseBinding", mock.Anything, "ns-1", "my-proj-prod").Return(binding, nil)
		mockSvc.On("RollbackProjectReleaseBinding", mock.Anything, "ns-1", "my-proj-prod", rollback).
			Return(&bindingrevision.RollbackResult{Revision: 1}, nil)
		svc := &projectReleaseBindingServiceWithAuthz{internal: mockSvc, authz: testutil.NewTestAuthzChecker(pdp)}

		_, err := svc.RollbackProjectReleaseBinding(testutil.AuthzContext(), "ns-1", "my-proj-prod", rollback)
		require.NoError(t, err)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "projectreleasebinding:rollback", "projectreleasebinding", "my-proj-prod", hierarchy)
		require.Equal(t, "ns-1/prod", pdp.Captured[0].Context.Resource.Environment)
	})

	t.Run("rollback denied", func(t *testing.T) {
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetProjectReleaseBinding", mock.Anything, "ns-1", "my-proj-prod").Return(binding, nil)
		svc := &projectReleaseBindingServiceWithAuthz{internal: mockSvc, authz: testutil.NewTestAuthzChecker(testutil.DenyPDP())}
		_, err := svc.RollbackProjectReleaseBinding(testutil.AuthzContext(), "ns-1", "my-proj-prod", rollback)
		require.ErrorIs(t, err, services.ErrForbidden)
	})

	t.Run("delete checks projectreleasebinding:delete-revision", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetProjectReleaseBindingRevision", mock.Anything, "ns-1", "my-proj-prod-r1").Return(rev, nil)
		mockSvc.On("DeleteProjectReleaseBindingRevision", mock.Anything, "ns-1", "my-proj-prod-r1", del).
			Return(&bindingrevision.DeleteResult{Revision: 1}, nil)
		svc := &projectReleaseBindingServiceWithAuthz{internal: mockSvc, authz: testutil.NewTestAuthzChecker(pdp)}

		_, err := svc.DeleteProjectReleaseBindingRevision(testutil.AuthzContext(), "ns-1", "my-proj-prod-r1", del)
		require.NoError(t, err)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "projectreleasebinding:delete-revision", "projectreleasebinding",
			"my-proj-prod-r1", hierarchy)
	})

	t.Run("get checks projectreleasebinding:view", func(t *testing.T) {
		pdp := testutil.AllowPDP()
		mockSvc := mocks.NewMockService(t)
		mockSvc.On("GetProjectReleaseBindingRevision", mock.Anything, "ns-1", "my-proj-prod-r1").Return(rev, nil)
		svc := &projectReleaseBindingServiceWithAuthz{internal: mockSvc, authz: testutil.NewTestAuthzChecker(pdp)}

		_, err := svc.GetProjectReleaseBindingRevision(testutil.AuthzContext(), "ns-1", "my-proj-prod-r1")
		require.NoError(t, err)
		require.Len(t, pdp.Captured, 1)
		testutil.RequireEvalRequest(t, pdp.Captured[0], "projectreleasebinding:view", "projectreleasebinding",
			"my-proj-prod-r1", hierarchy)
	})
}

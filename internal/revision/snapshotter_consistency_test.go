// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// These tests run the Snapshotter against an informer cache that is behind the
// apiserver: the controller's reads and the apiserver's state disagree, as they
// do between a write and the watch event that carries it to the cache.

// laggingCache stands in for the cached client a controller reads through.
// Revisions are read from a copy of what the apiserver held when the cache was
// last synced, with the resourceVersions they had then; everything else is
// read from the apiserver, and every write goes to it. A write made from a
// stale copy therefore fails with a conflict, as it would in a cluster.
type laggingCache struct {
	client.Client
	t        *testing.T
	api      client.Client
	snapshot client.Client
}

func newLaggingCache(t *testing.T, api client.Client) *laggingCache {
	t.Helper()
	c := &laggingCache{t: t, api: api}
	c.sync()
	c.Client = interceptor.NewClient(api.(client.WithWatch), interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if isRevision(obj) {
				return c.snapshot.Get(ctx, key, obj, opts...)
			}
			return cl.Get(ctx, key, obj, opts...)
		},
		List: func(ctx context.Context, cl client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			switch list.(type) {
			case *openchoreov1alpha1.ReleaseBindingRevisionList, *openchoreov1alpha1.ResourceReleaseBindingRevisionList:
				return c.snapshot.List(ctx, list, opts...)
			}
			return cl.List(ctx, list, opts...)
		},
	})
	return c
}

// sync brings the cache up to date with the apiserver.
func (c *laggingCache) sync() {
	c.t.Helper()
	revs := listRBRs(c.t, c.api)
	objs := make([]client.Object, 0, len(revs))
	for _, rev := range revs {
		objs = append(objs, rev.DeepCopy())
	}
	c.snapshot = fake.NewClientBuilder().WithScheme(newTestScheme(c.t)).WithObjects(objs...).
		WithStatusSubresource(&openchoreov1alpha1.ReleaseBindingRevision{}).Build()
}

func isRevision(obj client.Object) bool {
	switch obj.(type) {
	case *openchoreov1alpha1.ReleaseBindingRevision, *openchoreov1alpha1.ResourceReleaseBindingRevision:
		return true
	}
	return false
}

// publish points the binding's status at what Record returned, as the binding
// controller does before its status update.
func publish(binding *openchoreov1alpha1.ReleaseBinding, res Result) {
	if res.Name != "" {
		binding.Status.CurrentRevision = res.Name
	}
	binding.Status.HighestRevision = max(binding.Status.HighestRevision, res.Highest)
}

// noEvent fails the test if the recorder holds an event.
func noEvent(t *testing.T, recorder *record.FakeRecorder) {
	t.Helper()
	select {
	case e := <-recorder.Events:
		t.Errorf("unexpected event %q", e)
	default:
	}
}

// activeRevisions returns the numbers of the revisions whose status reads active.
func activeRevisions(t *testing.T, c client.Client) []int64 {
	t.Helper()
	var active []int64
	for _, rev := range listRBRs(t, c) {
		if rev.Status.Active {
			active = append(active, rev.Spec.Revision)
		}
	}
	return active
}

// A revision is created, but marking it active fails, so the binding's status
// is saved with highestRevision counting it and currentRevision still naming
// its predecessor. The next reconcile, from a cache that has not seen the new
// revision yet, must find it rather than record the same spec again.
func TestReleaseBindingSnapshotter_FailedActivationIsNotRecordedTwice(t *testing.T) {
	ctx := context.Background()
	binding := newBinding("frontend-development")
	api := newTestClient(t, binding.DeepCopy())
	require.NoError(t, api.Get(ctx, client.ObjectKeyFromObject(binding), binding))
	res, err := NewReleaseBindingSnapshotter(api, newTestScheme(t), Options{HistoryLimit: testHistoryLimit}).Record(ctx, binding)
	require.NoError(t, err)
	publish(binding, res)
	cache := newLaggingCache(t, api)

	bump(binding, newRelease)
	r2 := Name(binding.Name, 2)
	failActivation := interceptor.NewClient(api.(client.WithWatch), interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, cl client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if obj.GetName() == r2 {
				return fmt.Errorf("apiserver unavailable")
			}
			return cl.SubResource(sub).Update(ctx, obj, opts...)
		},
	})
	res, err = NewReleaseBindingSnapshotter(failActivation, newTestScheme(t), Options{HistoryLimit: testHistoryLimit}).Record(ctx, binding)
	require.Error(t, err)
	assert.Equal(t, int64(1), res.Number, "r2 is not confirmed active")
	assert.Equal(t, int64(2), res.Highest)
	publish(binding, res)
	require.Equal(t, Name(binding.Name, 1), binding.Status.CurrentRevision)

	s := NewReleaseBindingSnapshotter(cache, newTestScheme(t), Options{HistoryLimit: testHistoryLimit, APIReader: api})
	res, err = s.Record(ctx, binding)
	assert.Len(t, listRBRs(t, api), 2, "the spec r2 records is not recorded again as r3")
	require.NoError(t, err)
	assert.Equal(t, Result{Number: 2, Name: r2, Highest: 2}, res, "r2 is found and made active, nothing is created")
	assert.Equal(t, []int64{2}, activeRevisions(t, api))
}

// A rollback makes r1 active again. A reconcile of the same binding generation
// that still reads the revisions from before the rollback must not make r1
// active a second time: that would restart its health window and repeat the
// event.
func TestReleaseBindingSnapshotter_ReactivationIsNotRepeatedFromAStaleCache(t *testing.T) {
	ctx := context.Background()
	_, binding, api, _ := reactivationFixture(t)
	publish(binding, Result{Name: Name(binding.Name, 2), Highest: 2})
	cache := newLaggingCache(t, api)
	recorder := record.NewFakeRecorder(10)
	s := NewReleaseBindingSnapshotter(cache, newTestScheme(t), Options{HistoryLimit: testHistoryLimit, APIReader: api, Recorder: recorder})

	bump(binding, func(spec *openchoreov1alpha1.ReleaseBindingSpec) { spec.ReleaseName = firstRelease })
	res, err := s.Record(ctx, binding)
	require.NoError(t, err)
	require.True(t, res.Reactivated)
	publish(binding, res)
	receiveEvent(t, recorder, EventReasonRevisionReactivated)

	// r1 turns Healthy; the cache has seen none of this.
	_, err = NewReleaseBindingSnapshotter(api, newTestScheme(t), Options{HistoryLimit: testHistoryLimit, KnownGoodWindow: 1 << 40}).
		ObserveHealth(ctx, binding, openchoreov1alpha1.RevisionHealthHealthy)
	require.NoError(t, err)
	healthy := getRBR(t, api, "frontend-development-r1").Status
	require.NotNil(t, healthy.HealthySince)

	res, err = s.Record(ctx, binding)
	noEvent(t, recorder)
	assert.False(t, res.Reactivated, "r1 is already active")
	require.NoError(t, err)
	assert.Equal(t, Result{Number: 1, Name: Name(binding.Name, 1), Highest: 2}, res)
	assert.Equal(t, healthy, getRBR(t, api, "frontend-development-r1").Status, "r1's health window keeps running")
	assert.Equal(t, []int64{1}, activeRevisions(t, api))
}

// r2 replaced r1, and a rollback then made r1 active again; the cache has only
// seen the first change. A new spec recorded from it must replace r1, the
// revision that runs, and leave only itself active.
func TestReleaseBindingSnapshotter_NewRevisionAfterAnUnseenRollback(t *testing.T) {
	ctx := context.Background()
	s0, binding, api, _ := reactivationFixture(t)
	cache := newLaggingCache(t, api) // r2 active, r1 inactive

	bump(binding, func(spec *openchoreov1alpha1.ReleaseBindingSpec) { spec.ReleaseName = firstRelease })
	res, err := s0.Record(ctx, binding)
	require.NoError(t, err)
	require.True(t, res.Reactivated)
	publish(binding, res)

	bump(binding, newOverride)
	s := NewReleaseBindingSnapshotter(cache, newTestScheme(t), Options{HistoryLimit: testHistoryLimit, APIReader: api})
	res, err = s.Record(ctx, binding)
	require.NoError(t, err)
	assert.True(t, res.Created)
	assert.Equal(t, int64(3), res.Number)

	r3 := getRBR(t, api, "frontend-development-r3")
	assert.Equal(t, "1", r3.Annotations[AnnotationKeyPreviousRevision], "r3 replaces r1, which was running")
	assert.Equal(t, openchoreov1alpha1.RevisionCauseOverride, r3.Spec.Cause, "classified against r1's spec")
	assert.Equal(t, []int64{3}, activeRevisions(t, api), "r1, active on the apiserver though not in the cache, is marked inactive")
}

// A status write that conflicts is retried from a fresh read. Reading the
// revision again from a cache that has not caught up returns the same stale
// copy, so the retry would conflict again.
func TestReleaseBindingSnapshotter_ConflictRetryReadsTheAPIServer(t *testing.T) {
	ctx := context.Background()
	binding := newBinding("frontend-development")
	api := newTestClient(t, binding.DeepCopy())
	s0 := NewReleaseBindingSnapshotter(api, newTestScheme(t), Options{HistoryLimit: testHistoryLimit})
	_, err := s0.Record(ctx, binding)
	require.NoError(t, err)
	cache := newLaggingCache(t, api)

	_, err = s0.ObserveHealth(ctx, binding, openchoreov1alpha1.RevisionHealthDegraded)
	require.NoError(t, err)

	s := NewReleaseBindingSnapshotter(cache, newTestScheme(t), Options{HistoryLimit: testHistoryLimit, APIReader: api})
	_, err = s.ObserveHealth(ctx, binding, openchoreov1alpha1.RevisionHealthHealthy)
	require.NoError(t, err)
	assert.Equal(t, openchoreov1alpha1.RevisionHealthHealthy, getRBR(t, api, "frontend-development-r1").Status.Health)
}

// A binding deleted with --cascade=orphan leaves its revisions behind without
// an owner, so garbage collection never removes them. A binding recreated
// under the same name must still record revisions: numbered above the ones
// left behind, which are kept as they are.
func TestReleaseBindingSnapshotter_OrphanedRevisionsOfARecreatedBinding(t *testing.T) {
	ctx := context.Background()
	binding := newBinding("frontend-development")
	var orphans []client.Object
	for n := int64(1); n <= 3; n++ {
		rev := &openchoreov1alpha1.ReleaseBindingRevision{
			ObjectMeta: metav1.ObjectMeta{
				Name:      Name(binding.Name, n),
				Namespace: "default",
				Labels: map[string]string{
					LabelKeyBindingUID:     "uid-of-deleted-binding",
					LabelKeyReleaseBinding: binding.Name,
				},
			},
			Spec: openchoreov1alpha1.ReleaseBindingRevisionSpec{
				Revision: n, Cause: openchoreov1alpha1.RevisionCauseDeploy,
				SnapshotHash: fmt.Sprintf("hash-%d", n),
				BindingSpec:  binding.Spec,
			},
			Status: openchoreov1alpha1.BindingRevisionStatus{
				Health: openchoreov1alpha1.RevisionHealthHealthy, KnownGood: true, Active: n == 3,
			},
		}
		orphans = append(orphans, rev)
	}
	c := newTestClient(t, orphans...)
	before := listRBRs(t, c)
	s := NewReleaseBindingSnapshotter(c, newTestScheme(t), Options{HistoryLimit: testHistoryLimit})

	res, err := s.Record(ctx, binding)
	require.NoError(t, err)
	assert.Equal(t, Result{Number: 4, Name: Name(binding.Name, 4), Created: true,
		Cause: openchoreov1alpha1.RevisionCauseDeploy, Highest: 4}, res)
	r4 := getRBR(t, c, Name(binding.Name, 4))
	assert.True(t, r4.Status.Active)
	assert.Equal(t, binding.UID, metav1.GetControllerOf(r4).UID)
	assert.Equal(t, "0", r4.Annotations[AnnotationKeyPreviousRevision], "the old binding's revisions are not its history")

	for _, old := range before {
		stored := getRBR(t, c, old.Name)
		assert.Equal(t, old.ResourceVersion, stored.ResourceVersion, "revision %q is left as it was", old.Name)
		assert.Nil(t, metav1.GetControllerOf(stored), "revision %q is not adopted", old.Name)
	}

	// The binding's status now counts r4, so later revisions follow it.
	publish(binding, res)
	bump(binding, newRelease)
	res, err = s.Record(ctx, binding)
	require.NoError(t, err)
	assert.Equal(t, int64(5), res.Number)
}

// A binding deleted and recreated while garbage collection has not yet removed
// its revisions still waits for them: they are owned, by the deleted binding,
// and are about to go.
func TestReleaseBindingSnapshotter_OwnedRevisionOfADeletedBindingIsWaitedFor(t *testing.T) {
	ctx := context.Background()
	binding := newBinding("frontend-development")
	c := newTestClient(t, earlierRevision(binding, "uid-of-deleted-binding"))
	_, err := NewReleaseBindingSnapshotter(c, newTestScheme(t), Options{HistoryLimit: testHistoryLimit}).Record(ctx, binding)
	require.ErrorContains(t, err, "held by a revision of another binding")
	assert.Len(t, listRBRs(t, c), 1, "nothing is numbered around a revision garbage collection will remove")
}

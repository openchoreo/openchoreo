// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package renderedrelease

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/log"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// status.resources is written at the end of a pass that applied everything, so it misses
// the objects of a pass that failed partway, and of one whose release was deleted before
// the pass wrote its status. status.appliedKinds covers them: a pass records the kinds it
// renders before it applies anything, and cleanup searches them.

// recordAppliedKinds stores the kinds of the desired resources that status.appliedKinds
// does not list yet, before anything of them is applied.
//
// Only the kinds are written, over the status the pass read; the rest of the status is
// written at the end of the pass. The write carries the resourceVersion the pass read, so
// it fails when the release has changed since, such as when it is being deleted. Then
// nothing is applied, and the next pass starts over.
func (r *Reconciler) recordAppliedKinds(ctx context.Context, old, release *openchoreov1alpha1.RenderedRelease,
	desired []*unstructured.Unstructured) error {
	kinds := withKindsOf(release.Status.AppliedKinds, desired)
	if apiequality.Semantic.DeepEqual(kinds, release.Status.AppliedKinds) {
		return nil
	}
	recorded := old.DeepCopy()
	recorded.Status.AppliedKinds = kinds
	if err := r.Status().Update(ctx, recorded); err != nil {
		return fmt.Errorf("failed to record the kinds to apply: %w", err)
	}
	// Both copies now hold what is stored: old is what the end of the pass compares with,
	// and release is what it writes.
	for _, rr := range []*openchoreov1alpha1.RenderedRelease{old, release} {
		rr.ResourceVersion = recorded.ResourceVersion
		rr.Status.AppliedKinds = kinds
	}
	return nil
}

// keptAppliedKinds returns the kinds to keep recording after a full pass: the ones it
// renders, and the ones of which it found objects of the release. Objects it deleted in
// this pass were still found, so their kind goes in the pass after.
func keptAppliedKinds(kinds []openchoreov1alpha1.AppliedKind, desired, live []*unstructured.Unstructured) []openchoreov1alpha1.AppliedKind {
	keep := sets.New[schema.GroupVersionKind]()
	for _, obj := range slices.Concat(desired, live) {
		keep.Insert(obj.GroupVersionKind())
	}
	kept := slices.DeleteFunc(slices.Clone(kinds), func(kind openchoreov1alpha1.AppliedKind) bool {
		return !keep.Has(gvkOf(kind))
	})
	return withKindsOf(kept, desired)
}

// forgetUnappliedKinds drops from status.appliedKinds the kinds that a pass recorded before
// its apply, and that the apply did not get to: the kinds the release did not list before the
// pass, and of which no object was applied. The apply may not have got to them because the
// agent may not apply them either, such as a ResourceQuota with the default role. Cleanup
// does not have to find an object of such a kind, so a Forbidden list of it must not block
// it. What was recorded before the pass, and what the pass did apply, is kept. The status is
// written by the caller.
func forgetUnappliedKinds(release *openchoreov1alpha1.RenderedRelease, before []openchoreov1alpha1.AppliedKind,
	applied sets.Set[schema.GroupVersionKind]) {
	release.Status.AppliedKinds = slices.DeleteFunc(slices.Clone(release.Status.AppliedKinds),
		func(kind openchoreov1alpha1.AppliedKind) bool {
			return !slices.Contains(before, kind) && !applied.Has(gvkOf(kind))
		})
}

// withKindsOf returns kinds with the kinds of objs added, sorted. A kind is listed once per
// API version, since objects applied with one version are listed with it.
func withKindsOf(kinds []openchoreov1alpha1.AppliedKind, objs []*unstructured.Unstructured) []openchoreov1alpha1.AppliedKind {
	all := sets.New[openchoreov1alpha1.AppliedKind](kinds...)
	for _, obj := range objs {
		gvk := obj.GroupVersionKind()
		all.Insert(openchoreov1alpha1.AppliedKind{Group: gvk.Group, Version: gvk.Version, Kind: gvk.Kind})
	}
	if all.Len() == 0 {
		return nil
	}
	sorted := all.UnsortedList()
	slices.SortFunc(sorted, func(a, b openchoreov1alpha1.AppliedKind) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Version, b.Version))
	})
	return sorted
}

func gvkOf(kind openchoreov1alpha1.AppliedKind) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: kind.Group, Version: kind.Version, Kind: kind.Kind}
}

// specResources returns the objects in spec.resources, for the finalizer to search their
// kinds: a release that has not recorded status.appliedKinds yet, such as one created
// before the field, may have applied them. A spec that can't be decoded is left out, since
// no pass could have applied it.
func (r *Reconciler) specResources(ctx context.Context, release *openchoreov1alpha1.RenderedRelease) []*unstructured.Unstructured {
	desired, err := r.makeDesiredResources(release)
	if err != nil {
		log.FromContext(ctx).Info("Leaving spec.resources out of the cleanup search", "release", release.Name,
			"reason", err.Error())
		return nil
	}
	return desired
}

// cleanupGVKs returns the kinds searched for the release's objects: the ones in the given
// desired resources and in status.resources, the plane's well-known kinds, and the ones in
// status.appliedKinds.
func cleanupGVKs(release *openchoreov1alpha1.RenderedRelease, desired []*unstructured.Unstructured,
	targetPlane string) []schema.GroupVersionKind {
	gvks := sets.New(findAllKnownGVKs(desired, release.Status.Resources, targetPlane)...)
	for _, kind := range release.Status.AppliedKinds {
		gvks.Insert(gvkOf(kind))
	}
	return gvks.UnsortedList()
}

// requiredListKinds returns the kinds, by group and kind, for which a Forbidden list fails
// the search for the release's objects: the plane's well-known kinds, which its agent is
// meant to list, and the kinds the release applied, which are the ones in status.resources,
// in status.appliedKinds and in the given desired resources of a pass that applied them.
//
// Any other kind is one only spec.resources names. A pass records its kinds before it applies
// any, but a pass whose apply fails forgets the ones it did not apply (forgetUnappliedKinds),
// so what status.appliedKinds lists was applied, unless a pass was cut short, and a pass
// that applied a kind the agent may not list must not lose it. A kind that only spec.resources
// names may never have been applied, because the agent may not apply it either, such as a
// ResourceQuota with the default role. A Forbidden list of it is skipped, so that it blocks
// neither the finalizer nor every pass. For the required kinds it still fails: the gateway
// also answers 403 when the agent itself is not authorized, and then nothing found can be
// trusted.
//
// Kinds are compared without their version, since the agent is authorized by group and
// resource. The kinds of the other plane are not required.
func requiredListKinds(release *openchoreov1alpha1.RenderedRelease, desired []*unstructured.Unstructured,
	targetPlane string) sets.Set[schema.GroupKind] {
	wellKnownGVKs := wellKnownDataPlaneGVKs
	if targetPlane == targetPlaneObservabilityPlane {
		wellKnownGVKs = wellKnownObservabilityPlaneGVKs
	}
	required := sets.New[schema.GroupKind]()
	for _, gvk := range wellKnownGVKs {
		required.Insert(gvk.GroupKind())
	}
	for _, applied := range release.Status.Resources {
		required.Insert(schema.GroupKind{Group: applied.Group, Kind: applied.Kind})
	}
	for _, applied := range release.Status.AppliedKinds {
		required.Insert(gvkOf(applied).GroupKind())
	}
	for _, obj := range desired {
		required.Insert(obj.GroupVersionKind().GroupKind())
	}
	return required
}

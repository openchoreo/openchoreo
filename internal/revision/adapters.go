// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/labels"
)

// NewReleaseBindingSnapshotter returns a Snapshotter that records ReleaseBindings
// as ReleaseBindingRevisions.
func NewReleaseBindingSnapshotter(c client.Client, scheme *runtime.Scheme, opts Options) *Snapshotter[*openritiv1alpha1.ReleaseBinding, *openritiv1alpha1.ReleaseBindingRevision] {
	return &Snapshotter[*openritiv1alpha1.ReleaseBinding, *openritiv1alpha1.ReleaseBindingRevision]{
		Client:  c,
		Scheme:  scheme,
		Adapter: releaseBindingAdapter{},
		Options: opts,
	}
}

// NewResourceReleaseBindingSnapshotter returns a Snapshotter that records
// ResourceReleaseBindings as ResourceReleaseBindingRevisions.
func NewResourceReleaseBindingSnapshotter(c client.Client, scheme *runtime.Scheme, opts Options) *Snapshotter[*openritiv1alpha1.ResourceReleaseBinding, *openritiv1alpha1.ResourceReleaseBindingRevision] {
	return &Snapshotter[*openritiv1alpha1.ResourceReleaseBinding, *openritiv1alpha1.ResourceReleaseBindingRevision]{
		Client:  c,
		Scheme:  scheme,
		Adapter: resourceReleaseBindingAdapter{},
		Options: opts,
	}
}

// NewProjectReleaseBindingSnapshotter returns a Snapshotter that records
// ProjectReleaseBindings as ProjectReleaseBindingRevisions.
func NewProjectReleaseBindingSnapshotter(c client.Client, scheme *runtime.Scheme, opts Options) *Snapshotter[*openritiv1alpha1.ProjectReleaseBinding, *openritiv1alpha1.ProjectReleaseBindingRevision] {
	return &Snapshotter[*openritiv1alpha1.ProjectReleaseBinding, *openritiv1alpha1.ProjectReleaseBindingRevision]{
		Client:  c,
		Scheme:  scheme,
		Adapter: projectReleaseBindingAdapter{},
		Options: opts,
	}
}

// ─────────────────────────────────────────────────────────────
// ReleaseBinding
// ─────────────────────────────────────────────────────────────

type releaseBindingAdapter struct{}

var _ Adapter[*openritiv1alpha1.ReleaseBinding, *openritiv1alpha1.ReleaseBindingRevision] = releaseBindingAdapter{}

func (releaseBindingAdapter) NewRevisionList() client.ObjectList {
	return &openritiv1alpha1.ReleaseBindingRevisionList{}
}

func (releaseBindingAdapter) Items(list client.ObjectList) []*openritiv1alpha1.ReleaseBindingRevision {
	l := list.(*openritiv1alpha1.ReleaseBindingRevisionList)
	items := make([]*openritiv1alpha1.ReleaseBindingRevision, len(l.Items))
	for i := range l.Items {
		items[i] = &l.Items[i]
	}
	return items
}

func (releaseBindingAdapter) Number(rev *openritiv1alpha1.ReleaseBindingRevision) int64 {
	return rev.Spec.Revision
}

func (releaseBindingAdapter) HighestRevision(binding *openritiv1alpha1.ReleaseBinding) int64 {
	return binding.Status.HighestRevision
}

func (releaseBindingAdapter) CurrentRevision(binding *openritiv1alpha1.ReleaseBinding) string {
	return binding.Status.CurrentRevision
}

func (releaseBindingAdapter) SnapshotHash(rev *openritiv1alpha1.ReleaseBindingRevision) string {
	return rev.Spec.SnapshotHash
}

func (releaseBindingAdapter) RecordedCause(rev *openritiv1alpha1.ReleaseBindingRevision) openritiv1alpha1.RevisionCause {
	return rev.Spec.Cause
}

func (releaseBindingAdapter) Status(rev *openritiv1alpha1.ReleaseBindingRevision) *openritiv1alpha1.BindingRevisionStatus {
	return &rev.Status
}

// KnownGoodEligible excludes revisions that undeploy: one is healthy once its
// resources are gone, which makes it no target to roll back to.
func (releaseBindingAdapter) KnownGoodEligible(rev *openritiv1alpha1.ReleaseBindingRevision) bool {
	return rev.Spec.BindingSpec.State != openritiv1alpha1.ReleaseStateUndeploy
}

// HashInput is the recorded part of the binding spec: every field that decides
// what is deployed. See ReleaseBindingRecordedSpec.
func (releaseBindingAdapter) HashInput(binding *openritiv1alpha1.ReleaseBinding) any {
	return releaseBindingHashInput(&binding.Spec)
}

// releaseBindingHashInput is the recorded spec without the fields the binding's
// mode ignores: spec.observe configures Observe mode only, so in Manage mode,
// the only mode revisions are recorded in, a change to it deploys nothing and
// records no revision. The revision still stores the whole recorded spec.
func releaseBindingHashInput(spec *openritiv1alpha1.ReleaseBindingSpec) any {
	recorded := ReleaseBindingRecordedSpec(spec)
	if !recorded.IsObserve() {
		recorded.Observe = nil
	}
	return recorded
}

// ReleaseBindingRecordedSpec returns the part of spec a revision records: a copy
// of spec without the fields that configure the history itself and not what is
// deployed (revisionHistoryLimit). A revision is hashed from, and stores, this
// part only, as a Deployment's revision is its pod template and not its
// revisionHistoryLimit. Changing an excluded field therefore creates no
// revision, and a rollback must carry the binding's current value over.
func ReleaseBindingRecordedSpec(spec *openritiv1alpha1.ReleaseBindingSpec) *openritiv1alpha1.ReleaseBindingSpec {
	recorded := spec.DeepCopy()
	recorded.RevisionHistoryLimit = nil
	return recorded
}

func (releaseBindingAdapter) HistoryLimit(binding *openritiv1alpha1.ReleaseBinding) *int32 {
	return binding.Spec.RevisionHistoryLimit
}

// ReleaseBindingSpecHash returns the snapshotHash a ReleaseBindingRevision of
// spec would carry. Two specs with the same hash record no new revision.
func ReleaseBindingSpecHash(spec *openritiv1alpha1.ReleaseBindingSpec) (string, error) {
	return CanonicalHash(releaseBindingHashInput(spec))
}

func (releaseBindingAdapter) Labels(binding *openritiv1alpha1.ReleaseBinding) map[string]string {
	return map[string]string{
		LabelKeyReleaseBinding:         LabelValue(binding.Name),
		labels.LabelKeyComponentName:   LabelValue(binding.Spec.Owner.ComponentName),
		labels.LabelKeyProjectName:     LabelValue(binding.Spec.Owner.ProjectName),
		labels.LabelKeyEnvironmentName: LabelValue(binding.Spec.Environment),
	}
}

func (releaseBindingAdapter) Build(binding *openritiv1alpha1.ReleaseBinding, number int64,
	cause openritiv1alpha1.RevisionCause, hash string) *openritiv1alpha1.ReleaseBindingRevision {
	return &openritiv1alpha1.ReleaseBindingRevision{
		Spec: openritiv1alpha1.ReleaseBindingRevisionSpec{
			Revision:     number,
			Cause:        cause,
			SnapshotHash: hash,
			Message:      ChangeMessage(binding.Annotations),
			BindingSpec:  *ReleaseBindingRecordedSpec(&binding.Spec),
		},
	}
}

// Cause classifies a ReleaseBinding spec change, checking in order:
//   - Undeploy: state switched to Undeploy (or the first revision is undeployed).
//   - Redeploy: state switched back from Undeploy.
//   - Deploy: the first revision, or releaseName changed.
//   - Override: anything else -- only per-environment overrides changed.
func (releaseBindingAdapter) Cause(binding *openritiv1alpha1.ReleaseBinding,
	latest *openritiv1alpha1.ReleaseBindingRevision, hasLatest bool) openritiv1alpha1.RevisionCause {
	cur := binding.Spec
	undeployed := cur.State == openritiv1alpha1.ReleaseStateUndeploy

	if !hasLatest {
		if undeployed {
			return openritiv1alpha1.RevisionCauseUndeploy
		}
		return openritiv1alpha1.RevisionCauseDeploy
	}

	prev := latest.Spec.BindingSpec
	wasUndeployed := prev.State == openritiv1alpha1.ReleaseStateUndeploy
	switch {
	case undeployed && !wasUndeployed:
		return openritiv1alpha1.RevisionCauseUndeploy
	case !undeployed && wasUndeployed:
		return openritiv1alpha1.RevisionCauseRedeploy
	case cur.ReleaseName != prev.ReleaseName:
		return openritiv1alpha1.RevisionCauseDeploy
	default:
		return openritiv1alpha1.RevisionCauseOverride
	}
}

// ─────────────────────────────────────────────────────────────
// ResourceReleaseBinding
// ─────────────────────────────────────────────────────────────

type resourceReleaseBindingAdapter struct{}

var _ Adapter[*openritiv1alpha1.ResourceReleaseBinding, *openritiv1alpha1.ResourceReleaseBindingRevision] = resourceReleaseBindingAdapter{}

func (resourceReleaseBindingAdapter) NewRevisionList() client.ObjectList {
	return &openritiv1alpha1.ResourceReleaseBindingRevisionList{}
}

func (resourceReleaseBindingAdapter) Items(list client.ObjectList) []*openritiv1alpha1.ResourceReleaseBindingRevision {
	l := list.(*openritiv1alpha1.ResourceReleaseBindingRevisionList)
	items := make([]*openritiv1alpha1.ResourceReleaseBindingRevision, len(l.Items))
	for i := range l.Items {
		items[i] = &l.Items[i]
	}
	return items
}

func (resourceReleaseBindingAdapter) Number(rev *openritiv1alpha1.ResourceReleaseBindingRevision) int64 {
	return rev.Spec.Revision
}

func (resourceReleaseBindingAdapter) HighestRevision(binding *openritiv1alpha1.ResourceReleaseBinding) int64 {
	return binding.Status.HighestRevision
}

func (resourceReleaseBindingAdapter) CurrentRevision(binding *openritiv1alpha1.ResourceReleaseBinding) string {
	return binding.Status.CurrentRevision
}

func (resourceReleaseBindingAdapter) SnapshotHash(rev *openritiv1alpha1.ResourceReleaseBindingRevision) string {
	return rev.Spec.SnapshotHash
}

func (resourceReleaseBindingAdapter) RecordedCause(rev *openritiv1alpha1.ResourceReleaseBindingRevision) openritiv1alpha1.RevisionCause {
	return rev.Spec.Cause
}

func (resourceReleaseBindingAdapter) Status(rev *openritiv1alpha1.ResourceReleaseBindingRevision) *openritiv1alpha1.BindingRevisionStatus {
	return &rev.Status
}

// KnownGoodEligible is always true: ResourceReleaseBindings cannot undeploy.
func (resourceReleaseBindingAdapter) KnownGoodEligible(*openritiv1alpha1.ResourceReleaseBindingRevision) bool {
	return true
}

// HashInput is the recorded part of the binding spec; see releaseBindingAdapter.HashInput.
func (resourceReleaseBindingAdapter) HashInput(binding *openritiv1alpha1.ResourceReleaseBinding) any {
	return resourceReleaseBindingHashInput(&binding.Spec)
}

func resourceReleaseBindingHashInput(spec *openritiv1alpha1.ResourceReleaseBindingSpec) any {
	return ResourceReleaseBindingRecordedSpec(spec)
}

// ResourceReleaseBindingRecordedSpec returns the part of spec a revision
// records; see ReleaseBindingRecordedSpec.
func ResourceReleaseBindingRecordedSpec(spec *openritiv1alpha1.ResourceReleaseBindingSpec) *openritiv1alpha1.ResourceReleaseBindingSpec {
	recorded := spec.DeepCopy()
	recorded.RevisionHistoryLimit = nil
	return recorded
}

func (resourceReleaseBindingAdapter) HistoryLimit(binding *openritiv1alpha1.ResourceReleaseBinding) *int32 {
	return binding.Spec.RevisionHistoryLimit
}

// ResourceReleaseBindingSpecHash returns the snapshotHash a
// ResourceReleaseBindingRevision of spec would carry.
func ResourceReleaseBindingSpecHash(spec *openritiv1alpha1.ResourceReleaseBindingSpec) (string, error) {
	return CanonicalHash(resourceReleaseBindingHashInput(spec))
}

func (resourceReleaseBindingAdapter) Labels(binding *openritiv1alpha1.ResourceReleaseBinding) map[string]string {
	return map[string]string{
		LabelKeyResourceReleaseBinding: LabelValue(binding.Name),
		labels.LabelKeyResourceName:    LabelValue(binding.Spec.Owner.ResourceName),
		labels.LabelKeyProjectName:     LabelValue(binding.Spec.Owner.ProjectName),
		labels.LabelKeyEnvironmentName: LabelValue(binding.Spec.Environment),
	}
}

func (resourceReleaseBindingAdapter) Build(binding *openritiv1alpha1.ResourceReleaseBinding, number int64,
	cause openritiv1alpha1.RevisionCause, hash string) *openritiv1alpha1.ResourceReleaseBindingRevision {
	return &openritiv1alpha1.ResourceReleaseBindingRevision{
		Spec: openritiv1alpha1.ResourceReleaseBindingRevisionSpec{
			Revision:     number,
			Cause:        cause,
			SnapshotHash: hash,
			Message:      ChangeMessage(binding.Annotations),
			BindingSpec:  *ResourceReleaseBindingRecordedSpec(&binding.Spec),
		},
	}
}

// Cause classifies a ResourceReleaseBinding spec change. ResourceReleaseBindings
// have no state field, so the only spec-derived causes are Deploy (the first
// revision, or the pinned resourceRelease changed) and Override.
func (resourceReleaseBindingAdapter) Cause(binding *openritiv1alpha1.ResourceReleaseBinding,
	latest *openritiv1alpha1.ResourceReleaseBindingRevision, hasLatest bool) openritiv1alpha1.RevisionCause {
	if !hasLatest || latest.Spec.BindingSpec.ResourceRelease != binding.Spec.ResourceRelease {
		return openritiv1alpha1.RevisionCauseDeploy
	}
	return openritiv1alpha1.RevisionCauseOverride
}

// ─────────────────────────────────────────────────────────────
// ProjectReleaseBinding
// ─────────────────────────────────────────────────────────────

type projectReleaseBindingAdapter struct{}

var _ Adapter[*openritiv1alpha1.ProjectReleaseBinding, *openritiv1alpha1.ProjectReleaseBindingRevision] = projectReleaseBindingAdapter{}

func (projectReleaseBindingAdapter) NewRevisionList() client.ObjectList {
	return &openritiv1alpha1.ProjectReleaseBindingRevisionList{}
}

func (projectReleaseBindingAdapter) Items(list client.ObjectList) []*openritiv1alpha1.ProjectReleaseBindingRevision {
	l := list.(*openritiv1alpha1.ProjectReleaseBindingRevisionList)
	items := make([]*openritiv1alpha1.ProjectReleaseBindingRevision, len(l.Items))
	for i := range l.Items {
		items[i] = &l.Items[i]
	}
	return items
}

func (projectReleaseBindingAdapter) Number(rev *openritiv1alpha1.ProjectReleaseBindingRevision) int64 {
	return rev.Spec.Revision
}

func (projectReleaseBindingAdapter) HighestRevision(binding *openritiv1alpha1.ProjectReleaseBinding) int64 {
	return binding.Status.HighestRevision
}

func (projectReleaseBindingAdapter) CurrentRevision(binding *openritiv1alpha1.ProjectReleaseBinding) string {
	return binding.Status.CurrentRevision
}

func (projectReleaseBindingAdapter) SnapshotHash(rev *openritiv1alpha1.ProjectReleaseBindingRevision) string {
	return rev.Spec.SnapshotHash
}

func (projectReleaseBindingAdapter) RecordedCause(rev *openritiv1alpha1.ProjectReleaseBindingRevision) openritiv1alpha1.RevisionCause {
	return rev.Spec.Cause
}

func (projectReleaseBindingAdapter) Status(rev *openritiv1alpha1.ProjectReleaseBindingRevision) *openritiv1alpha1.BindingRevisionStatus {
	return &rev.Status
}

// KnownGoodEligible is always true: ProjectReleaseBindings cannot undeploy.
func (projectReleaseBindingAdapter) KnownGoodEligible(*openritiv1alpha1.ProjectReleaseBindingRevision) bool {
	return true
}

// HashInput is the recorded part of the binding spec; see releaseBindingAdapter.HashInput.
func (projectReleaseBindingAdapter) HashInput(binding *openritiv1alpha1.ProjectReleaseBinding) any {
	return projectReleaseBindingHashInput(&binding.Spec)
}

// projectReleaseBindingHashInput is the recorded spec without spec.observe,
// which configures Observe mode only: revisions are recorded in Manage mode,
// where a change to it deploys nothing. spec.mode is immutable, so it never
// changes between two revisions of a binding.
func projectReleaseBindingHashInput(spec *openritiv1alpha1.ProjectReleaseBindingSpec) any {
	recorded := ProjectReleaseBindingRecordedSpec(spec)
	if !recorded.IsObserve() {
		recorded.Observe = nil
	}
	return recorded
}

// ProjectReleaseBindingRecordedSpec returns the part of spec a revision
// records; see ReleaseBindingRecordedSpec.
func ProjectReleaseBindingRecordedSpec(spec *openritiv1alpha1.ProjectReleaseBindingSpec) *openritiv1alpha1.ProjectReleaseBindingSpec {
	recorded := spec.DeepCopy()
	recorded.RevisionHistoryLimit = nil
	return recorded
}

func (projectReleaseBindingAdapter) HistoryLimit(binding *openritiv1alpha1.ProjectReleaseBinding) *int32 {
	return binding.Spec.RevisionHistoryLimit
}

// ProjectReleaseBindingSpecHash returns the snapshotHash a
// ProjectReleaseBindingRevision of spec would carry.
func ProjectReleaseBindingSpecHash(spec *openritiv1alpha1.ProjectReleaseBindingSpec) (string, error) {
	return CanonicalHash(projectReleaseBindingHashInput(spec))
}

func (projectReleaseBindingAdapter) Labels(binding *openritiv1alpha1.ProjectReleaseBinding) map[string]string {
	return map[string]string{
		LabelKeyProjectReleaseBinding:  LabelValue(binding.Name),
		labels.LabelKeyProjectName:     LabelValue(binding.Spec.Owner.ProjectName),
		labels.LabelKeyEnvironmentName: LabelValue(binding.Spec.Environment),
	}
}

func (projectReleaseBindingAdapter) Build(binding *openritiv1alpha1.ProjectReleaseBinding, number int64,
	cause openritiv1alpha1.RevisionCause, hash string) *openritiv1alpha1.ProjectReleaseBindingRevision {
	return &openritiv1alpha1.ProjectReleaseBindingRevision{
		Spec: openritiv1alpha1.ProjectReleaseBindingRevisionSpec{
			Revision:     number,
			Cause:        cause,
			SnapshotHash: hash,
			Message:      ChangeMessage(binding.Annotations),
			BindingSpec:  *ProjectReleaseBindingRecordedSpec(&binding.Spec),
		},
	}
}

// Cause classifies a ProjectReleaseBinding spec change. ProjectReleaseBindings
// have no state field, so the only spec-derived causes are Deploy (the first
// revision, or the pinned projectRelease changed) and Override (only
// environmentConfigs changed).
func (projectReleaseBindingAdapter) Cause(binding *openritiv1alpha1.ProjectReleaseBinding,
	latest *openritiv1alpha1.ProjectReleaseBindingRevision, hasLatest bool) openritiv1alpha1.RevisionCause {
	if !hasLatest || latest.Spec.BindingSpec.ProjectRelease != binding.Spec.ProjectRelease {
		return openritiv1alpha1.RevisionCauseDeploy
	}
	return openritiv1alpha1.RevisionCauseOverride
}

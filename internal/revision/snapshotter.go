// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package revision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

const (
	// LabelKeyBindingUID selects the revisions of one binding. The UID is used
	// rather than the name because label values are capped at 63 characters and
	// because a binding deleted and recreated under the same name must not pick
	// up the old binding's revisions while garbage collection catches up.
	LabelKeyBindingUID = "openchoreo.dev/binding-uid"

	// LabelKeyReleaseBinding carries the owning ReleaseBinding's name, for humans
	// and kubectl selectors. Names longer than a label value allows are shortened
	// with LabelValue.
	LabelKeyReleaseBinding = "openchoreo.dev/release-binding"

	// LabelKeyResourceReleaseBinding carries the owning ResourceReleaseBinding's name.
	LabelKeyResourceReleaseBinding = "openchoreo.dev/resource-release-binding"

	// LabelKeyProjectReleaseBinding carries the owning ProjectReleaseBinding's name.
	LabelKeyProjectReleaseBinding = "openchoreo.dev/project-release-binding"

	// AnnotationKeyBindingGeneration records the binding metadata.generation at
	// which a revision last became active: when it was created, and again each
	// time a spec it records makes it active again. The revision carrying the
	// highest value is the binding's current revision. A reconcile working from
	// a binding no newer than that (informer cache lag) must not record or
	// activate anything.
	AnnotationKeyBindingGeneration = "openchoreo.dev/binding-generation"

	// AnnotationKeyPreviousRevision records, each time a revision becomes active,
	// the number of the revision that was active just before it: "0" when there
	// was none. It is rewritten with AnnotationKeyBindingGeneration, so on the
	// current revision it names the revision a rollback without an explicit
	// target returns to (see PreviousActive). Revision numbers are never reused,
	// so it cannot name a different revision later.
	AnnotationKeyPreviousRevision = "openchoreo.dev/previous-revision"

	// maxLabelValueLength is the Kubernetes label value limit.
	maxLabelValueLength = 63

	// EventReasonRevisionReactivated is emitted on a binding when its spec
	// returns to one an earlier revision recorded and that revision becomes
	// active again.
	EventReasonRevisionReactivated = "RevisionReactivated"

	// DefaultKnownGoodWindow is how long a revision must stay Healthy before it
	// is marked known-good, when no window is configured.
	DefaultKnownGoodWindow = 60 * time.Second

	// DefaultHistoryLimit is the number of old revisions kept per binding when
	// no limit is configured, as a Deployment's revisionHistoryLimit defaults
	// to 10.
	DefaultHistoryLimit = 10
)

// Adapter supplies the kind-specific parts of recording a revision. B is the
// binding type and R the revision type it records; both are pointer types.
type Adapter[B client.Object, R client.Object] interface {
	// NewRevisionList returns an empty list of revisions.
	NewRevisionList() client.ObjectList
	// Items returns the revisions held by a list from NewRevisionList.
	Items(list client.ObjectList) []R
	// Number returns spec.revision.
	Number(rev R) int64
	// HighestRevision returns the binding's status.highestRevision.
	HighestRevision(binding B) int64
	// CurrentRevision returns the binding's status.currentRevision.
	CurrentRevision(binding B) string
	// SnapshotHash returns spec.snapshotHash.
	SnapshotHash(rev R) string
	// RecordedCause returns spec.cause.
	RecordedCause(rev R) openchoreov1alpha1.RevisionCause
	// Status returns the revision's status for in-place modification.
	Status(rev R) *openchoreov1alpha1.BindingRevisionStatus
	// HashInput returns the part of the binding spec whose changes create a revision.
	HashInput(binding B) any
	// HistoryLimit returns the binding's spec.revisionHistoryLimit, nil when unset.
	HistoryLimit(binding B) *int32
	// Labels returns the kind-specific labels for the binding's revisions.
	Labels(binding B) map[string]string
	// Build returns a revision with its spec filled in. Metadata is set by the Snapshotter.
	Build(binding B, number int64, cause openchoreov1alpha1.RevisionCause, hash string) R
	// Cause classifies a spec change from the spec alone, for changes the
	// binding's cause annotation does not decide. latest is the revision being
	// replaced, the binding's current one; hasLatest is false when the binding
	// has no revision yet.
	Cause(binding B, latest R, hasLatest bool) openchoreov1alpha1.RevisionCause
	// KnownGoodEligible reports whether the revision can become known-good. A
	// revision that undeploys is not a rollback target, however healthy.
	KnownGoodEligible(rev R) bool
}

// Options configures a Snapshotter.
type Options struct {
	// KnownGoodWindow is how long the active revision must stay Healthy before
	// it is marked known-good. Zero marks it known-good on its first Healthy
	// observation.
	KnownGoodWindow time.Duration
	// HistoryLimit is the number of old revisions kept for a binding that sets
	// no spec.revisionHistoryLimit: its Environment's limit, or else the
	// controller's. The active revision is always kept and does not count. Zero
	// or less keeps no old revisions.
	HistoryLimit int
	// Recorder receives events about the binding. Optional.
	Recorder record.EventRecorder
	// Now returns the current time. Defaults to time.Now.
	Now func() time.Time
	// APIReader reads revisions from the apiserver, bypassing the cache. Record
	// uses it to list the revisions whenever it would change which revision is
	// active, or when the cached list is behind the binding (see
	// listForRecord); status writes use it to read a revision again after a
	// conflict, and create to read a revision that already holds a name.
	// Defaults to the Client.
	APIReader client.Reader
}

// Result reports what Record did.
type Result struct {
	// Number is the revision that is active after Record, or 0 if none exists.
	Number int64
	// Name is the name of that revision, or empty if none exists. Bindings
	// publish it as status.currentRevision.
	Name string
	// Created is true when this call created the revision.
	Created bool
	// Reactivated is true when this call made an existing revision active again
	// because the binding spec returned to the one it records.
	Reactivated bool
	// Cause is the cause of a revision this call created or found already
	// created; empty when no new revision was needed.
	Cause openchoreov1alpha1.RevisionCause
	// Highest is the highest revision number the binding has recorded: its
	// status.highestRevision or any revision Record saw, whichever is higher.
	// Bindings publish it as status.highestRevision.
	Highest int64
}

// Snapshotter records each distinct binding spec as an immutable revision and
// keeps status.active pointing at the revision that records the current spec.
//
// It is idempotent: a revision's name is derived from the binding name and its
// number, so two attempts to record the same revision collide on the name and
// the second is treated as success. Revision specs are only ever written by
// Create; status is only ever written through the status subresource.
type Snapshotter[B client.Object, R client.Object] struct {
	Client  client.Client
	Scheme  *runtime.Scheme
	Adapter Adapter[B, R]
	Options
}

// Record makes the revision that records the binding's current spec the active
// one, creating it only when no revision records that spec yet.
//
// Revisions are unique per spec. When the spec returns to one an earlier
// revision recorded -- a rollback, or any change back to an identical spec --
// that revision becomes active again under its own name and number, and nothing
// is created. A spec no revision records becomes a new revision numbered one
// above the highest, carrying the binding's change message. Every other revision
// is marked inactive, and once the current spec is recorded the binding's cause
// and change-message annotations are removed.
//
// Which revision is active only changes for a binding read newer than the
// generation the current revision was activated at (AnnotationKeyBindingGeneration):
// an older read is informer cache lag and changes nothing. Every decision that
// changes the active revision -- creating one, or making one active again -- is
// made from revisions read from the apiserver (see listForRecord), so a
// revision the cache has not seen yet is never recorded a second time, nor a
// reactivation the cache has not seen yet made again.
//
// Removing the annotation patches the binding's metadata. Only the binding's
// annotations and resourceVersion are refreshed from the response, so status
// the caller has changed in memory is kept and its later status update does not
// conflict.
func (s *Snapshotter[B, R]) Record(ctx context.Context, binding B) (Result, error) {
	hash, err := CanonicalHash(s.Adapter.HashInput(binding))
	if err != nil {
		return Result{}, fmt.Errorf("hash binding spec: %w", err)
	}
	revs, err := s.listForRecord(ctx, binding, hash)
	if err != nil {
		return Result{}, err
	}
	current, hasCurrent := s.current(revs)

	result := Result{Highest: s.highest(binding, revs)}
	if hasCurrent {
		result.Number = s.Adapter.Number(current)
		result.Name = current.GetName()
	}
	// previous and previousName are the revision this call replaces, if it
	// makes another one active. The result names it until the other one is
	// confirmed active, so the binding's status.currentRevision never points at
	// a revision whose status does not read active.
	previous, previousName := result.Number, result.Name
	// fresh reports whether this binding read may change the active revision;
	// stale, whether it is older than the current revision's activation.
	fresh := !hasCurrent || binding.GetGeneration() > recordedGeneration(current)
	stale := hasCurrent && binding.GetGeneration() < recordedGeneration(current)

	// recorded reports whether a revision of the binding's current spec exists,
	// which is when the cause and change-message annotations have served their
	// purpose. A stale binding read whose spec is not recorded keeps them for the
	// reconcile that records it.
	recorded := false
	// reactivate is the existing revision this call makes active again, if any.
	var reactivate R
	if match, ok := s.matching(revs, hash); ok {
		recorded = true
		if s.Adapter.Number(match) != result.Number && fresh {
			reactivate = match
			result.Number = s.Adapter.Number(match)
			result.Name = match.GetName()
			result.Reactivated = true
		}
	} else if fresh {
		number, rev, found, created, err := s.create(ctx, binding, revs, current, hasCurrent, hash)
		if err != nil {
			return result, err
		}
		result.Number = number
		result.Name = Name(binding.GetName(), number)
		result.Created = created
		result.Highest = max(result.Highest, number)
		// A revision found already created is only projected when this client can
		// read it. Otherwise nothing is projected or trimmed now -- the revision
		// is not among revs, so projecting would leave none active -- and the
		// reconcile its creation triggers lists it and projects it then.
		if !found {
			result.Number, result.Name = previous, previousName
			return result, nil
		}
		result.Cause = s.Adapter.RecordedCause(rev)
		revs = append(revs, rev)
		recorded = s.Adapter.SnapshotHash(rev) == hash
	}

	// A revision made active again starts a new health window, even if its
	// status still reads active because deactivating it failed earlier.
	statusErr := s.projectStatus(ctx, revs, result.Number, result.Reactivated,
		s.activation(binding, revs, result.Number, previous))
	if result.Reactivated {
		// The revision is marked as the binding's current one only once its
		// status is written. Until then, the binding still reads as moving to
		// it, so a reconcile after a failed status write reactivates it again
		// and restarts its health window, instead of finding it current with a
		// window carried over from before.
		if statusErr != nil {
			result.Number, result.Name = previous, previousName
			return result, statusErr
		}
		if err := s.markActivated(ctx, reactivate, binding.GetGeneration(), previous); err != nil {
			result.Number, result.Name = previous, previousName
			return result, err
		}
		if s.Recorder != nil {
			// No revision records this change, so its message goes on the event.
			note := ""
			if msg := ChangeMessage(binding.GetAnnotations()); msg != "" {
				note = fmt.Sprintf(". Message: %q", msg)
			}
			s.Recorder.Eventf(binding, corev1.EventTypeNormal, EventReasonRevisionReactivated,
				"Revision %d (%s) is active again: the binding spec matches the one it recorded%s",
				result.Number, result.Name, note)
		}
	}
	if statusErr != nil {
		// The new revision is recorded but not confirmed active.
		result.Number, result.Name = previous, previousName
	}
	errs := []error{statusErr}
	var cleanupErr error
	if recorded {
		cleanupErr = s.clearChangeAnnotations(ctx, binding)
		errs = append(errs, cleanupErr)
	}
	// Trimmed on every call, not only after a new revision: lowering a limit
	// on the binding or its Environment creates no revision. Not trimmed from
	// a binding read older than the current revision's activation, whose limit
	// may be one the binding no longer has, nor while a revision other than the
	// active one may still be marked active, nor when the cleanup above found
	// the binding changed since it was read.
	if !stale && statusErr == nil && cleanupErr == nil {
		errs = append(errs, s.evict(ctx, binding, revs, result.Number))
	}
	return result, kerrors.NewAggregate(errs)
}

// ObserveHealth records health on the binding's active revision -- the current
// one, and only when it records the binding's current spec. Every other revision
// keeps the health it last had when it stopped being active.
//
// Health and observedAt change together, and only when the health changes.
// healthySince is set when the revision becomes Healthy, rounded up to a whole
// second as the API stores it, and cleared when it leaves Healthy. Once the
// revision has been Healthy for KnownGoodWindow it is
// marked known-good, and stays known-good whatever happens next. While that
// window is still running, ObserveHealth returns how long is left, for the
// caller to requeue after; nothing here sleeps.
func (s *Snapshotter[B, R]) ObserveHealth(ctx context.Context, binding B,
	health openchoreov1alpha1.RevisionHealth) (time.Duration, error) {
	revs, err := s.list(ctx, s.Client, binding)
	if err != nil {
		return 0, err
	}
	active, ok := s.current(revs)
	if !ok {
		return 0, nil
	}
	hash, err := CanonicalHash(s.Adapter.HashInput(binding))
	if err != nil {
		return 0, fmt.Errorf("hash binding spec: %w", err)
	}
	if s.Adapter.SnapshotHash(active) != hash {
		// The current spec has no revision yet; the health describes a spec the
		// active revision does not record.
		return 0, nil
	}
	if !s.Adapter.Status(active).Active {
		// Its status is not yet marked active, as when a write failed: its
		// health window starts once it is.
		return 0, nil
	}

	eligible := s.Adapter.KnownGoodEligible(active)
	var requeueAfter time.Duration
	err = s.updateStatus(ctx, active, func(status *openchoreov1alpha1.BindingRevisionStatus) bool {
		requeueAfter = 0
		if !status.Active {
			// Read again after a conflict, the revision is no longer active.
			return false
		}
		now := metav1.NewTime(s.now())
		changed := false

		if status.Health != health {
			status.Health = health
			status.ObservedAt = &now
			changed = true
		}
		switch {
		case health == openchoreov1alpha1.RevisionHealthHealthy && status.HealthySince == nil:
			// Stored with whole seconds, so rounded up: a start read back from
			// the API never precedes the observation, and the window never ends
			// early.
			since := metav1.NewTime(ceilSecond(now.Time))
			status.HealthySince = &since
			changed = true
		case health != openchoreov1alpha1.RevisionHealthHealthy && status.HealthySince != nil:
			status.HealthySince = nil
			changed = true
		}

		if !status.KnownGood && eligible && health == openchoreov1alpha1.RevisionHealthHealthy {
			if remaining := s.KnownGoodWindow - now.Sub(status.HealthySince.Time); s.KnownGoodWindow <= 0 || remaining <= 0 {
				status.KnownGood = true
				changed = true
			} else {
				requeueAfter = remaining
			}
		}
		return changed
	})
	if err != nil {
		return 0, fmt.Errorf("update status of revision %q: %w", active.GetName(), err)
	}
	return requeueAfter, nil
}

// Deactivate marks every revision of the binding inactive, keeping their
// health as last observed. A binding that stops applying revisions (one that
// switches to observing resources it does not manage) calls it so that no
// revision reads active while none is applied. It is safe to call on every
// reconcile: only revisions still marked active are written.
//
// While the binding's status still names a current revision -- the reconcile
// that switches it to observing -- the revisions are read from the apiserver:
// a revision reactivated by a rollback just before may still read inactive in
// the cache, and skipping it would leave it active once the caller clears the
// current revision. Later reconciles find nothing active in the cache.
func (s *Snapshotter[B, R]) Deactivate(ctx context.Context, binding B) error {
	reader := client.Reader(s.Client)
	if s.Adapter.CurrentRevision(binding) != "" {
		reader = s.reader()
	}
	revs, err := s.list(ctx, reader, binding)
	if err != nil {
		return err
	}
	return s.projectStatus(ctx, revs, 0, false, nil)
}

// listForRecord returns the binding's revisions for Record, the binding's spec
// hashing to hash. They are listed from the cache, and listed again from the
// apiserver when Record would act on what the cache could be missing:
//
//   - The binding's status names a current revision the cached list does not
//     have. Revisions and bindings are cached by separate informers, so a
//     binding whose status already counts a new revision can arrive before
//     that revision does.
//   - No cached revision records the spec, so Record would create one. The
//     revision may exist without being cached yet -- created by a reconcile
//     whose status write then failed, so the binding's status does not name
//     it -- and creating from the cached list would record the same spec
//     again under the next number.
//   - The revision recording the spec is not the cached current one, so Record
//     would make it active again. The cache may not have seen a reactivation
//     already made, and making it active a second time would restart its
//     health window; the revision it replaces, and which revisions read
//     active, are also taken from the list.
//
// In the steady state -- the spec is recorded by the cached current revision --
// the cached list is used: Record only confirms the statuses, and a status
// write from a stale copy conflicts and is retried from the apiserver (see
// updateStatus). The apiserver list also tells a revision not cached yet from
// one that was deleted.
func (s *Snapshotter[B, R]) listForRecord(ctx context.Context, binding B, hash string) ([]R, error) {
	revs, err := s.list(ctx, s.Client, binding)
	if err != nil {
		return nil, err
	}
	if !s.mayActOnStaleList(binding, revs, hash) || s.APIReader == nil {
		return revs, nil
	}
	return s.list(ctx, s.APIReader, binding)
}

// mayActOnStaleList reports whether Record, working from revs, would act on
// something a cache behind the apiserver could be missing (see listForRecord).
func (s *Snapshotter[B, R]) mayActOnStaleList(binding B, revs []R, hash string) bool {
	if name := s.Adapter.CurrentRevision(binding); name != "" &&
		!slices.ContainsFunc(revs, func(rev R) bool { return rev.GetName() == name }) {
		return true
	}
	match, ok := s.matching(revs, hash)
	if !ok {
		return true
	}
	current, _ := s.current(revs)
	return s.Adapter.Number(match) != s.Adapter.Number(current)
}

// reader returns the reader that bypasses the cache: APIReader, or the Client.
func (s *Snapshotter[B, R]) reader() client.Reader {
	if s.APIReader != nil {
		return s.APIReader
	}
	return s.Client
}

// list returns the binding's revisions, read through reader: those carrying
// its UID label whose controller reference is the binding.
func (s *Snapshotter[B, R]) list(ctx context.Context, reader client.Reader, binding B) ([]R, error) {
	list := s.Adapter.NewRevisionList()
	if err := reader.List(ctx, list,
		client.InNamespace(binding.GetNamespace()),
		client.MatchingLabels{LabelKeyBindingUID: string(binding.GetUID())},
	); err != nil {
		return nil, fmt.Errorf("list revisions: %w", err)
	}

	items := s.Adapter.Items(list)
	owned := make([]R, 0, len(items))
	for _, rev := range items {
		if ref := metav1.GetControllerOf(rev); ref != nil && ref.UID == binding.GetUID() {
			owned = append(owned, rev)
		}
	}
	return owned, nil
}

// highest returns the highest revision number the binding has recorded: its
// status.highestRevision, or the highest spec.revision among revs when a
// revision is numbered above it (one created before the status was written).
// Deleted revisions only count through the status, which is why it is kept.
func (s *Snapshotter[B, R]) highest(binding B, revs []R) int64 {
	highest := s.Adapter.HighestRevision(binding)
	for _, rev := range revs {
		highest = max(highest, s.Adapter.Number(rev))
	}
	return highest
}

// current returns the revision most recently made active: the one with the
// highest AnnotationKeyBindingGeneration, the highest spec.revision breaking
// ties. Without reactivations this is the latest revision.
func (s *Snapshotter[B, R]) current(revs []R) (R, bool) {
	var current R
	found := false
	for _, rev := range revs {
		if !found {
			current, found = rev, true
			continue
		}
		if MoreRecentlyActive(rev, s.Adapter.Number(rev), current, s.Adapter.Number(current)) {
			current = rev
		}
	}
	return current, found
}

// matching returns the revision that records the spec with this hash. Specs
// are unique per binding, so there is at most one; should there be more, the
// newest is used.
func (s *Snapshotter[B, R]) matching(revs []R, hash string) (R, bool) {
	var match R
	found := false
	for _, rev := range revs {
		if s.Adapter.SnapshotHash(rev) != hash {
			continue
		}
		if !found || s.Adapter.Number(rev) > s.Adapter.Number(match) {
			match, found = rev, true
		}
	}
	return match, found
}

// markActivated records on the revision the binding generation it became
// active at, making it the binding's current revision, and the number of the
// revision it replaces (0 for none). Only metadata is patched; the spec stays
// immutable.
func (s *Snapshotter[B, R]) markActivated(ctx context.Context, rev R, generation, previous int64) error {
	patched, ok := rev.DeepCopyObject().(R)
	if !ok {
		return fmt.Errorf("copy revision %q", rev.GetName())
	}
	annotations := make(map[string]string, len(rev.GetAnnotations())+1)
	for k, v := range rev.GetAnnotations() {
		annotations[k] = v
	}
	annotations[AnnotationKeyBindingGeneration] = strconv.FormatInt(generation, 10)
	annotations[AnnotationKeyPreviousRevision] = strconv.FormatInt(previous, 10)
	patched.SetAnnotations(annotations)
	if err := s.Client.Patch(ctx, patched, client.MergeFrom(rev)); err != nil {
		return fmt.Errorf("activate revision %q: %w", rev.GetName(), err)
	}
	rev.SetAnnotations(patched.GetAnnotations())
	rev.SetResourceVersion(patched.GetResourceVersion())
	return nil
}

// create builds and creates the binding's next revision, numbered one above
// the highest it has recorded (see highest), so each binding counts r1, r2,
// r3... on its own and never reuses the number of a deleted revision. current
// is the revision it replaces, used to classify the change.
// It returns the revision number and, when found is true, the stored revision:
// the one created, or the one that already existed under that name. found is
// false when the existing revision cannot be read yet.
//
// A name can be held by a revision no binding owns: one left behind when an
// earlier binding of the same name was deleted with its dependents orphaned.
// Garbage collection never removes it, so the revision is numbered above every
// such revision instead (see highestOrphaned). The orphaned revisions are left
// as they are: they are the deleted binding's history, not this one's.
func (s *Snapshotter[B, R]) create(ctx context.Context, binding B, revs []R, current R, hasCurrent bool,
	hash string) (number int64, rev R, found, created bool, err error) {
	number = s.highest(binding, revs) + 1
	cause := s.cause(binding, current, hasCurrent)
	previous := int64(0)
	if hasCurrent {
		previous = s.Adapter.Number(current)
	}
	// The revision it replaces is the one running: the one whose status reads
	// active. It is the current one unless a reactivation wrote its status but
	// not yet its activation annotations.
	if running, ok := s.statusActive(revs); ok {
		previous = s.Adapter.Number(running)
	}

	// Each pass that finds the name held by an orphaned revision renumbers
	// above all of them; another pass is only needed if more were orphaned
	// meanwhile.
	const maxOrphanedRenumbers = 3
	for renumbered := 0; ; renumbered++ {
		built := s.Adapter.Build(binding, number, cause, hash)
		built.SetName(Name(binding.GetName(), number))
		built.SetNamespace(binding.GetNamespace())

		revLabels := s.Adapter.Labels(binding)
		revLabels[LabelKeyBindingUID] = string(binding.GetUID())
		built.SetLabels(revLabels)
		built.SetAnnotations(map[string]string{
			AnnotationKeyBindingGeneration: strconv.FormatInt(binding.GetGeneration(), 10),
			AnnotationKeyPreviousRevision:  strconv.FormatInt(previous, 10),
		})
		if err := controllerutil.SetControllerReference(binding, built, s.Scheme); err != nil {
			return number, rev, false, false, fmt.Errorf("set owner reference on revision %q: %w", built.GetName(), err)
		}

		err := s.Client.Create(ctx, built)
		if err == nil {
			return number, built, true, true, nil
		}
		if !apierrors.IsAlreadyExists(err) {
			return number, rev, false, false, fmt.Errorf("create revision %q: %w", built.GetName(), err)
		}
		// Another attempt recorded this revision number first: a retry after a lost
		// response, or a reconcile working from a cache that had not yet seen it.
		// When it records this spec, that is success; the stored revision is read
		// back from the apiserver, never overwritten.
		existing, ok := built.DeepCopyObject().(R)
		if !ok {
			return number, rev, false, false, fmt.Errorf("copy revision %q", built.GetName())
		}
		if err := s.reader().Get(ctx, client.ObjectKeyFromObject(built), existing); err != nil {
			if apierrors.IsNotFound(err) {
				return number, rev, false, false, nil
			}
			return number, rev, false, false, fmt.Errorf("get existing revision %q: %w", built.GetName(), err)
		}
		ref := metav1.GetControllerOf(existing)
		if ref == nil && renumbered < maxOrphanedRenumbers {
			orphaned, err := s.highestOrphaned(ctx, binding)
			if err != nil {
				return number, rev, false, false, err
			}
			log.FromContext(ctx).Info("Revision names are held by revisions no binding owns; numbering above them",
				"name", built.GetName(), "highestOrphaned", orphaned)
			number = max(number, orphaned) + 1
			continue
		}
		// The name can also be held by a revision of an earlier binding with the
		// same name, deleted and recreated before garbage collection removed its
		// revisions. That revision is not ours: retry until it is gone.
		if ref == nil || ref.UID != binding.GetUID() {
			return number, rev, false, false, fmt.Errorf(
				"revision name %q is held by a revision of another binding; waiting for it to be garbage collected", built.GetName())
		}
		// A revision of this binding that records another spec: the revisions
		// this reconcile listed are out of date. It is not this spec's revision;
		// the retry lists the revisions again and numbers this spec above it.
		if s.Adapter.SnapshotHash(existing) != hash {
			return number, rev, false, false, fmt.Errorf(
				"revision %q already records a different spec; the revision list was out of date", built.GetName())
		}
		return number, existing, true, false, nil
	}
}

// highestOrphaned returns the highest number among the revisions no binding
// owns whose names this binding's revisions would take, read from the
// apiserver: the revisions of an earlier binding with the same name, deleted
// with its dependents orphaned. They carry the earlier binding's labels, so
// they are found by the binding-name label and matched on their name.
func (s *Snapshotter[B, R]) highestOrphaned(ctx context.Context, binding B) (int64, error) {
	selector := client.MatchingLabels{}
	for k, v := range s.Adapter.Labels(binding) {
		if k == LabelKeyReleaseBinding || k == LabelKeyResourceReleaseBinding || k == LabelKeyProjectReleaseBinding {
			selector[k] = v
		}
	}
	list := s.Adapter.NewRevisionList()
	if err := s.reader().List(ctx, list, client.InNamespace(binding.GetNamespace()), selector); err != nil {
		return 0, fmt.Errorf("list orphaned revisions: %w", err)
	}
	var highest int64
	for _, rev := range s.Adapter.Items(list) {
		n := s.Adapter.Number(rev)
		if metav1.GetControllerOf(rev) == nil && rev.GetName() == Name(binding.GetName(), n) {
			highest = max(highest, n)
		}
	}
	return highest, nil
}

// cause classifies the change. A Promote cause annotation decides a binding's
// first revision; anything else is classified by the adapter from the spec.
func (s *Snapshotter[B, R]) cause(binding B, current R, hasCurrent bool) openchoreov1alpha1.RevisionCause {
	if !hasCurrent && openchoreov1alpha1.RevisionCause(
		binding.GetAnnotations()[openchoreov1alpha1.AnnotationKeyRevisionCause]) == openchoreov1alpha1.RevisionCausePromote {
		return openchoreov1alpha1.RevisionCausePromote
	}
	return s.Adapter.Cause(binding, current, hasCurrent)
}

// changeAnnotations are set on a binding to describe one change and removed
// once a revision records it.
var changeAnnotations = []string{
	openchoreov1alpha1.AnnotationKeyRevisionCause,
	openchoreov1alpha1.AnnotationKeyChangeMessage,
}

// clearChangeAnnotations removes the cause and change-message annotations from
// the binding, if it has any. The patch is applied to a copy; only annotations
// and resourceVersion are carried back to binding.
//
// The patch carries the binding's resourceVersion. If the binding changed after
// it was read -- a new spec and change message written meanwhile -- the patch
// fails with a conflict instead of removing annotations meant for that newer
// change; the next reconcile records the newer spec and removes them then.
func (s *Snapshotter[B, R]) clearChangeAnnotations(ctx context.Context, binding B) error {
	current := binding.GetAnnotations()
	found := false
	for _, k := range changeAnnotations {
		if _, ok := current[k]; ok {
			found = true
		}
	}
	if !found {
		return nil
	}

	patched, ok := binding.DeepCopyObject().(client.Object)
	if !ok {
		return fmt.Errorf("copy binding %q", binding.GetName())
	}
	remaining := make(map[string]string, len(current))
	for k, v := range current {
		if !slices.Contains(changeAnnotations, k) {
			remaining[k] = v
		}
	}
	patched.SetAnnotations(remaining)

	if err := s.Client.Patch(ctx, patched, client.MergeFromWithOptions(binding, client.MergeFromWithOptimisticLock{})); err != nil {
		return fmt.Errorf("remove revision change annotations: %w", err)
	}
	binding.SetAnnotations(patched.GetAnnotations())
	binding.SetResourceVersion(patched.GetResourceVersion())
	return nil
}

// projectStatus makes the revision numbered active the only active revision;
// 0 makes none active. A revision becoming active starts at health
// Progressing: a new one, and one made active again, since its spec is being
// applied anew. restart starts the active revision over in the same way even
// when its status already reads active, as it does when deactivating it failed
// before it was made active again. Its known-good mark is kept. A revision that
// stops being active keeps its health as last observed. Only revisions whose
// status changes are written, so this is safe to run on every reconcile.
//
// The other revisions are marked inactive before the active one is marked
// active, so a client reading between the writes sees at most one active
// revision, never the old and the new together. When a deactivation fails, the
// active one is not written and the error is returned, so a retry completes the
// deactivation first.
func (s *Snapshotter[B, R]) projectStatus(ctx context.Context, revs []R, active int64, restart bool,
	activation *openchoreov1alpha1.RevisionActivation) error {
	var errs []error
	project := func(rev R, want bool) {
		err := s.updateStatus(ctx, rev, func(status *openchoreov1alpha1.BindingRevisionStatus) bool {
			start := want && (restart || !status.Active || status.Health == "")
			if status.Active == want && !start {
				return false
			}
			if start {
				now := metav1.NewTime(s.now())
				status.Health = openchoreov1alpha1.RevisionHealthProgressing
				status.ObservedAt = &now
				status.HealthySince = nil
				if activation != nil {
					status.Activations = recordActivation(status.Activations, *activation, now)
				}
			}
			status.Active = want
			return true
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("update status of revision %q: %w", rev.GetName(), err))
		}
	}
	for _, rev := range revs {
		if s.Adapter.Number(rev) != active {
			project(rev, false)
		}
	}
	if len(errs) > 0 {
		return kerrors.NewAggregate(errs)
	}
	for _, rev := range revs {
		if s.Adapter.Number(rev) == active {
			project(rev, true)
		}
	}
	return kerrors.NewAggregate(errs)
}

// activation describes the revision numbered active becoming the binding's
// active revision: at the binding's generation, with the binding's change
// message, replacing the revision that was running. That is the one whose
// status reads active, or else previous, the binding's current revision.
func (s *Snapshotter[B, R]) activation(binding B, revs []R, active, previous int64) *openchoreov1alpha1.RevisionActivation {
	replaced := previous
	if running, ok := s.statusActive(revs); ok && s.Adapter.Number(running) != active {
		replaced = s.Adapter.Number(running)
	}
	if replaced == active {
		replaced = 0
	}
	return &openchoreov1alpha1.RevisionActivation{
		BindingGeneration: binding.GetGeneration(),
		ReplacedRevision:  replaced,
		Message:           ChangeMessage(binding.GetAnnotations()),
	}
}

// recordActivation returns activations with a, made at now, added first and
// only the newest MaxRevisionActivations kept. An activation at the binding
// generation of the newest one already recorded is a retry of it -- a
// reactivation whose status was written but whose activation annotations were
// not -- and is not added again.
func recordActivation(activations []openchoreov1alpha1.RevisionActivation, a openchoreov1alpha1.RevisionActivation,
	now metav1.Time) []openchoreov1alpha1.RevisionActivation {
	if len(activations) > 0 && activations[0].BindingGeneration == a.BindingGeneration {
		return activations
	}
	a.ActivatedAt = now
	out := make([]openchoreov1alpha1.RevisionActivation, 0, min(len(activations)+1, openchoreov1alpha1.MaxRevisionActivations))
	out = append(out, a)
	for _, prev := range activations {
		if len(out) == openchoreov1alpha1.MaxRevisionActivations {
			break
		}
		out = append(out, prev)
	}
	return out
}

// updateStatus applies mutate to the revision's status and writes it through
// the status subresource when mutate reports a change. On a conflict it reads
// the revision again from the apiserver -- the cache returns the same stale
// copy until its watch catches up -- and reapplies mutate to the fresh status,
// so concurrent writers never overwrite each other's changes.
func (s *Snapshotter[B, R]) updateStatus(ctx context.Context, rev R,
	mutate func(status *openchoreov1alpha1.BindingRevisionStatus) bool) error {
	first := true
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if !first {
			if err := s.reader().Get(ctx, client.ObjectKeyFromObject(rev), rev); err != nil {
				return err
			}
		}
		first = false
		if !mutate(s.Adapter.Status(rev)) {
			return nil
		}
		return s.Client.Status().Update(ctx, rev)
	})
}

// evict deletes the binding's oldest revisions beyond its history limit (see
// historyLimit and SelectEvictions), keeping the active revision -- the one
// numbered active, as Record found it -- and the newest limit others.
//
// The highest-numbered revision is kept even when selected while its number is
// above the binding's status.highestRevision: until that number is persisted,
// the revision is the only record that it was used, and deleting it would let
// a later revision take the same number. It goes on a later call, once the
// status is written.
//
// revs is the binding's revisions as listed for this call, so a revision deleted
// earlier does not count. Each delete is conditional on the revision's UID and
// resourceVersion as listed: a revision that changed since, such as one made
// active again, is left for the next reconcile to judge, and one already gone is
// not an error.
func (s *Snapshotter[B, R]) evict(ctx context.Context, binding B, revs []R, active int64) error {
	byName := make(map[string]R, len(revs))
	candidates := make([]EvictionCandidate, 0, len(revs))
	for _, rev := range revs {
		byName[rev.GetName()] = rev
		candidates = append(candidates, EvictionCandidate{
			Name:      rev.GetName(),
			Number:    s.Adapter.Number(rev),
			Active:    s.Adapter.Number(rev) == active,
			KnownGood: s.Adapter.Status(rev).KnownGood,
		})
	}

	var errs []error
	highestListed := int64(0)
	for _, c := range candidates {
		highestListed = max(highestListed, c.Number)
	}
	persisted := s.Adapter.HighestRevision(binding)
	evictions := SelectEvictions(candidates, s.historyLimit(binding))
	if len(evictions) > 0 {
		// The limit is the one binding was read with. Deleting is not undone, so
		// trim only while that read is current: a binding changed since, for
		// example with a raised limit, is trimmed by the reconcile that change
		// triggers.
		if current, err := s.bindingIsCurrent(ctx, binding); err != nil || !current {
			return err
		}
	}
	for _, c := range evictions {
		if c.Number == highestListed && c.Number > persisted {
			continue
		}
		rev := byName[c.Name]
		uid, resourceVersion := rev.GetUID(), rev.GetResourceVersion()
		err := s.Client.Delete(ctx, rev, client.Preconditions{UID: &uid, ResourceVersion: &resourceVersion})
		if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			errs = append(errs, fmt.Errorf("delete revision %q: %w", c.Name, err))
		}
	}
	return kerrors.NewAggregate(errs)
}

// bindingIsCurrent reports whether binding, as read, is still the stored
// binding: it reads it again through the API reader, past the cache, and
// compares resourceVersions. A binding already deleted is not current. One
// that carries no resourceVersion was not read from the API, so there is
// nothing to compare.
func (s *Snapshotter[B, R]) bindingIsCurrent(ctx context.Context, binding B) (bool, error) {
	if binding.GetResourceVersion() == "" {
		return true, nil
	}
	live, ok := binding.DeepCopyObject().(B)
	if !ok {
		return false, fmt.Errorf("copy binding %q", binding.GetName())
	}
	if err := s.reader().Get(ctx, client.ObjectKeyFromObject(binding), live); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("read binding %q before trimming its revisions: %w", binding.GetName(), err)
	}
	return live.GetResourceVersion() == binding.GetResourceVersion(), nil
}

// historyLimit returns the number of old revisions kept for binding: its
// spec.revisionHistoryLimit when set, otherwise HistoryLimit. Never negative.
func (s *Snapshotter[B, R]) historyLimit(binding B) int {
	if limit := s.Adapter.HistoryLimit(binding); limit != nil {
		return max(int(*limit), 0)
	}
	return max(s.HistoryLimit, 0)
}

// statusActive returns the revision whose status reads active, when exactly
// one does.
func (s *Snapshotter[B, R]) statusActive(revs []R) (R, bool) {
	var found R
	n := 0
	for _, rev := range revs {
		if s.Adapter.Status(rev).Active {
			found = rev
			n++
		}
	}
	return found, n == 1
}

// ceilSecond returns t rounded up to a whole second.
func ceilSecond(t time.Time) time.Time {
	if r := t.Truncate(time.Second); !r.Equal(t) {
		return r.Add(time.Second)
	}
	return t
}

// now returns the current time from Options.Now, or time.Now.
func (s *Snapshotter[B, R]) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// MoreRecentlyActive reports whether revision a, numbered aNumber, became
// active more recently than revision b, numbered bNumber: it carries a higher
// AnnotationKeyBindingGeneration, or the same one and a higher number. The
// binding's current revision is the one no other revision is more recently
// active than. Callers outside the controller use it to find that revision
// the same way the controller does.
func MoreRecentlyActive(a client.Object, aNumber int64, b client.Object, bNumber int64) bool {
	ga, gb := recordedGeneration(a), recordedGeneration(b)
	return ga > gb || (ga == gb && aNumber > bNumber)
}

// recordedGeneration returns the binding generation a revision last became
// active at, or 0 if it is not recorded.
func recordedGeneration(rev client.Object) int64 {
	gen, err := strconv.ParseInt(rev.GetAnnotations()[AnnotationKeyBindingGeneration], 10, 64)
	if err != nil {
		return 0
	}
	return gen
}

// LabelValue returns s if it is a valid label value, and otherwise a stable
// shortened form: a prefix of s followed by "-" and 10 hex characters of the
// SHA-256 of s. Kubernetes object names only contain characters that are
// valid in label values, so the result is valid for any object name.
func LabelValue(s string) string {
	if len(s) <= maxLabelValueLength {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	hash := hex.EncodeToString(sum[:])[:10]
	prefix := strings.TrimRight(s[:maxLabelValueLength-len(hash)-1], "-._")
	return prefix + "-" + hash
}

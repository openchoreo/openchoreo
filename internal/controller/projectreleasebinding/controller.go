// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package projectreleasebinding

import (
	"context"
	"errors"
	"fmt"
	"time"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/controller"
	projectpipeline "github.com/openchoreo/openchoreo/internal/pipeline/project"
	"github.com/openchoreo/openchoreo/internal/revision"
)

// Reconciler reconciles a ProjectReleaseBinding object.
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Pipeline renders the inlined (Cluster)ProjectType resources for a
	// single ProjectReleaseBinding. The instance holds CEL env and program
	// caches; reuse it across reconciles to keep them warm.
	Pipeline *projectpipeline.Pipeline

	// CELCostLimit bounds the accumulated cost of a single CEL expression.
	// Zero selects the template engine's built-in default.
	CELCostLimit uint64

	// RenderTimeout bounds each rendering step of a reconcile separately, not the
	// reconcile as a whole: a reconcile that renders more than once spends the
	// timeout again at each step. Zero disables the deadline. It is handed to the
	// pipeline at construction; the pipeline derives the deadline per entry point.
	RenderTimeout time.Duration

	// RevisionKnownGoodWindow is how long a revision must stay Healthy before it
	// is marked known-good. Zero marks it known-good on its first Healthy observation.
	RevisionKnownGoodWindow time.Duration

	// RevisionHistoryLimit is the number of old ProjectReleaseBindingRevisions kept
	// per binding, for bindings whose spec sets no revisionHistoryLimit and whose
	// Environment sets no projectRevisionHistoryLimit: the controller's
	// --project-revision-history-limit.
	// Zero keeps no old revision.
	RevisionHistoryLimit int

	// Recorder records events on ProjectReleaseBindings, such as a revision
	// history that protected revisions keep above the limit. Set by SetupWithManager.
	Recorder record.EventRecorder

	// APIReader reads from the apiserver, bypassing the cache. Revision
	// recording uses it when the revision cache is behind a binding. Set by
	// SetupWithManager; when nil, the cached Client is used.
	APIReader client.Reader
}

// +kubebuilder:rbac:groups=openchoreo.dev,resources=projectreleasebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openchoreo.dev,resources=projectreleasebindings/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=projectreleasebindings/finalizers,verbs=update
// +kubebuilder:rbac:groups=openchoreo.dev,resources=projectreleasebindingrevisions,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=openchoreo.dev,resources=projectreleasebindingrevisions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=projectreleases,verbs=get;list;watch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=environments,verbs=get;list;watch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=dataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=clusterdataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=projects,verbs=get;list;watch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=renderedreleases,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	binding := &openchoreov1alpha1.ProjectReleaseBinding{}
	if err := r.Get(ctx, req.NamespacedName, binding); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get ProjectReleaseBinding")
		return ctrl.Result{}, err
	}

	old := binding.DeepCopy()

	// Under deletion: run the cleanup finalizer so the owned RenderedRelease is
	// torn down (and its data-plane resources cleaned up via the still-present
	// Environment) before the binding is garbage collected.
	if !binding.DeletionTimestamp.IsZero() {
		return r.finalize(ctx, old, binding)
	}

	// Ensure the cleanup finalizer is present before reconciling so deletion is
	// always gated on RenderedRelease teardown.
	if added, err := r.ensureFinalizer(ctx, binding); err != nil || added {
		return ctrl.Result{}, err
	}

	return r.reconcile(ctx, binding)
}

// reconcile hands Observe mode to reconcileObserve. In Manage mode it validates
// the pinned ProjectRelease (existence, owner agreement),
// resolves the binding's environment / dataplane / project, renders the
// inlined (Cluster)ProjectType resources via the project pipeline, validates
// the rendered output (mandatory project namespace present, no duplicate
// resources), and emits a RenderedRelease owned by this binding. Resource
// readiness aggregation and finalizer handling land in later Phase 4 commits.
func (r *Reconciler) reconcile(ctx context.Context, binding *openchoreov1alpha1.ProjectReleaseBinding) (result ctrl.Result, rErr error) {
	logger := log.FromContext(ctx)

	old := binding.DeepCopy()

	// Deferred status write: aggregate Ready (so every exit path produces
	// it), skip the API call when nothing changed, aggregate errors with any
	// returned by the body.
	defer func() {
		r.setReadyCondition(binding)
		if apiequality.Semantic.DeepEqual(old.Status, binding.Status) {
			return
		}
		if err := r.Status().Update(ctx, binding); err != nil {
			logger.Error(err, "Failed to update ProjectReleaseBinding status")
			rErr = kerrors.NewAggregate([]error{rErr, err})
		}
	}()

	if binding.Spec.IsObserve() {
		return ctrl.Result{}, r.reconcileObserve(ctx, binding)
	}

	if binding.Spec.ProjectRelease == "" {
		markSyncedFalse(binding, ReasonProjectReleaseNotSet,
			"spec.projectRelease is unset; pin a ProjectRelease to deploy this binding")
		return ctrl.Result{}, nil
	}

	release := &openchoreov1alpha1.ProjectRelease{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      binding.Spec.ProjectRelease,
		Namespace: binding.Namespace,
	}, release); err != nil {
		if apierrors.IsNotFound(err) {
			markSyncedFalse(binding, ReasonProjectReleaseNotFound,
				fmt.Sprintf("ProjectRelease %q not found", binding.Spec.ProjectRelease))
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get ProjectRelease", "projectRelease", binding.Spec.ProjectRelease)
		return ctrl.Result{}, err
	}

	if release.Spec.Owner.ProjectName != binding.Spec.Owner.ProjectName {
		markSyncedFalse(binding, ReasonInvalidReleaseConfiguration,
			fmt.Sprintf("binding owner (project: %q) does not match ProjectRelease owner (project: %q)",
				binding.Spec.Owner.ProjectName, release.Spec.Owner.ProjectName))
		return ctrl.Result{}, nil
	}

	environment, dataPlane, project, err := r.fetchSupportingResources(ctx, binding)
	if err != nil {
		return ctrl.Result{}, err
	}
	if environment == nil {
		// fetchSupportingResources already marked Synced=False; the deferred
		// aggregator handles Ready.
		return ctrl.Result{}, nil
	}

	// Record the validated spec as a revision before rendering. A revision error
	// does not block the rollout: it is returned once the rest of the reconcile
	// has run. Revisions are recorded in Manage mode only; Observe mode returned
	// above, as it applies nothing.
	snapshotter := revision.NewProjectReleaseBindingSnapshotter(r.Client, r.Scheme, revision.Options{
		KnownGoodWindow: r.RevisionKnownGoodWindow,
		// A binding that sets no spec.revisionHistoryLimit takes the
		// Environment's limit, and when that is unset too, the controller's.
		HistoryLimit: revision.EnvironmentHistoryLimit(environment, revision.ProjectLimit, r.RevisionHistoryLimit),
		Recorder:     r.Recorder,
		APIReader:    r.APIReader,
	})
	// The RenderedRelease this reconcile writes, once it has one, and whether
	// rendering or writing it failed for a reason a retry does not fix; the
	// revision health is judged from them (see observeRevisionHealth).
	var (
		rendered   *openchoreov1alpha1.RenderedRelease
		syncFailed bool
	)
	revResult, revErr := snapshotter.Record(ctx, binding)
	// Point the binding at its active revision and record the highest revision
	// number it has used; persisted with the rest of the status by the deferred
	// update.
	if revResult.Name != "" {
		binding.Status.CurrentRevision = revResult.Name
	}
	binding.Status.HighestRevision = max(binding.Status.HighestRevision, revResult.Highest)
	if revErr != nil {
		logger.Error(revErr, "Failed to record ProjectReleaseBinding revision")
		defer func() {
			rErr = kerrors.NewAggregate([]error{rErr, fmt.Errorf("record revision: %w", revErr)})
		}()
	} else {
		switch {
		case revResult.Created:
			logger.Info("Recorded ProjectReleaseBinding revision",
				"revision", revResult.Number, "cause", revResult.Cause)
		case revResult.Reactivated:
			logger.Info("Reactivated ProjectReleaseBinding revision", "revision", revResult.Number)
		}
	}
	if revResult.Name != "" {
		// The active revision follows the binding's health as this reconcile
		// leaves it, on every return path below, including errors. Deferred
		// before the status write's defer runs, so it sees the conditions
		// evaluateReadiness set.
		defer func() {
			requeueAfter, healthErr := r.observeRevisionHealth(ctx, snapshotter, binding, rendered, syncFailed)
			if healthErr != nil {
				logger.Error(healthErr, "Failed to update ProjectReleaseBinding revision health")
				rErr = kerrors.NewAggregate([]error{rErr, fmt.Errorf("record revision health: %w", healthErr)})
				return
			}
			if requeueAfter > 0 && (result.RequeueAfter == 0 || requeueAfter < result.RequeueAfter) {
				result.RequeueAfter = requeueAfter
			}
		}()
	}

	rr, err := r.renderAndEmit(ctx, binding, release, environment, dataPlane, project)
	// renderAndEmit returns no RenderedRelease when rendering or writing it
	// failed: with no error when retrying cannot help (a render error, an
	// ownership conflict), and otherwise with the error.
	syncFailed = rr == nil && (err == nil || !revision.Retryable(err))
	if _, ok := errors.AsType[*transientRenderError](err); ok {
		// Synced is False; the deferred aggregator handles Ready.
		return ctrl.Result{}, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if rr == nil {
		// renderAndEmit already marked Synced=False; the deferred aggregator
		// handles Ready.
		return ctrl.Result{}, nil
	}
	rendered = rr

	r.evaluateReadiness(binding, rr)
	return ctrl.Result{}, nil
}

// observeRevisionHealth maps what this reconcile did with the binding's spec
// to a revision health and records it on the active revision. It returns how
// long until that revision can become known-good, if it is waiting for that.
//
// As for the other binding kinds, health is only judged from what this
// reconcile found out: syncFailed (rendering or writing the RenderedRelease
// failed for a reason a retry does not fix) fails the revision, and rendered --
// the RenderedRelease this reconcile wrote, the object readiness was evaluated
// from -- decides otherwise. A reconcile that did neither records nothing; the
// revision keeps the health it last had. A namespace not yet ready holds the
// revision at Progressing: the project's resources are applied into it.
func (r *Reconciler) observeRevisionHealth(
	ctx context.Context,
	snapshotter *revision.Snapshotter[*openchoreov1alpha1.ProjectReleaseBinding, *openchoreov1alpha1.ProjectReleaseBindingRevision],
	binding *openchoreov1alpha1.ProjectReleaseBinding,
	rendered *openchoreov1alpha1.RenderedRelease,
	syncFailed bool,
) (time.Duration, error) {
	if rendered == nil && !syncFailed {
		return 0, nil
	}
	observation := revision.Observation{
		Generation:      binding.Generation,
		Conditions:      binding.Status.Conditions,
		SyncFailed:      syncFailed,
		HoldConditions:  []string{string(ConditionNamespaceReady)},
		RenderedRelease: rendered,
	}
	return snapshotter.ObserveHealth(ctx, binding, observation.Health())
}

// markSyncedFalse marks Synced=False and forces NamespaceReady and
// ResourcesReady to Unknown. Per-axis sub-conditions written by a previous
// successful reconcile would otherwise stay True after upstream validation
// breaks (snapshot deleted, environment removed, render now failing),
// giving a misleading status. Unknown signals "cannot evaluate" until
// Synced returns to True.
func markSyncedFalse(binding *openchoreov1alpha1.ProjectReleaseBinding,
	reason controller.ConditionReason, message string) {
	controller.MarkFalseCondition(binding, ConditionSynced, reason, message)
	controller.MarkUnknownCondition(binding, ConditionNamespaceReady, ReasonSyncedNotReady,
		"NamespaceReady cannot be evaluated until Synced=True")
	controller.MarkUnknownCondition(binding, ConditionResourcesReady, ReasonSyncedNotReady,
		"ResourcesReady cannot be evaluated until Synced=True")
}

// setReadyCondition aggregates Synced, NamespaceReady, and ResourcesReady
// into the top-level Ready. Ready=True only when all three sub-conditions
// are True; otherwise Ready=False inherits the failing sub-condition's
// Reason and Message in iteration order.
func (r *Reconciler) setReadyCondition(binding *openchoreov1alpha1.ProjectReleaseBinding) {
	synced := meta.FindStatusCondition(binding.Status.Conditions, string(ConditionSynced))
	nsReady := meta.FindStatusCondition(binding.Status.Conditions, string(ConditionNamespaceReady))
	resReady := meta.FindStatusCondition(binding.Status.Conditions, string(ConditionResourcesReady))

	if isTrue(synced) && isTrue(nsReady) && isTrue(resReady) {
		controller.MarkTrueCondition(binding, ConditionReady, ReasonReady,
			"ProjectReleaseBinding is ready")
		return
	}

	for _, c := range []*metav1.Condition{synced, nsReady, resReady} {
		if c == nil || c.Status == metav1.ConditionTrue {
			continue
		}
		controller.MarkFalseCondition(binding, ConditionReady,
			controller.ConditionReason(c.Reason), c.Message)
		return
	}

	controller.MarkFalseCondition(binding, ConditionReady, ReasonSyncedNotReady,
		"Awaiting sub-condition evaluation")
}

func isTrue(c *metav1.Condition) bool {
	return c != nil && c.Status == metav1.ConditionTrue
}

// SetupWithManager sets up the controller with the Manager. The binding
// owns its emitted RenderedRelease so DP-side status updates re-enqueue the
// binding for readiness aggregation. Watches on DataPlane / ClusterDataPlane
// / Environment / Project recover the bootstrap-ordering case where a
// binding settles into a "*NotFound" Synced=False state because one of
// those upstream resources lands after the binding is created.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.APIReader == nil {
		r.APIReader = mgr.GetAPIReader()
	}
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorderFor("projectreleasebinding-controller")
	}
	if r.Pipeline == nil {
		r.Pipeline = projectpipeline.NewPipeline(
			projectpipeline.WithCostLimit(r.CELCostLimit),
			projectpipeline.WithRenderTimeout(r.RenderTimeout),
		)
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&openchoreov1alpha1.ProjectReleaseBinding{}).
		Owns(&openchoreov1alpha1.RenderedRelease{}).
		// Revisions are listed from the cache when recording. Their spec never
		// changes, so the predicate passes only create and delete events and the
		// controller's own status writes on revisions do not re-trigger it.
		Owns(&openchoreov1alpha1.ProjectReleaseBindingRevision{},
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		// Environments are watched for every change, which includes their
		// projectRevisionHistoryLimit: a change to it trims the histories of
		// the bindings that set none.
		Watches(&openchoreov1alpha1.DataPlane{},
			handler.EnqueueRequestsFromMapFunc(r.listBindingsForDataPlane)).
		Watches(&openchoreov1alpha1.ClusterDataPlane{},
			handler.EnqueueRequestsFromMapFunc(r.listBindingsForClusterDataPlane)).
		Watches(&openchoreov1alpha1.Environment{},
			handler.EnqueueRequestsFromMapFunc(r.listBindingsForEnvironment)).
		Watches(&openchoreov1alpha1.Project{},
			handler.EnqueueRequestsFromMapFunc(r.listBindingsForProject)).
		Named("projectreleasebinding").
		Complete(r)
}

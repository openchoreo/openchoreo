// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package resourcereleasebinding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/controller"
	"github.com/openriti-platform/openriti/internal/controller/projectreleasebinding"
	"github.com/openriti-platform/openriti/internal/controller/renderedrelease"
	dpkubernetes "github.com/openriti-platform/openriti/internal/dataplane/kubernetes"
	"github.com/openriti-platform/openriti/internal/labels"
	"github.com/openriti-platform/openriti/internal/localdevaddresses"
	resourcepipeline "github.com/openriti-platform/openriti/internal/pipeline/resource"
	"github.com/openriti-platform/openriti/internal/revision"
	"github.com/openriti-platform/openriti/internal/template"
)

const ownershipConflictMarker = "RenderedRelease exists but is not owned by this binding"

// Reconciler reconciles a ResourceReleaseBinding object.
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// Pipeline renders ResourceType templates and resolves outputs. The
	// instance holds CEL env and program caches; reuse it across reconciles
	// to keep them warm.
	Pipeline *resourcepipeline.Pipeline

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

	// RevisionHistoryLimit is the number of old ResourceReleaseBindingRevisions kept
	// per binding, for bindings whose spec sets no revisionHistoryLimit and whose
	// Environment sets no resourceRevisionHistoryLimit: the controller's
	// --resource-revision-history-limit.
	// Zero keeps no old revision.
	RevisionHistoryLimit int

	// Recorder records events on ResourceReleaseBindings, such as a revision
	// history that protected revisions keep above the limit. Set by SetupWithManager.
	Recorder record.EventRecorder

	// APIReader reads from the apiserver, bypassing the cache. Revision
	// recording uses it when the revision cache is behind a binding. Set by
	// SetupWithManager; when nil, the cached Client is used.
	APIReader client.Reader
}

// +kubebuilder:rbac:groups=openriti.dev,resources=resourcereleasebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openriti.dev,resources=resourcereleasebindings/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openriti.dev,resources=resourcereleasebindings/finalizers,verbs=update
// +kubebuilder:rbac:groups=openriti.dev,resources=resourcereleasebindingrevisions,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=openriti.dev,resources=resourcereleasebindingrevisions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openriti.dev,resources=resourcereleases,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=projectreleasebindings,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=environments,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=dataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterdataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=renderedreleases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	binding := &openritiv1alpha1.ResourceReleaseBinding{}
	if err := r.Get(ctx, req.NamespacedName, binding); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get ResourceReleaseBinding")
		return ctrl.Result{}, err
	}

	old := binding.DeepCopy()

	if !binding.DeletionTimestamp.IsZero() {
		return r.finalize(ctx, old, binding)
	}

	if added, err := r.ensureFinalizer(ctx, binding); err != nil || added {
		return ctrl.Result{}, err
	}

	return r.reconcile(ctx, old, binding)
}

// reconcile is the live-object path. Observe mode goes to reconcileObserve;
// Manage mode validates, renders, emits the RenderedRelease, and resolves
// outputs and readiness.
func (r *Reconciler) reconcile(ctx context.Context, old, binding *openritiv1alpha1.ResourceReleaseBinding) (result ctrl.Result, rErr error) {
	logger := log.FromContext(ctx)

	// Deferred status write: aggregate Ready (so every exit path produces it),
	// skip the API call when nothing changed, aggregate errors with any
	// returned by the body. observedGeneration is set per-condition by
	// MarkTrueCondition / MarkFalseCondition (project convention); the status
	// type has no top-level ObservedGeneration field.
	defer func() {
		r.setReadyCondition(binding)
		if apiequality.Semantic.DeepEqual(old.Status, binding.Status) {
			return
		}
		if err := r.Status().Update(ctx, binding); err != nil {
			logger.Error(err, "Failed to update ResourceReleaseBinding status")
			rErr = kerrors.NewAggregate([]error{rErr, err})
		}
	}()

	if binding.Spec.IsObserve() {
		return ctrl.Result{}, r.reconcileObserve(ctx, binding)
	}
	if err := r.stopObservingUnlessAllowed(ctx, binding); err != nil {
		return ctrl.Result{}, err
	}

	// The namespace comes from the project's ProjectReleaseBinding. Under an
	// observed one, or while it is unsettled, nothing is rendered or applied.
	dataPlaneNamespace, held, why, err := projectreleasebinding.ManagedNamespace(ctx, r.Client,
		binding.Namespace, binding.Spec.Owner.ProjectName, binding.Spec.Environment)
	if err != nil {
		return ctrl.Result{}, err
	}
	if dataPlaneNamespace == "" {
		markSyncedFalse(binding, held, why)
		return ctrl.Result{}, nil
	}

	if binding.Spec.ResourceRelease == "" {
		markSyncedFalse(binding, ReasonResourceReleaseNotSet,
			"spec.resourceRelease is unset; pin a ResourceRelease to deploy this binding")
		return ctrl.Result{}, nil
	}

	release := &openritiv1alpha1.ResourceRelease{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      binding.Spec.ResourceRelease,
		Namespace: binding.Namespace,
	}, release); err != nil {
		if apierrors.IsNotFound(err) {
			markSyncedFalse(binding, ReasonResourceReleaseNotFound,
				fmt.Sprintf("ResourceRelease %q not found", binding.Spec.ResourceRelease))
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get ResourceRelease", "resourceRelease", binding.Spec.ResourceRelease)
		return ctrl.Result{}, err
	}

	if err := validateReleaseOwner(release, binding); err != nil {
		markSyncedFalse(binding, ReasonInvalidReleaseConfiguration, err.Error())
		return ctrl.Result{}, nil
	}

	environment := &openritiv1alpha1.Environment{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      binding.Spec.Environment,
		Namespace: binding.Namespace,
	}, environment); err != nil {
		if apierrors.IsNotFound(err) {
			markSyncedFalse(binding, ReasonEnvironmentNotFound,
				fmt.Sprintf("Environment %q not found", binding.Spec.Environment))
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Environment", "environment", binding.Spec.Environment)
		return ctrl.Result{}, err
	}

	dataPlaneResult, err := controller.GetDataPlaneFromRef(ctx, r.Client, environment.Namespace, environment.Spec.DataPlaneRef)
	if err != nil {
		if apierrors.IsNotFound(err) {
			markSyncedFalse(binding, ReasonDataPlaneNotFound,
				fmt.Sprintf("DataPlane not found for environment %q", environment.Name))
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to resolve DataPlane", "environment", environment.Name)
		return ctrl.Result{}, err
	}
	dataPlane := dataPlaneResult.ToDataPlane()

	// Fetch owning Resource and Project for their UIDs (used in label
	// metadata exposed to PE templates and applied to DP-side objects).
	// Mirrors the releasebinding precedent at controller.go:178-209.
	resource := &openritiv1alpha1.Resource{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      binding.Spec.Owner.ResourceName,
		Namespace: binding.Namespace,
	}, resource); err != nil {
		if apierrors.IsNotFound(err) {
			markSyncedFalse(binding, ReasonResourceNotFound,
				fmt.Sprintf("Resource %q not found", binding.Spec.Owner.ResourceName))
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Resource", "resource", binding.Spec.Owner.ResourceName)
		return ctrl.Result{}, err
	}

	project := &openritiv1alpha1.Project{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      binding.Spec.Owner.ProjectName,
		Namespace: binding.Namespace,
	}, project); err != nil {
		if apierrors.IsNotFound(err) {
			markSyncedFalse(binding, ReasonProjectNotFound,
				fmt.Sprintf("Project %q not found", binding.Spec.Owner.ProjectName))
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Project", "project", binding.Spec.Owner.ProjectName)
		return ctrl.Result{}, err
	}

	// Seed one cost budget for the whole reconcile so manifest rendering, output
	// resolution and every readyWhen evaluation draw from the same pool. The budget is an
	// inert context value carrying no deadline, so it rides ctx from here on rather than
	// needing a second context threaded to whatever renders.
	ctx = template.WithReconcileBudget(ctx, r.CELCostLimit)

	// Record the validated spec as a revision before rendering. A revision error
	// does not block the rollout: it is returned once the rest of the reconcile
	// has run. Returning an error makes controller-runtime requeue the request
	// with its rate-limited backoff and ignore the RequeueAfter of this
	// reconcile.
	snapshotter := revision.NewResourceReleaseBindingSnapshotter(r.Client, r.Scheme, revision.Options{
		KnownGoodWindow: r.RevisionKnownGoodWindow,
		// A binding that sets no spec.revisionHistoryLimit takes the
		// Environment's limit, and when that is unset too, the controller's.
		HistoryLimit: revision.EnvironmentHistoryLimit(environment, revision.ResourceLimit, r.RevisionHistoryLimit),
		Recorder:     r.Recorder,
		APIReader:    r.APIReader,
	})
	// The RenderedRelease this reconcile writes, once it has one, and whether
	// rendering or writing it failed for a reason a retry does not fix; the
	// revision health is judged from them (see observeRevisionHealth).
	var (
		rendered   *openritiv1alpha1.RenderedRelease
		syncFailed bool
	)
	active, revErr := recordRevision(ctx, snapshotter, binding)
	if revErr != nil {
		defer func() {
			rErr = kerrors.NewAggregate([]error{rErr, fmt.Errorf("record revision: %w", revErr)})
		}()
	}
	if active {
		// The active revision follows the binding's health as this reconcile
		// leaves it, on every return path below, including errors -- and even
		// when recording failed after the binding had an active revision, so a
		// write that keeps failing does not leave its health stale.
		defer func() {
			requeueAfter, healthErr := r.observeRevisionHealth(ctx, snapshotter, binding, rendered, syncFailed)
			if healthErr != nil {
				logger.Error(healthErr, "Failed to update ResourceReleaseBinding revision health")
				rErr = kerrors.NewAggregate([]error{rErr, fmt.Errorf("record revision health: %w", healthErr)})
				return
			}
			if requeueAfter > 0 && (result.RequeueAfter == 0 || requeueAfter < result.RequeueAfter) {
				result.RequeueAfter = requeueAfter
			}
		}()
	}

	rr, err := r.renderAndEmit(ctx, binding, release, environment, dataPlane, resource, project, dataPlaneNamespace)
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
	rendered = rr
	if rr == nil {
		// Synced is False; the deferred aggregator handles Ready.
		return ctrl.Result{}, nil
	}

	retryAfter := r.evaluateReadiness(ctx, binding, release, environment, dataPlane, resource, project, dataPlaneNamespace, rr)
	return ctrl.Result{RequeueAfter: retryAfter}, nil
}

// transientRenderError is a render that stopped for a reason a later render
// can clear (its deadline): it leaves the binding's revision health as it was.
type transientRenderError struct{ err error }

func (e *transientRenderError) Error() string { return e.err.Error() }
func (e *transientRenderError) Unwrap() error { return e.err }

// recordRevision records the binding's spec as a revision (see
// revision.Snapshotter.Record), logs what changed, and points the binding's
// status at its active revision and the highest revision number it has used.
// The status is persisted with the rest by the deferred update in reconcile.
// active reports whether the binding has an active revision, even when
// recording returned an error.
func recordRevision(
	ctx context.Context,
	snapshotter *revision.Snapshotter[*openritiv1alpha1.ResourceReleaseBinding, *openritiv1alpha1.ResourceReleaseBindingRevision],
	binding *openritiv1alpha1.ResourceReleaseBinding,
) (active bool, err error) {
	logger := log.FromContext(ctx)
	revResult, revErr := snapshotter.Record(ctx, binding)
	if revErr != nil {
		logger.Error(revErr, "Failed to record ResourceReleaseBinding revision")
	} else {
		switch {
		case revResult.Created:
			logger.Info("Recorded ResourceReleaseBinding revision",
				"revision", revResult.Number, "cause", revResult.Cause)
		case revResult.Reactivated:
			logger.Info("Reactivated ResourceReleaseBinding revision", "revision", revResult.Number)
		}
	}
	if revResult.Name != "" {
		binding.Status.CurrentRevision = revResult.Name
	}
	binding.Status.HighestRevision = max(binding.Status.HighestRevision, revResult.Highest)
	return revResult.Name != "", revErr
}

// renderAndEmit drives the pipeline against the snapshot and writes the
// resulting RenderedRelease. Returns the live RenderedRelease on success
// (Created, Updated, or already in sync) or nil when no further evaluation
// should run (render error, ownership conflict). Transient API errors are
// returned to the caller for requeue.
func (r *Reconciler) renderAndEmit(
	ctx context.Context,
	binding *openritiv1alpha1.ResourceReleaseBinding,
	release *openritiv1alpha1.ResourceRelease,
	environment *openritiv1alpha1.Environment,
	dataPlane *openritiv1alpha1.DataPlane,
	resource *openritiv1alpha1.Resource,
	project *openritiv1alpha1.Project,
	dataPlaneNamespace string,
) (*openritiv1alpha1.RenderedRelease, error) {
	logger := log.FromContext(ctx)

	resourceType := buildResourceTypeFromRelease(release)
	snapshotResource := buildResourceFromRelease(release)
	metadataCtx := buildMetadataContext(binding, environment, dataPlane, resource, project, dataPlaneNamespace)
	dpCtx := resourcepipeline.BuildDataPlaneContext(dataPlane)
	envCtx := resourcepipeline.BuildEnvironmentContext(environment, dataPlane)

	input := &resourcepipeline.RenderInput{
		ResourceType:           resourceType,
		Resource:               snapshotResource,
		ResourceReleaseBinding: binding,
		Metadata:               metadataCtx,
		DataPlane:              dpCtx,
		Environment:            envCtx,
	}

	// The pipeline derives its own render deadline, so it bounds this call only.
	// Everything after it — CreateOrUpdate, the status writes — runs on ctx, which
	// carries the budget but no deadline.
	output, err := r.Pipeline.RenderManifests(ctx, input)
	if err != nil {
		markSyncedFalse(binding, ReasonRenderingFailed,
			fmt.Sprintf("Failed to render manifests: %v", err))
		logger.Info("Pipeline render failed", "error", err)
		// A render deadline is load-dependent, so it does not fail the
		// revision; an invalid template does. Neither is returned for a
		// requeue: rendering the same inputs again is left to the next change.
		if revision.Retryable(err) {
			return nil, &transientRenderError{err: err}
		}
		return nil, nil
	}

	manifests, err := convertEntriesToManifests(output.Entries)
	if err != nil {
		markSyncedFalse(binding, ReasonRenderingFailed,
			fmt.Sprintf("Failed to encode rendered manifests: %v", err))
		return nil, err
	}

	rrName := makeRenderedReleaseName(binding)
	rr := &openritiv1alpha1.RenderedRelease{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rrName,
			Namespace: binding.Namespace,
		},
	}

	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, rr, func() error {
		if rr.UID != "" {
			hasOwner, ownerErr := controllerutil.HasOwnerReference(rr.GetOwnerReferences(), binding, r.Scheme)
			if ownerErr != nil {
				return fmt.Errorf("check owner reference: %w", ownerErr)
			}
			if !hasOwner {
				return fmt.Errorf("%s: %q", ownershipConflictMarker, rrName)
			}
		}

		rr.Labels = map[string]string{
			labels.LabelKeyNamespaceName:   binding.Namespace,
			labels.LabelKeyProjectName:     binding.Spec.Owner.ProjectName,
			labels.LabelKeyResourceName:    binding.Spec.Owner.ResourceName,
			labels.LabelKeyEnvironmentName: binding.Spec.Environment,
		}
		rr.Spec = openritiv1alpha1.RenderedReleaseSpec{
			Owner: openritiv1alpha1.RenderedReleaseOwner{
				ProjectName:  binding.Spec.Owner.ProjectName,
				ResourceName: binding.Spec.Owner.ResourceName,
			},
			EnvironmentName: binding.Spec.Environment,
			TargetPlane:     openritiv1alpha1.TargetPlaneDataPlane,
			Mode:            renderedrelease.ManageMode(rr.Spec.Mode),
			Resources:       manifests,
		}
		return controllerutil.SetControllerReference(binding, rr, r.Scheme)
	})

	if err != nil {
		if strings.Contains(err.Error(), ownershipConflictMarker) {
			markSyncedFalse(binding, ReasonReleaseOwnershipConflict, err.Error())
			return nil, nil
		}
		markSyncedFalse(binding, ReasonReleaseUpdateFailed,
			fmt.Sprintf("Failed to reconcile RenderedRelease %q: %v", rrName, err))
		return nil, err
	}

	switch op {
	case controllerutil.OperationResultCreated, controllerutil.OperationResultUpdated:
		controller.MarkTrueCondition(binding, ConditionSynced, ReasonReleaseCreated,
			fmt.Sprintf("RenderedRelease %q %s with %d resource(s)", rrName, op, len(manifests)))
	case controllerutil.OperationResultNone:
		controller.MarkTrueCondition(binding, ConditionSynced, ReasonReleaseSynced,
			fmt.Sprintf("RenderedRelease %q is up to date", rrName))
	}

	return rr, nil
}

// observeRevisionHealth maps what this reconcile did with the binding's spec
// to a revision health and records it on the active revision. It returns how
// long until that revision can become known-good, if it is waiting for that.
//
// As for a ReleaseBinding, health is only judged from what this reconcile found
// out: syncFailed (rendering or writing the RenderedRelease failed for a reason
// a retry does not fix) fails the revision, and rendered -- the RenderedRelease
// this reconcile wrote, the object readiness was evaluated from -- decides
// otherwise. A reconcile that did neither records nothing; the revision keeps
// the health it last had.
func (r *Reconciler) observeRevisionHealth(
	ctx context.Context,
	snapshotter *revision.Snapshotter[*openritiv1alpha1.ResourceReleaseBinding, *openritiv1alpha1.ResourceReleaseBindingRevision],
	binding *openritiv1alpha1.ResourceReleaseBinding,
	rendered *openritiv1alpha1.RenderedRelease,
	syncFailed bool,
) (time.Duration, error) {
	if rendered == nil && !syncFailed {
		return 0, nil
	}
	observation := revision.Observation{
		Generation:      binding.Generation,
		Conditions:      binding.Status.Conditions,
		SyncFailed:      syncFailed,
		RenderedRelease: rendered,
	}
	return snapshotter.ObserveHealth(ctx, binding, observation.Health())
}

// makeRenderedReleaseName returns the RenderedRelease name for a binding.
// Mirrors buildMetadataContext's "r_"-discriminator + hash pattern so the
// RenderedRelease object name is collision-safe against (a) component-side
// RenderedReleases and (b) other Resource bindings whose hyphenated
// resource/env names would otherwise produce the same flat join.
func makeRenderedReleaseName(binding *openritiv1alpha1.ResourceReleaseBinding) string {
	return dpkubernetes.GenerateK8sName("r_"+binding.Spec.Owner.ResourceName, binding.Spec.Environment)
}

// convertEntriesToManifests marshals each pipeline-rendered map into a
// RenderedManifest with its ID preserved verbatim. The pipeline already
// supplies IDs from ResourceType.spec.resources[].id; this controller does
// not regenerate them from kind/name.
func convertEntriesToManifests(entries []resourcepipeline.RenderedEntry) ([]openritiv1alpha1.RenderedManifest, error) {
	manifests := make([]openritiv1alpha1.RenderedManifest, 0, len(entries))
	for i := range entries {
		raw, err := json.Marshal(entries[i].Object)
		if err != nil {
			return nil, fmt.Errorf("marshal rendered manifest %q: %w", entries[i].ID, err)
		}
		manifests = append(manifests, openritiv1alpha1.RenderedManifest{
			ID:     entries[i].ID,
			Object: &runtime.RawExtension{Raw: raw},
		})
	}
	return manifests, nil
}

// buildResourceTypeFromRelease rehydrates a ResourceType view from the
// snapshot. Name is a placeholder; the pipeline does not consume it.
// Mirrors releasebinding.buildComponentTypeFromRelease. The local-dev-addresses
// annotation comes across so the pipeline resolves what the release was cut with.
func buildResourceTypeFromRelease(release *openritiv1alpha1.ResourceRelease) *openritiv1alpha1.ResourceType {
	var annotations map[string]string
	if value, ok := release.Annotations[localdevaddresses.AnnotationKey]; ok {
		annotations = map[string]string{localdevaddresses.AnnotationKey: value}
	}
	return &openritiv1alpha1.ResourceType{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "from-release",
			Namespace:   release.Namespace,
			Annotations: annotations,
		},
		Spec: release.Spec.ResourceType.Spec,
	}
}

// buildResourceFromRelease rehydrates a Resource view from the snapshot.
// Carries the owner project, the original type ref, and the snapshotted
// parameters so the pipeline sees the same surface a live Resource would
// expose.
func buildResourceFromRelease(release *openritiv1alpha1.ResourceRelease) *openritiv1alpha1.Resource {
	return &openritiv1alpha1.Resource{
		ObjectMeta: metav1.ObjectMeta{
			Name:      release.Spec.Owner.ResourceName,
			Namespace: release.Namespace,
		},
		Spec: openritiv1alpha1.ResourceSpec{
			Owner: openritiv1alpha1.ResourceOwner{
				ProjectName: release.Spec.Owner.ProjectName,
			},
			Type: openritiv1alpha1.ResourceTypeRef{
				Kind: release.Spec.ResourceType.Kind,
				Name: release.Spec.ResourceType.Name,
			},
			Parameters: release.Spec.Parameters,
		},
	}
}

// buildMetadataContext computes the platform-injected metadata surface
// exposed to CEL templates. Name follows the platform naming scheme, and
// Namespace is dataPlaneNamespace, the namespace the project's
// ProjectReleaseBinding reports; the remaining fields are populated from the
// binding, environment, dataplane, owning Resource, and owning Project.
//
// The base name uses an "r_" discriminator on the first hash input. The
// underscore is non-alphanumeric, so dpkubernetes.sanitizeName replaces it
// with "-" in the visible name (giving an "r-" prefix) but the original
// string with the underscore drives the SHA hash. K8s name validation
// forbids "_" in user-supplied names, so a Component happening to be named
// "r-{resource}" hashes a different input string and produces a different
// final name despite the matching visible base. Operators distinguish
// owners further via labels.
func buildMetadataContext(
	binding *openritiv1alpha1.ResourceReleaseBinding,
	environment *openritiv1alpha1.Environment,
	dataPlane *openritiv1alpha1.DataPlane,
	resource *openritiv1alpha1.Resource,
	project *openritiv1alpha1.Project,
	dataPlaneNamespace string,
) resourcepipeline.MetadataContext {
	resourceName := binding.Spec.Owner.ResourceName
	projectName := binding.Spec.Owner.ProjectName
	envName := binding.Spec.Environment
	bindingNamespace := binding.Namespace

	baseName := dpkubernetes.GenerateK8sName("r_"+resourceName, envName)

	standardLabels := map[string]string{
		labels.LabelKeyNamespaceName:   bindingNamespace,
		labels.LabelKeyProjectName:     projectName,
		labels.LabelKeyProjectUID:      string(project.UID),
		labels.LabelKeyResourceName:    resourceName,
		labels.LabelKeyResourceUID:     string(resource.UID),
		labels.LabelKeyEnvironmentName: envName,
		labels.LabelKeyEnvironmentUID:  string(environment.UID),
	}

	return resourcepipeline.MetadataContext{
		Name:              baseName,
		Namespace:         dataPlaneNamespace,
		ResourceNamespace: bindingNamespace,
		ResourceName:      resourceName,
		ResourceUID:       string(resource.UID),
		ProjectName:       projectName,
		ProjectUID:        string(project.UID),
		EnvironmentName:   envName,
		EnvironmentUID:    string(environment.UID),
		DataPlaneName:     dataPlane.Name,
		DataPlaneUID:      string(dataPlane.UID),
		Labels:            standardLabels,
		Annotations:       binding.Annotations,
	}
}

// validateReleaseOwner enforces that the binding and the pinned
// ResourceRelease agree on which Resource they belong to. A mismatch usually
// means the binding's spec.resourceRelease points at a release cut for a
// different Resource (typo, copy-paste mistake, or stale reference).
func validateReleaseOwner(release *openritiv1alpha1.ResourceRelease, binding *openritiv1alpha1.ResourceReleaseBinding) error {
	if release.Spec.Owner.ProjectName != binding.Spec.Owner.ProjectName ||
		release.Spec.Owner.ResourceName != binding.Spec.Owner.ResourceName {
		return fmt.Errorf("binding owner (project: %q, resource: %q) does not match ResourceRelease owner (project: %q, resource: %q)",
			binding.Spec.Owner.ProjectName, binding.Spec.Owner.ResourceName,
			release.Spec.Owner.ProjectName, release.Spec.Owner.ResourceName)
	}
	return nil
}

// SetupWithManager sets up the controller with the Manager. The watch
// surface:
//   - For: ResourceReleaseBinding (primary).
//   - Owns: RenderedRelease — re-enqueues on DP-side status updates so
//     readiness and outputs flow back into the binding.
//   - Watches: ResourceRelease — ResourceReleases are immutable, so only
//     Create and Delete events fire. Create wakes a binding that was
//     authored before its pinned release existed (the GitOps "apply
//     everything at once" race). Delete surfaces failure quickly when a
//     live binding's pinned release is removed; in the normal teardown
//     path bindings are already deleting under their own finalizer by
//     the time the Resource finalizer cascades the snapshot.
//   - Watches: Resource, on create and delete — a binding in Observe mode
//     needs its Resource and has no ResourceRelease whose creation would
//     wake it, so it waits on the Resource directly.
//   - Watches: ProjectReleaseBinding — the binding takes its namespace from the
//     ProjectReleaseBinding of its project and environment, and renders
//     nothing while that one is observed, unsettled, or one of several.
//   - Watches: Environment, DataPlane, ClusterDataPlane — wakes bindings
//     stuck on EnvironmentNotFound / DataPlaneNotFound when the missing
//     object lands, and re-renders when environment or data plane spec
//     (gateway, secret store) changes. All three ignore updates that leave
//     the spec unchanged (status, finalizers).
//
// (Cluster)ResourceType is intentionally not watched. Rendering reads from
// the immutable ResourceRelease.spec.resourceType.spec snapshot, so live
// template edits do not affect already-pinned bindings — only a new
// ResourceRelease cut by the Resource controller plus a manual pin
// advance moves a binding forward.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.APIReader == nil {
		r.APIReader = mgr.GetAPIReader()
	}
	if r.Pipeline == nil {
		r.Pipeline = resourcepipeline.NewPipeline(
			resourcepipeline.WithCostLimit(r.CELCostLimit),
			resourcepipeline.WithRenderTimeout(r.RenderTimeout),
		)
	}
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorderFor("resourcereleasebinding-controller")
	}

	if err := r.setupResourceReleaseRefIndex(context.Background(), mgr); err != nil {
		return fmt.Errorf("setup ResourceRelease ref index: %w", err)
	}

	if err := r.setupEnvironmentRefIndex(context.Background(), mgr); err != nil {
		return fmt.Errorf("setup Environment ref index: %w", err)
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&openritiv1alpha1.ResourceReleaseBinding{}).
		Owns(&openritiv1alpha1.RenderedRelease{}).
		// Revisions are listed from the cache when recording. Their spec never
		// changes, so the predicate passes only create and delete events and the
		// controller's own status writes on revisions do not re-trigger it.
		Owns(&openritiv1alpha1.ResourceReleaseBindingRevision{},
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&openritiv1alpha1.ResourceRelease{},
			handler.EnqueueRequestsFromMapFunc(r.listResourceReleaseBindingsForResourceRelease)).
		Watches(&openritiv1alpha1.Resource{},
			handler.EnqueueRequestsFromMapFunc(r.listResourceReleaseBindingsForResource),
			builder.WithPredicates(createOrDeletePredicate())).
		Watches(&openritiv1alpha1.ProjectReleaseBinding{},
			handler.EnqueueRequestsFromMapFunc(r.listResourceReleaseBindingsForProjectReleaseBinding),
			builder.WithPredicates(projectreleasebinding.ObserveChangedPredicate())).
		// The Environment and plane controllers write status and finalizers that
		// rendering never reads, and plane status is rewritten every
		// StatusUpdateInterval. Only create/delete and spec changes (generation
		// bumps) can affect rendering or unstick a *NotFound binding, so skip
		// the rest.
		Watches(&openritiv1alpha1.Environment{},
			handler.EnqueueRequestsFromMapFunc(r.listResourceReleaseBindingsForEnvironment),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&openritiv1alpha1.DataPlane{},
			handler.EnqueueRequestsFromMapFunc(r.listResourceReleaseBindingsForDataPlane),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&openritiv1alpha1.ClusterDataPlane{},
			handler.EnqueueRequestsFromMapFunc(r.listResourceReleaseBindingsForClusterDataPlane),
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Named("resourcereleasebinding").
		Complete(r)
}

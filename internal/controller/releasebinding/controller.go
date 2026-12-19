// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package releasebinding

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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
	kubernetesClient "github.com/openriti-platform/openriti/internal/clients/kubernetes"
	"github.com/openriti-platform/openriti/internal/controller"
	"github.com/openriti-platform/openriti/internal/controller/projectreleasebinding"
	"github.com/openriti-platform/openriti/internal/controller/renderedrelease"
	dpkubernetes "github.com/openriti-platform/openriti/internal/dataplane/kubernetes"
	"github.com/openriti-platform/openriti/internal/labels"
	"github.com/openriti-platform/openriti/internal/networkpolicy"
	componentpipeline "github.com/openriti-platform/openriti/internal/pipeline/component"
	pipelinecontext "github.com/openriti-platform/openriti/internal/pipeline/component/context"
	"github.com/openriti-platform/openriti/internal/releaseline"
	"github.com/openriti-platform/openriti/internal/revision"
	"github.com/openriti-platform/openriti/internal/template"
)

const (
	httpRouteKind   = "HTTPRoute"
	grpcRouteKind   = "GRPCRoute"
	tlsRouteKind    = "TLSRoute"
	gatewayAPIGroup = "gateway.networking.k8s.io"
)

// routeKindCompat lists which workload endpoint types each Gateway API route kind
// may expose. HTTPRoute/GRPCRoute attach to the http and https gateway listeners
// (the gateway terminates TLS on https); TLSRoute attaches to the tls listener for
// SNI-based passthrough where the application terminates TLS. A given endpoint
// is exposed by at most one route kind per visibility — the TLS trait swaps an
// HTTPRoute/GRPCRoute for a TLSRoute when application-level TLS termination is
// required.
var routeKindCompat = map[string]map[openritiv1alpha1.EndpointProtocol]bool{
	httpRouteKind: {
		openritiv1alpha1.EndpointProtocolHTTP:      true,
		openritiv1alpha1.EndpointProtocolGraphQL:   true,
		openritiv1alpha1.EndpointProtocolWebsocket: true,
		openritiv1alpha1.EndpointProtocolGRPC:      true,
	},
	grpcRouteKind: {
		openritiv1alpha1.EndpointProtocolGRPC: true,
	},
	tlsRouteKind: {
		openritiv1alpha1.EndpointProtocolHTTP:      true,
		openritiv1alpha1.EndpointProtocolGraphQL:   true,
		openritiv1alpha1.EndpointProtocolWebsocket: true,
		openritiv1alpha1.EndpointProtocolGRPC:      true,
		openritiv1alpha1.EndpointProtocolTCP:       true,
	},
}

// Reconciler reconciles a ReleaseBinding object
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme

	// PlaneClientProvider resolves a data-plane client, used to emit delivery
	// lifecycle events into the plane the workload actually runs in.
	PlaneClientProvider kubernetesClient.PlaneClientProvider

	// Pipeline is the component rendering pipeline, shared across all reconciliations.
	// This enables CEL environment caching across different component types and reconciliations.
	Pipeline *componentpipeline.Pipeline

	// CELCostLimit bounds the accumulated cost of a single CEL expression.
	// Zero selects the template engine's built-in default.
	CELCostLimit uint64

	// RenderTimeout bounds each rendering step of a reconcile separately, not the
	// reconcile as a whole: a reconcile that renders more than once spends the
	// timeout again at each step. Zero disables the deadline. It is handed to the
	// pipeline at construction; the pipeline derives the deadline per entry point.
	RenderTimeout time.Duration

	// ReferencedConfigRollout limits the configuration changes that restart a component's pods
	// to what their pod template references, instead of any change to the rendered resources.
	ReferencedConfigRollout bool

	// RevisionKnownGoodWindow is how long a revision must stay Healthy before it
	// is marked known-good. Zero marks it known-good on its first Healthy observation.
	RevisionKnownGoodWindow time.Duration

	// RevisionHistoryLimit is the number of old ReleaseBindingRevisions kept per
	// binding, for bindings whose spec sets no revisionHistoryLimit and whose
	// Environment sets no componentRevisionHistoryLimit: the controller's
	// --component-revision-history-limit. Zero keeps no old revision.
	RevisionHistoryLimit int

	// Recorder records events on ReleaseBindings, such as a revision history
	// that protected revisions keep above the limit. Set by SetupWithManager.
	Recorder record.EventRecorder

	// APIReader reads from the apiserver, bypassing the cache. Revision
	// recording uses it when the revision cache is behind a binding. Set by
	// SetupWithManager; when nil, the cached Client is used.
	APIReader client.Reader
}

// +kubebuilder:rbac:groups=openriti.dev,resources=releasebindings,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openriti.dev,resources=releasebindings/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openriti.dev,resources=releasebindings/finalizers,verbs=update
// +kubebuilder:rbac:groups=openriti.dev,resources=releasebindingrevisions,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=openriti.dev,resources=releasebindingrevisions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openriti.dev,resources=componentreleases,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=releaselines,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=components,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=projects,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=projectreleasebindings,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=environments,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=dataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterdataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterobservabilityplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openriti.dev,resources=renderedreleases,verbs=get;list;watch;create;update;patch;delete;deletecollection
// +kubebuilder:rbac:groups=openriti.dev,resources=secretreferences,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

// Reconcile is part of the main kubernetes reconciliation loop
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (result ctrl.Result, rErr error) {
	logger := log.FromContext(ctx)

	// Fetch ReleaseBinding (primary resource)
	releaseBinding := &openritiv1alpha1.ReleaseBinding{}
	if err := r.Get(ctx, req.NamespacedName, releaseBinding); err != nil {
		if client.IgnoreNotFound(err) != nil {
			logger.Error(err, "Failed to get ReleaseBinding")
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	// Keep a copy for comparison
	old := releaseBinding.DeepCopy()

	// Handle deletion - run finalizer logic
	if !releaseBinding.DeletionTimestamp.IsZero() {
		logger.Info("Finalizing releaseBinding")
		return r.finalize(ctx, old, releaseBinding)
	}

	// Ensure finalizer is added
	if finalizerAdded, err := r.ensureFinalizer(ctx, releaseBinding); err != nil || finalizerAdded {
		return ctrl.Result{}, err
	}

	// Track spec changes
	if releaseBinding.Generation != releaseBinding.Status.ObservedGeneration {
		now := metav1.Now()
		releaseBinding.Status.LastSpecUpdateTime = &now
	}
	releaseBinding.Status.ObservedGeneration = releaseBinding.Generation

	// Deferred status update
	defer func() {
		// Always update the aggregated Ready condition based on current sub-conditions.
		// This ensures Ready is present on every reconciliation regardless of code path.
		r.setReadyCondition(releaseBinding)

		// Skip update if nothing changed
		if apiequality.Semantic.DeepEqual(old.Status, releaseBinding.Status) {
			return
		}

		// Update the status
		if err := r.Status().Update(ctx, releaseBinding); err != nil {
			logger.Error(err, "Failed to update ReleaseBinding status")
			rErr = kerrors.NewAggregate([]error{rErr, err})
		}
	}()

	if releaseBinding.Spec.IsObserve() {
		return ctrl.Result{}, r.reconcileObserve(ctx, releaseBinding)
	}
	if err := r.stopObservingUnlessAllowed(ctx, releaseBinding); err != nil {
		return ctrl.Result{}, err
	}

	// The namespace comes from the project's ProjectReleaseBinding. Under an
	// observed one, or while it is unsettled, nothing is rendered or applied.
	// Undeploy needs no namespace: it only deletes the binding's own releases.
	var dataPlaneNamespace string
	if releaseBinding.Spec.State != openritiv1alpha1.ReleaseStateUndeploy {
		namespace, held, why, err := projectreleasebinding.ManagedNamespace(ctx, r.Client,
			releaseBinding.Namespace, releaseBinding.Spec.Owner.ProjectName, releaseBinding.Spec.Environment)
		if err != nil {
			return ctrl.Result{}, err
		}
		if namespace == "" {
			markNotSynced(releaseBinding, held, why)
			return ctrl.Result{}, nil
		}
		dataPlaneNamespace = namespace
	}

	// Fetch ComponentRelease
	componentRelease := &openritiv1alpha1.ComponentRelease{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      releaseBinding.Spec.ReleaseName,
		Namespace: releaseBinding.Namespace,
	}, componentRelease); err != nil {
		if apierrors.IsNotFound(err) {
			msg := fmt.Sprintf("ComponentRelease %q not found", releaseBinding.Spec.ReleaseName)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonComponentReleaseNotFound, msg)
			logger.Info(msg, "componentRelease", releaseBinding.Spec.ReleaseName)
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get ComponentRelease", "componentRelease", releaseBinding.Spec.ReleaseName)
		return ctrl.Result{}, err
	}

	// Validate ComponentRelease configuration
	if err := r.validateComponentRelease(componentRelease, releaseBinding); err != nil {
		msg := fmt.Sprintf("Invalid ComponentRelease configuration: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonInvalidReleaseConfiguration, msg)
		logger.Error(err, "ComponentRelease validation failed")
		return ctrl.Result{}, nil
	}

	// Fetch Environment object
	environment := &openritiv1alpha1.Environment{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      releaseBinding.Spec.Environment,
		Namespace: releaseBinding.Namespace,
	}, environment); err != nil {
		if apierrors.IsNotFound(err) {
			msg := fmt.Sprintf("Environment %q not found", releaseBinding.Spec.Environment)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonEnvironmentNotFound, msg)
			logger.Info("Environment not found", "environment", releaseBinding.Spec.Environment)
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Environment", "environment", releaseBinding.Spec.Environment)
		return ctrl.Result{}, err
	}

	// Fetch DataPlane or ClusterDataPlane object using the resolution function
	dataPlaneResult, err := controller.GetDataPlaneFromRef(ctx, r.Client, environment.Namespace, environment.Spec.DataPlaneRef)
	if err != nil {
		if apierrors.IsNotFound(err) {
			msg := fmt.Sprintf("DataPlane not found for environment %q", environment.Name)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonDataPlaneNotFound, msg)
			logger.Info("DataPlane not found", "environment", environment.Name)
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to resolve DataPlane", "environment", environment.Name)
		return ctrl.Result{}, err
	}

	// Fetch Component object
	component := &openritiv1alpha1.Component{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      componentRelease.Spec.Owner.ComponentName,
		Namespace: releaseBinding.Namespace,
	}, component); err != nil {
		if apierrors.IsNotFound(err) {
			msg := fmt.Sprintf("Component %q not found", componentRelease.Spec.Owner.ComponentName)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonComponentNotFound, msg)
			logger.Info("Component not found", "component", componentRelease.Spec.Owner.ComponentName)
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Component", "component", componentRelease.Spec.Owner.ComponentName)
		return ctrl.Result{}, err
	}

	releaseLine, ok, err := r.validateReleaseLine(ctx, releaseBinding)
	if err != nil || !ok {
		return ctrl.Result{}, err
	}
	var releaseLineUID string
	if releaseLine != nil {
		releaseLineUID = string(releaseLine.UID)
	}

	// Fetch Project object
	project := &openritiv1alpha1.Project{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      componentRelease.Spec.Owner.ProjectName,
		Namespace: releaseBinding.Namespace,
	}, project); err != nil {
		if apierrors.IsNotFound(err) {
			msg := fmt.Sprintf("Project %q not found", componentRelease.Spec.Owner.ProjectName)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonProjectNotFound, msg)
			logger.Info("Project not found", "project", componentRelease.Spec.Owner.ProjectName)
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get Project", "project", componentRelease.Spec.Owner.ProjectName)
		return ctrl.Result{}, err
	}

	return r.reconcileRecorded(ctx, releaseBinding, componentRelease, environment, dataPlaneResult, component, project,
		releaseLineUID, dataPlaneNamespace)
}

// reconcileRecorded records the binding's validated spec as a revision, runs
// reconcileRelease, and records the health the reconcile left the active
// revision in.
func (r *Reconciler) reconcileRecorded(ctx context.Context, releaseBinding *openritiv1alpha1.ReleaseBinding,
	componentRelease *openritiv1alpha1.ComponentRelease, environment *openritiv1alpha1.Environment,
	dataPlaneResult *controller.DataPlaneResult, component *openritiv1alpha1.Component, project *openritiv1alpha1.Project,
	releaseLineUID, dataPlaneNamespace string) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// Record the validated spec as a revision before rendering, so every spec the
	// controller acts on -- including Undeploy -- has a revision. A revision
	// error does not block the rollout: reconcileRelease still runs, and the
	// error is returned after it. Returning an error makes controller-runtime
	// requeue the request with its rate-limited backoff and ignore the
	// RequeueAfter of this reconcile.
	snapshotter := r.revisionSnapshotter(environment)
	active, revErr := r.recordRevision(ctx, snapshotter, releaseBinding)

	var outcome renderOutcome
	res, err := r.reconcileRelease(ctx, releaseBinding, componentRelease, environment, dataPlaneResult, component, project,
		releaseLineUID, dataPlaneNamespace, &outcome)

	// The active revision follows the binding's health as this reconcile left it,
	// on every return path of reconcileRelease, including errors -- and even when
	// recording failed after the binding had an active revision, so a write that
	// keeps failing does not leave its health stale.
	if active {
		requeueAfter, healthErr := r.observeRevisionHealth(ctx, snapshotter, releaseBinding, componentRelease, outcome)
		if healthErr != nil {
			logger.Error(healthErr, "Failed to update ReleaseBinding revision health")
			revErr = kerrors.NewAggregate([]error{revErr, healthErr})
		} else {
			res = withRequeueAfter(res, requeueAfter)
		}
	}

	if revErr != nil {
		return res, kerrors.NewAggregate([]error{err, fmt.Errorf("record revision: %w", revErr)})
	}
	return res, err
}

// recordRevision records the binding's spec as a revision (see
// revision.Snapshotter.Record), logs what changed, and points the binding's
// status at its active revision and the highest revision number it has used.
// The status is persisted with the rest by the deferred update in Reconcile.
// active reports whether the binding has an active revision, even when
// recording returned an error.
func (r *Reconciler) recordRevision(
	ctx context.Context,
	snapshotter *revision.Snapshotter[*openritiv1alpha1.ReleaseBinding, *openritiv1alpha1.ReleaseBindingRevision],
	releaseBinding *openritiv1alpha1.ReleaseBinding,
) (active bool, err error) {
	logger := log.FromContext(ctx)
	revResult, revErr := snapshotter.Record(ctx, releaseBinding)
	if revErr != nil {
		logger.Error(revErr, "Failed to record ReleaseBinding revision")
	} else {
		switch {
		case revResult.Created:
			logger.Info("Recorded ReleaseBinding revision",
				"revision", revResult.Number, "cause", revResult.Cause)
		case revResult.Reactivated:
			logger.Info("Reactivated ReleaseBinding revision", "revision", revResult.Number)
		}
	}
	if revResult.Name != "" {
		releaseBinding.Status.CurrentRevision = revResult.Name
	}
	releaseBinding.Status.HighestRevision = max(releaseBinding.Status.HighestRevision, revResult.Highest)
	return revResult.Name != "", revErr
}

// revisionSnapshotter returns the Snapshotter recording this controller's
// ReleaseBindingRevisions for a binding in environment. A binding that sets no
// spec.revisionHistoryLimit takes the Environment's limit, and when that is
// unset too, the controller's.
func (r *Reconciler) revisionSnapshotter(environment *openritiv1alpha1.Environment) *revision.Snapshotter[*openritiv1alpha1.ReleaseBinding, *openritiv1alpha1.ReleaseBindingRevision] {
	return revision.NewReleaseBindingSnapshotter(r.Client, r.Scheme, revision.Options{
		KnownGoodWindow: r.RevisionKnownGoodWindow,
		HistoryLimit:    revision.EnvironmentHistoryLimit(environment, revision.ComponentLimit, r.RevisionHistoryLimit),
		Recorder:        r.Recorder,
		APIReader:       r.APIReader,
	})
}

// renderOutcome is what a reconcile did with the binding's spec, as far as the
// revision health needs it.
type renderOutcome struct {
	// release is the dataplane RenderedRelease the reconcile wrote, once it
	// wrote it.
	release *openritiv1alpha1.RenderedRelease
	// syncFailed is true when the reconcile could not render the spec or write
	// its RenderedReleases, for a reason a retry does not fix (see
	// revision.Retryable).
	syncFailed bool
}

// failSync records on the outcome that the reconcile could not render the spec
// or write its RenderedReleases because of err. A retryable error does not
// count: it says nothing about the spec.
func (o *renderOutcome) failSync(err error) {
	if !revision.Retryable(err) {
		o.syncFailed = true
	}
}

// observeRevisionHealth maps what this reconcile did with the binding's spec
// to a revision health and records it on the active revision. It returns how
// long until that revision can become known-good, if it is waiting for that.
//
// Health is only judged from what this reconcile found out:
//   - A render or release write that failed for a reason a retry does not fix
//     fails the revision.
//   - Once the reconcile wrote the dataplane RenderedRelease, health is judged
//     from the object it wrote: the one ResourcesReady was evaluated from, or
//     the one just written. Reading it again could return a newer status than
//     ResourcesReady saw, or, through the cache, the generation before the one
//     just written; either could pass a revision as Healthy before its spec is
//     applied.
//   - A reconcile that stopped before writing it -- on an error a retry can
//     clear, or before it got to rendering -- records nothing: the
//     RenderedRelease it could read still carries an earlier spec, whose
//     failures are not this revision's, and the binding's conditions were not
//     evaluated again. The revision keeps the health it last had.
//
// An undeploy is the exception: its health is whether its RenderedReleases are
// gone, which is read here.
func (r *Reconciler) observeRevisionHealth(
	ctx context.Context,
	snapshotter *revision.Snapshotter[*openritiv1alpha1.ReleaseBinding, *openritiv1alpha1.ReleaseBindingRevision],
	releaseBinding *openritiv1alpha1.ReleaseBinding,
	componentRelease *openritiv1alpha1.ComponentRelease,
	outcome renderOutcome,
) (time.Duration, error) {
	observation := revision.Observation{
		Generation:     releaseBinding.Generation,
		Conditions:     releaseBinding.Status.Conditions,
		SyncFailed:     outcome.syncFailed,
		HoldConditions: []string{string(ConditionConnectionsResolved), string(ConditionResourceDependenciesReady)},
		Undeploy:       releaseBinding.Spec.State == openritiv1alpha1.ReleaseStateUndeploy,
	}

	if !observation.Undeploy {
		if outcome.release == nil && !outcome.syncFailed {
			return 0, nil
		}
		observation.RenderedRelease = outcome.release
		return snapshotter.ObserveHealth(ctx, releaseBinding, observation.Health())
	}

	renderedRelease := &openritiv1alpha1.RenderedRelease{}
	err := r.Get(ctx, types.NamespacedName{
		Name:      makeDataPlaneReleaseName(componentRelease, releaseBinding),
		Namespace: releaseBinding.Namespace,
	}, renderedRelease)
	switch {
	case err == nil:
		observation.RenderedRelease = renderedRelease
	case !apierrors.IsNotFound(err):
		return 0, fmt.Errorf("get dataplane RenderedRelease: %w", err)
	default:
		// An undeploy is done once the observability RenderedRelease is gone
		// too: until then it stands for the release still being removed.
		observabilityRelease := &openritiv1alpha1.RenderedRelease{}
		err := r.Get(ctx, types.NamespacedName{
			Name:      makeObservabilityReleaseName(componentRelease, releaseBinding),
			Namespace: releaseBinding.Namespace,
		}, observabilityRelease)
		switch {
		case err == nil:
			observation.RenderedRelease = observabilityRelease
		case !apierrors.IsNotFound(err):
			return 0, fmt.Errorf("get observability RenderedRelease: %w", err)
		}
	}
	return snapshotter.ObserveHealth(ctx, releaseBinding, observation.Health())
}

// withRequeueAfter returns result with RequeueAfter set to after when that is
// sooner than what result already asks for.
func withRequeueAfter(result ctrl.Result, after time.Duration) ctrl.Result {
	if after > 0 && (result.RequeueAfter == 0 || after < result.RequeueAfter) {
		result.RequeueAfter = after
	}
	return result
}

// validateComponentRelease validates the ComponentRelease configuration
func (r *Reconciler) validateComponentRelease(componentRelease *openritiv1alpha1.ComponentRelease,
	releaseBinding *openritiv1alpha1.ReleaseBinding) error {
	// Check ComponentType has resources
	if componentRelease.Spec.ComponentType.Spec.Resources == nil {
		return fmt.Errorf("component type has no resources")
	}

	// Check required owner fields
	if componentRelease.Spec.Owner.ProjectName == "" {
		return fmt.Errorf("component release owner missing required field: projectName")
	}
	if componentRelease.Spec.Owner.ComponentName == "" {
		return fmt.Errorf("component release owner missing required field: componentName")
	}

	// Check if the owners are matching in componentRelease and releaseBinding
	if releaseBinding.Spec.Owner.ProjectName != componentRelease.Spec.Owner.ProjectName ||
		releaseBinding.Spec.Owner.ComponentName != componentRelease.Spec.Owner.ComponentName {
		return fmt.Errorf("release binding owner (project: %q, component: %q) does not match "+
			"component release owner (project: %q, component: %q)",
			releaseBinding.Spec.Owner.ProjectName, releaseBinding.Spec.Owner.ComponentName,
			componentRelease.Spec.Owner.ProjectName, componentRelease.Spec.Owner.ComponentName)
	}

	if releaseBinding.Spec.Owner.ReleaseLine != componentRelease.Spec.Owner.ReleaseLine {
		return fmt.Errorf("release binding release line %q does not match component release line %q",
			releaseBinding.Spec.Owner.ReleaseLine, componentRelease.Spec.Owner.ReleaseLine)
	}

	return nil
}

// buildMetadataContext creates the MetadataContext from ComponentRelease, component, project, dataplane,
// and environment. releaseLineUID is the UID of the release's ReleaseLine, empty without one.
// dataPlaneNamespace is the namespace the project's ProjectReleaseBinding reports.
func (r *Reconciler) buildMetadataContext(
	componentRelease *openritiv1alpha1.ComponentRelease,
	component *openritiv1alpha1.Component,
	project *openritiv1alpha1.Project,
	dataPlane *openritiv1alpha1.DataPlane,
	environment *openritiv1alpha1.Environment,
	environmentName string,
	releaseLineUID string,
	dataPlaneNamespace string,
) pipelinecontext.MetadataContext {
	// Extract information
	namespaceName := componentRelease.Namespace
	projectName := componentRelease.Spec.Owner.ProjectName
	componentName := componentRelease.Spec.Owner.ComponentName
	releaseLine := componentRelease.Spec.Owner.ReleaseLine
	componentUID := string(component.UID)
	projectUID := string(project.UID)
	dataPlaneName := dataPlane.Name
	dataPlaneUID := string(dataPlane.UID)
	environmentUID := string(environment.UID)

	// Generate base name using platform naming conventions
	// Format: {component}-{env}-{hash}, or {component}-{releaseLine}-{env}-{hash} for a release line
	baseName := dpkubernetes.GenerateK8sName(componentName, environmentName)
	if releaseLine != "" {
		baseName = releaseline.ObjectBaseName(componentName, releaseLine, environmentName)
	}

	// Build standard labels
	standardLabels := map[string]string{
		labels.LabelKeyNamespaceName:   namespaceName,
		labels.LabelKeyProjectName:     projectName,
		labels.LabelKeyComponentName:   componentName,
		labels.LabelKeyEnvironmentName: environmentName,
		labels.LabelKeyComponentUID:    componentUID,
		labels.LabelKeyEnvironmentUID:  environmentUID,
		labels.LabelKeyProjectUID:      projectUID,
	}

	// Build pod selectors
	podSelectors := controller.ComponentPodSelectors(controller.PodSelectorInput{
		NamespaceName:   namespaceName,
		ProjectName:     projectName,
		ComponentName:   componentName,
		EnvironmentName: environmentName,
		ComponentUID:    componentUID,
		EnvironmentUID:  environmentUID,
		ProjectUID:      projectUID,
		ReleaseLine:     releaseLine,
		ReleaseLineUID:  releaseLineUID,
	})

	if releaseLine != "" {
		standardLabels[labels.LabelKeyReleaseLine] = releaseLine
		standardLabels[labels.LabelKeyReleaseLineUID] = releaseLineUID
	}

	return pipelinecontext.MetadataContext{
		Name:               baseName,
		Namespace:          dataPlaneNamespace,
		ComponentNamespace: namespaceName,
		ReleaseLineName:    releaseLine,
		Labels:             standardLabels,
		Annotations:        map[string]string{},
		PodSelectors:       podSelectors,
		ComponentName:      componentName,
		ComponentUID:       componentUID,
		ProjectName:        projectName,
		ProjectUID:         projectUID,
		DataPlaneName:      dataPlaneName,
		DataPlaneUID:       dataPlaneUID,
		EnvironmentName:    environmentName,
		EnvironmentUID:     environmentUID,
	}
}

// collectSecretReferences collects all SecretReferences needed for rendering from workload and releaseBinding.
// It also validates that the key requested by each SecretKeyRef exists in the corresponding SecretReference's
// spec.data[].secretKey so that typos or missing keys surface as a clear rendering error instead of being
// silently dropped during configuration extraction.
// Both workload and releaseBinding always reside in the same control plane namespace, so all
// SecretReference lookups use releaseBinding.Namespace.
func (r *Reconciler) collectSecretReferences(ctx context.Context, workload *openritiv1alpha1.Workload, releaseBinding *openritiv1alpha1.ReleaseBinding) (map[string]*openritiv1alpha1.SecretReference, error) {
	secretRefs := make(map[string]*openritiv1alpha1.SecretReference)
	namespace := releaseBinding.Namespace

	collectAndValidate := func(ref *openritiv1alpha1.SecretKeyRef) error {
		if ref.Name == "" {
			return nil
		}
		secretRef, exists := secretRefs[ref.Name]
		if !exists {
			secretRef = &openritiv1alpha1.SecretReference{}
			if err := r.Get(ctx, client.ObjectKey{
				Name:      ref.Name,
				Namespace: namespace,
			}, secretRef); err != nil {
				return fmt.Errorf("failed to get SecretReference %q: %w", ref.Name, err)
			}
			secretRefs[ref.Name] = secretRef
		}
		availableKeys := make([]string, 0, len(secretRef.Spec.Data))
		for _, data := range secretRef.Spec.Data {
			if data.SecretKey == ref.Key {
				return nil
			}
			availableKeys = append(availableKeys, data.SecretKey)
		}
		return fmt.Errorf("key %q not found in SecretReference %q; available keys: %v",
			ref.Key, ref.Name, availableKeys)
	}

	// Collect from releaseBinding overrides first, tracking which env/file keys are
	// overridden so we can skip the corresponding workload entries.
	overriddenEnvKeys := make(map[string]struct{})
	overriddenFileKeys := make(map[string]struct{})
	if releaseBinding.Spec.WorkloadOverrides != nil && releaseBinding.Spec.WorkloadOverrides.Container != nil {
		container := releaseBinding.Spec.WorkloadOverrides.Container
		for _, env := range container.Env {
			overriddenEnvKeys[env.Key] = struct{}{}
			if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
				if err := collectAndValidate(env.ValueFrom.SecretKeyRef); err != nil {
					return nil, err
				}
			}
		}

		for _, file := range container.Files {
			overriddenFileKeys[file.Key] = struct{}{}
			if file.ValueFrom != nil && file.ValueFrom.SecretKeyRef != nil {
				if err := collectAndValidate(file.ValueFrom.SecretKeyRef); err != nil {
					return nil, err
				}
			}
		}
	}

	// Collect from workload, skipping entries overridden by releaseBinding
	if workload != nil {
		container := workload.Spec.Container
		for _, env := range container.Env {
			if _, overridden := overriddenEnvKeys[env.Key]; overridden {
				continue
			}
			if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
				if err := collectAndValidate(env.ValueFrom.SecretKeyRef); err != nil {
					return nil, err
				}
			}
		}

		for _, file := range container.Files {
			if _, overridden := overriddenFileKeys[file.Key]; overridden {
				continue
			}
			if file.ValueFrom != nil && file.ValueFrom.SecretKeyRef != nil {
				if err := collectAndValidate(file.ValueFrom.SecretKeyRef); err != nil {
					return nil, err
				}
			}
		}
	}

	return secretRefs, nil
}

// reconcileRelease creates or updates the Release resource and sets appropriate status conditions.
// It records in outcome what the revision health needs (see observeRevisionHealth):
// the dataplane RenderedRelease once it is written, and whether rendering or
// writing failed.
//
// nolint:gocyclo // Long reconcile state machine; complexity is structural, not accidental.
// Matches the same nolint directive on setResourcesReadyStatus and the workflowrun reconcile.
func (r *Reconciler) reconcileRelease(ctx context.Context, releaseBinding *openritiv1alpha1.ReleaseBinding,
	componentRelease *openritiv1alpha1.ComponentRelease, environment *openritiv1alpha1.Environment,
	dataPlaneResult *controller.DataPlaneResult, component *openritiv1alpha1.Component, project *openritiv1alpha1.Project,
	releaseLineUID, dataPlaneNamespace string, outcome *renderOutcome) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// Handle undeploy state - delete Release resources if they exist
	if releaseBinding.Spec.State == openritiv1alpha1.ReleaseStateUndeploy {
		releaseBinding.Status.Endpoints = nil
		releaseBinding.Status.EndpointsObservedGeneration = 0
		return r.handleUndeploy(ctx, releaseBinding, componentRelease)
	}

	// Build a facade DataPlane from the result for use by the pipeline and helper functions.
	// This works because ClusterDataPlane has the same spec fields (Gateway, SecretStoreRef, etc.).
	dataPlane := dataPlaneResult.ToDataPlane()

	// Build MetadataContext with computed names
	metadataContext := r.buildMetadataContext(componentRelease, component, project, dataPlane, environment,
		releaseBinding.Spec.Environment, releaseLineUID, dataPlaneNamespace)

	// Fetch default notification channel for the environment if available
	// This will be passed to the rendering pipeline and made available in the trait CEL context
	defaultNotificationChannel, err := r.getDefaultNotificationChannelName(ctx, releaseBinding.Namespace, releaseBinding.Spec.Environment)
	if err != nil {
		logger.Error(err, "Failed to resolve default notification channel", "environment", releaseBinding.Spec.Environment)
		return ctrl.Result{}, err
	}

	// Build Component from ComponentRelease for rendering
	// The pipeline expects a Component object, so we need to reconstruct it from the ComponentRelease
	snapshotComponent := buildComponentFromRelease(componentRelease)
	snapshotComponentType := buildComponentTypeFromRelease(componentRelease)
	snapshotTraits := buildTraitsFromRelease(componentRelease)
	snapshotWorkload := buildWorkloadFromRelease(componentRelease)

	// Collect all SecretReferences needed for rendering (must be done after workload merge)
	secretReferences, err := r.collectSecretReferences(ctx, snapshotWorkload, releaseBinding)
	if err != nil {
		msg := fmt.Sprintf("Failed to collect SecretReferences: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonRenderingFailed, msg)
		outcome.failSync(err)
		logger.Error(err, "Failed to collect SecretReferences")
		return ctrl.Result{}, fmt.Errorf("failed to collect SecretReferences: %w", err)
	}

	// Populate status.secretReferenceNames for the field index (pure function of the object)
	releaseBinding.Status.SecretReferenceNames = collectSecretReferenceNames(snapshotWorkload, releaseBinding)

	// Resolve connections inline: build targets, resolve URLs from dependency RBs
	connectionTargets := buildConnectionTargets(releaseBinding, snapshotWorkload.Spec.GetDependencyEndpoints())
	releaseBinding.Status.ConnectionTargets = connectionTargets
	resolvedConns, pendingConns, err := r.resolveConnections(ctx, connectionTargets)
	if err != nil {
		logger.Error(err, "Failed to resolve connections")
		return ctrl.Result{}, fmt.Errorf("failed to resolve connections: %w", err)
	}
	releaseBinding.Status.ResolvedConnections = resolvedConns
	releaseBinding.Status.PendingConnections = pendingConns

	// Pre-compute connection items with per-item env vars from resolved connections
	dependencyItems := buildConnectionItems(releaseBinding, snapshotWorkload.Spec.GetDependencyEndpoints())

	// Resolve resource dependencies inline: build targets, resolve provider RRB outputs.
	resourceDeps := snapshotWorkload.Spec.GetDependencyResources()
	resourceDepItems, err := r.populateResourceDependencyStatus(ctx, releaseBinding, resourceDeps)
	if err != nil {
		logger.Error(err, "Failed to resolve resource dependencies")
		return ctrl.Result{}, fmt.Errorf("failed to resolve resource dependencies: %w", err)
	}

	// With referenced-config rollout, the pipeline keeps the pods' dp-resource-hash from the
	// existing dataplane Release while the configuration they use is unchanged. Only Deployments
	// and StatefulSets carry the hash.
	var previousDataPlaneResources []map[string]any
	wt := WorkloadType(snapshotComponentType.Spec.WorkloadType)
	if r.ReferencedConfigRollout && (wt == WorkloadTypeDeployment || wt == WorkloadTypeStatefulSet) {
		previousDataPlaneResources, err = r.previousDataPlaneResources(ctx, releaseBinding,
			makeDataPlaneReleaseName(componentRelease, releaseBinding))
		if err != nil {
			logger.Error(err, "Failed to get the existing dataplane Release")
			return ctrl.Result{}, err
		}
	}

	// Prepare RenderInput
	renderInput := &componentpipeline.RenderInput{
		ComponentType:              snapshotComponentType,
		Component:                  snapshotComponent,
		Traits:                     snapshotTraits,
		Workload:                   snapshotWorkload,
		Environment:                environment,
		ReleaseBinding:             releaseBinding,
		DataPlane:                  dataPlane,
		SecretReferences:           secretReferences,
		Metadata:                   metadataContext,
		DefaultNotificationChannel: defaultNotificationChannel,
		DependencyItems:            dependencyItems,
		ResourceDependencyItems:    resourceDepItems,
		PreviousDataPlaneResources: previousDataPlaneResources,
	}

	// Seed one cost budget for this reconcile's rendering. The budget is an inert context
	// value carrying no deadline, so nothing else in the reconcile is affected by it.
	ctx = template.WithReconcileBudget(ctx, r.CELCostLimit)

	// Render resources using the shared pipeline instance. The pipeline derives its own
	// render deadline, so it bounds this call alone: the status writes below run without
	// one and can still record a breach on the object.
	renderOutput, err := r.Pipeline.Render(ctx, renderInput)
	if err != nil {
		msg := fmt.Sprintf("Failed to render resources: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonRenderingFailed, msg)
		// A render deadline is load-dependent: the retry this error triggers
		// can succeed, so it does not fail the revision. Invalid templates do.
		outcome.failSync(err)
		logger.Error(err, "Failed to render resources")
		return ctrl.Result{}, fmt.Errorf("failed to render resources: %w", err)
	}

	// Log warnings if any
	if len(renderOutput.Metadata.Warnings) > 0 {
		logger.Info("Rendering completed with warnings",
			"warnings", renderOutput.Metadata.Warnings)
	}

	// Filter resources by target plane
	dataPlaneResources := make([]map[string]any, 0, len(renderOutput.Resources))
	observabilityPlaneResources := make([]map[string]any, 0, len(renderOutput.Resources))

	for _, renderedResource := range renderOutput.Resources {
		switch renderedResource.TargetPlane {
		case openritiv1alpha1.TargetPlaneDataPlane:
			dataPlaneResources = append(dataPlaneResources, renderedResource.Resource)
		case openritiv1alpha1.TargetPlaneObservabilityPlane:
			observabilityPlaneResources = append(observabilityPlaneResources, renderedResource.Resource)
		}
	}

	// Inject per-component network policies into dataplane resources.
	// The provider is determined by the "openriti.dev/networkpolicyprovider" annotation on the DataPlane CR.
	// Ingress follows the workload endpoints' own visibility. An Endpoint routing
	// to the component ships its own policy with its routes, in its own release.
	componentNetpols := networkpolicy.MakeComponentPolicies(networkpolicy.ComponentPolicyParams{
		Namespace:     metadataContext.Namespace,
		CPNamespace:   metadataContext.ComponentNamespace,
		Environment:   metadataContext.EnvironmentName,
		ComponentName: releaseline.ComponentLineName(metadataContext.ComponentName, metadataContext.ReleaseLineName),
		PodSelectors:  metadataContext.PodSelectors,
		Endpoints:     snapshotWorkload.Spec.Endpoints,
		Provider:      networkpolicy.ProviderFromAnnotations(dataPlaneResult.ToDataPlane().Annotations),
	})
	dataPlaneResources = append(dataPlaneResources, componentNetpols...)

	// Convert filtered dataplane resources to Release format
	dataPlaneReleaseResources, err := r.convertToReleaseResources(dataPlaneResources)
	if err != nil {
		msg := fmt.Sprintf("Failed to convert dataplane resources: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonRenderingFailed, msg)
		outcome.syncFailed = true
		logger.Error(err, "Failed to convert dataplane resources to Release format")
		return ctrl.Result{}, fmt.Errorf("failed to convert dataplane resources: %w", err)
	}

	// Convert filtered observability plane resources to Release format
	observabilityPlaneReleaseResources, err := r.convertToReleaseResources(observabilityPlaneResources)
	if err != nil {
		msg := fmt.Sprintf("Failed to convert observability plane resources: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonRenderingFailed, msg)
		outcome.syncFailed = true
		logger.Error(err, "Failed to convert observability plane resources to Release format")
		return ctrl.Result{}, fmt.Errorf("failed to convert observability plane resources: %w", err)
	}

	// Create or update dataplane Release
	dpReleaseName := makeDataPlaneReleaseName(componentRelease, releaseBinding)

	if releaseBinding.Spec.Owner.ReleaseLine != "" {
		for _, plane := range []struct {
			name, releaseName string
			resources         []openritiv1alpha1.RenderedManifest
		}{
			{openritiv1alpha1.TargetPlaneDataPlane, dpReleaseName, dataPlaneReleaseResources},
			{openritiv1alpha1.TargetPlaneObservabilityPlane, makeObservabilityReleaseName(componentRelease, releaseBinding), observabilityPlaneReleaseResources},
		} {
			collision, err := r.findReleaseLineCollision(ctx, releaseBinding, plane.releaseName, plane.name, plane.resources)
			if err != nil {
				return ctrl.Result{}, err
			}
			if collision != "" {
				logger.Info(collision)
				return blockReleaseLine(releaseBinding, ReasonReleaseLineNameCollision, collision), nil
			}
		}
		overlap, err := findMainLinePodLabel(releaseBinding.Spec.Owner.ReleaseLine, dataPlaneReleaseResources)
		if err != nil {
			return ctrl.Result{}, err
		}
		if overlap != "" {
			logger.Info(overlap)
			return blockReleaseLine(releaseBinding, ReasonReleaseLinePodLabelOverlap, overlap), nil
		}
	}
	dataPlaneRelease := &openritiv1alpha1.RenderedRelease{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dpReleaseName,
			Namespace: releaseBinding.Namespace,
		},
	}

	dpOp, err := controllerutil.CreateOrUpdate(ctx, r.Client, dataPlaneRelease, func() error {
		// Check if we own this Release (only for existing releases)
		if dataPlaneRelease.UID != "" {
			hasOwner, err := controllerutil.HasOwnerReference(dataPlaneRelease.GetOwnerReferences(), releaseBinding, r.Scheme)
			if err != nil {
				return fmt.Errorf("failed to check owner reference: %w", err)
			}
			if !hasOwner {
				return fmt.Errorf("release exists but is not owned by this ReleaseBinding")
			}
		}

		dataPlaneRelease.Labels = map[string]string{
			labels.LabelKeyNamespaceName:        releaseBinding.Namespace,
			labels.LabelKeyProjectName:          releaseBinding.Spec.Owner.ProjectName,
			labels.LabelKeyComponentName:        releaseBinding.Spec.Owner.ComponentName,
			labels.LabelKeyEnvironmentName:      releaseBinding.Spec.Environment,
			labels.LabelKeyComponentReleaseName: componentRelease.Name,
			labels.LabelKeyComponentReleaseUID:  string(componentRelease.UID),
		}
		if line := releaseBinding.Spec.Owner.ReleaseLine; line != "" {
			dataPlaneRelease.Labels[labels.LabelKeyReleaseLine] = line
		}

		if v, ok := releaseBinding.Annotations[controller.AnnotationKeyRestartedAt]; ok {
			if dataPlaneRelease.Annotations == nil {
				dataPlaneRelease.Annotations = map[string]string{}
			}
			dataPlaneRelease.Annotations[controller.AnnotationKeyRestartedAt] = v
		} else {
			delete(dataPlaneRelease.Annotations, controller.AnnotationKeyRestartedAt)
		}

		dataPlaneRelease.Spec = openritiv1alpha1.RenderedReleaseSpec{
			Owner: openritiv1alpha1.RenderedReleaseOwner{
				ProjectName:   releaseBinding.Spec.Owner.ProjectName,
				ComponentName: releaseBinding.Spec.Owner.ComponentName,
			},
			EnvironmentName: releaseBinding.Spec.Environment,
			TargetPlane:     openritiv1alpha1.TargetPlaneDataPlane,
			Mode:            renderedrelease.ManageMode(dataPlaneRelease.Spec.Mode),
			Resources:       dataPlaneReleaseResources,
		}

		return controllerutil.SetControllerReference(releaseBinding, dataPlaneRelease, r.Scheme)
	})

	if err != nil {
		// Check for ownership conflict
		if strings.Contains(err.Error(), "not owned by") {
			msg := fmt.Sprintf("Release %q exists but is owned by another resource", dataPlaneRelease.Name)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonReleaseOwnershipConflict, msg)
			outcome.syncFailed = true
			logger.Error(err, msg)
			return ctrl.Result{}, nil
		}

		// Transient errors
		msg := fmt.Sprintf("Failed to reconcile dataplane Release: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonReleaseUpdateFailed, msg)
		outcome.failSync(err)
		logger.Error(err, "Failed to reconcile dataplane Release", "release", dataPlaneRelease.Name)
		return ctrl.Result{}, err
	}
	outcome.release = dataPlaneRelease

	// Delivery events describe the rollout the RenderedRelease above just carried
	// to the data plane, so they are reconciled here, before any of the guards
	// below. Those guards stop the reconcile for reasons that have nothing to do
	// with that rollout -- unresolved connections or resource dependencies, an
	// observability Release owned elsewhere -- and several return without a
	// requeue, so a delivery call placed after them lost the rollout outright
	// even though its pods were already running. reconcileDelivery gates itself
	// on the rollout's own health (deliveryHealthIsCurrent) and the deferred
	// status update persists its markers on every return path.
	r.reconcileDelivery(ctx, releaseBinding, componentRelease, dataPlaneRelease, dataPlaneResources,
		renderedrelease.ApplyFailedCondition(dataPlaneRelease) != nil)

	// Reconcile observability plane Release (create, update, or cleanup)
	obsResult, err := r.reconcileObservabilityRelease(ctx, releaseBinding, componentRelease, dataPlaneResult, observabilityPlaneReleaseResources)
	if err != nil {
		outcome.failSync(err)
		return ctrl.Result{}, err
	}
	// Check if we should return early due to ownership conflict
	if obsResult.ownershipConflict {
		outcome.syncFailed = true
		return ctrl.Result{}, nil
	}

	// Resolve per-endpoint invoke URLs by matching HTTPRoute backendRef ports to workload endpoints.
	releaseBinding.Status.Endpoints = resolveEndpointURLStatuses(
		ctx,
		dataPlaneReleaseResources,
		componentRelease.Spec.Workload.Endpoints,
		environment,
		dataPlane,
	)

	// Resolve in-cluster Service URLs for all endpoints (including non-HTTP types like TCP, gRPC).
	releaseBinding.Status.Endpoints = resolveServiceURLs(
		ctx,
		dataPlaneReleaseResources,
		componentRelease.Spec.Workload.Endpoints,
		releaseBinding.Status.Endpoints,
	)
	// Record which generation the endpoints describe before the guards below
	// can return, so an Endpoint routing to this component can tell a missing
	// Service from one not reported yet without waiting on this binding's own
	// dependencies.
	releaseBinding.Status.EndpointsObservedGeneration = releaseBinding.Generation

	// Connection stability guard: check after endpoint URL resolution so that
	// this component's own endpoint URLs are always kept up to date (unblocking
	// other components' connections), but requeue before marking ReleaseSynced
	// when our own outbound connections are not yet resolved.
	connectionsResolved := allConnectionsResolved(releaseBinding, snapshotWorkload.Spec.GetDependencyEndpoints())
	setConnectionsCondition(releaseBinding, connectionsResolved)
	if !connectionsResolved {
		logger.Info("Connections not yet resolved, waiting for provider endpoint changes",
			"pending", len(releaseBinding.Status.PendingConnections),
			"resolved", len(releaseBinding.Status.ResolvedConnections))
		return ctrl.Result{}, nil
	}

	// Resource dependency stability guard: same shape as the connections guard above.
	// Block ReleaseSynced when any provider ResourceReleaseBinding is missing, not Ready,
	// or has not yet populated a referenced output.
	resourceDeps = snapshotWorkload.Spec.GetDependencyResources()
	resourceDepsResolved := allResourceDependenciesResolved(releaseBinding, resourceDeps)
	setResourceDependenciesCondition(releaseBinding, resourceDepsResolved)
	if !resourceDepsResolved {
		logger.Info("Resource dependencies not yet resolved, waiting for provider outputs",
			"pending", len(releaseBinding.Status.PendingResourceDependencies),
			"deps", len(resourceDeps))
		return ctrl.Result{}, nil
	}

	// Set ReleaseSynced condition based on operation results.
	r.setReleaseSyncedCondition(releaseBinding, dataPlaneRelease.Name, dpOp, len(dataPlaneReleaseResources), obsResult)

	// Check if the Release controller recorded a resource apply failure.
	// Only act on the condition when it matches the current Release generation
	// to avoid surfacing stale errors from a previous spec revision.
	if applyCond := renderedrelease.ApplyFailedCondition(dataPlaneRelease); applyCond != nil {
		controller.MarkFalseCondition(releaseBinding, ConditionResourcesReady,
			ReasonResourceApplyFailed, applyCond.Message)
		return ctrl.Result{}, nil
	}

	if dpOp == controllerutil.OperationResultCreated || dpOp == controllerutil.OperationResultUpdated {
		logger.Info("Releases reconciled",
			"dataplaneReleaseOp", dpOp,
			"dataplaneRelease", dataPlaneRelease.Name,
			"dataplaneResourceCount", len(dataPlaneReleaseResources),
			"observabilityReleaseOp", obsResult.operation,
			"observabilityReleaseName", obsResult.releaseName,
			"observabilityResourceCount", obsResult.resourceCount,
			"observabilityReleaseManaged", obsResult.managed)
		return ctrl.Result{Requeue: true}, nil
	}

	// Evaluate resource readiness from dataplane Release status (with component for workload type)
	if err := r.setResourcesReadyStatus(ctx, releaseBinding, dataPlaneRelease, component); err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to set resources ready status: %w", err)
	}

	return ctrl.Result{}, nil
}

// handleUndeploy deletes the Release resources when ReleaseState is Undeploy.
// If the Release doesn't exist, marks the binding as undeployed.
// If the Release exists but is being deleted, reports "being undeployed".
func (r *Reconciler) handleUndeploy(ctx context.Context,
	releaseBinding *openritiv1alpha1.ReleaseBinding,
	componentRelease *openritiv1alpha1.ComponentRelease) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// Get release names
	dpReleaseName := makeDataPlaneReleaseName(componentRelease, releaseBinding)
	obsReleaseName := makeObservabilityReleaseName(componentRelease, releaseBinding)

	// Track release existence and deletion state
	releaseFound := false
	deletionPending := false

	// Try to delete dataplane Release
	dataPlaneRelease := &openritiv1alpha1.RenderedRelease{}
	err := r.Get(ctx, types.NamespacedName{
		Name:      dpReleaseName,
		Namespace: releaseBinding.Namespace,
	}, dataPlaneRelease)

	if err == nil {
		releaseFound = true
		if dataPlaneRelease.DeletionTimestamp.IsZero() {
			if err := r.Delete(ctx, dataPlaneRelease); err != nil {
				err = fmt.Errorf("failed to delete dataplane release %q: %w", dpReleaseName, err)
				controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
					ReasonReleaseDeletionFailed, err.Error())
				return ctrl.Result{}, err
			}
			logger.Info("Deleted dataplane Release for undeploy", "release", dpReleaseName)
		}
		deletionPending = true
	} else if !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("failed to get dataplane Release for undeploy: %w", err)
	}

	// Try to delete observability Release
	observabilityRelease := &openritiv1alpha1.RenderedRelease{}
	err = r.Get(ctx, types.NamespacedName{
		Name:      obsReleaseName,
		Namespace: releaseBinding.Namespace,
	}, observabilityRelease)

	if err == nil {
		releaseFound = true
		if observabilityRelease.DeletionTimestamp.IsZero() {
			if err := r.Delete(ctx, observabilityRelease); err != nil {
				err = fmt.Errorf("failed to delete observability release %q: %w", obsReleaseName, err)
				controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
					ReasonReleaseDeletionFailed, err.Error())
				return ctrl.Result{}, err
			}
			logger.Info("Deleted observability Release for undeploy", "release", obsReleaseName)
		}
		deletionPending = true
	} else if !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf("failed to get observability Release for undeploy: %w", err)
	}

	// Set conditions based on Release state
	if deletionPending {
		// Release(s) exist but being deleted
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonResourcesUndeployed, "Resources being undeployed")
		controller.MarkFalseCondition(releaseBinding, ConditionResourcesReady,
			ReasonResourcesUndeployed, "Resources being undeployed")
		return ctrl.Result{}, nil
	}

	if !releaseFound {
		// All Releases are gone - mark as undeployed
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonResourcesUndeployed, "Resources undeployed")
		controller.MarkFalseCondition(releaseBinding, ConditionResourcesReady,
			ReasonResourcesUndeployed, "Resources undeployed")
		return ctrl.Result{}, nil
	}

	// Releases were just deleted, requeue to check completion
	return ctrl.Result{Requeue: true}, nil
}

// observabilityReleaseResult holds the result of reconciling an observability Release.
type observabilityReleaseResult struct {
	releaseName       string
	operation         controllerutil.OperationResult
	resourceCount     int
	managed           bool
	ownershipConflict bool
	// skipReason explains why the observability Release was skipped when managed == false.
	// Empty when managed == true.
	skipReason string
}

// reconcileObservabilityRelease handles the creation, update, or cleanup of the observability plane Release.
// It returns the result of the operation and any error encountered.
func (r *Reconciler) reconcileObservabilityRelease(
	ctx context.Context,
	releaseBinding *openritiv1alpha1.ReleaseBinding,
	componentRelease *openritiv1alpha1.ComponentRelease,
	dataPlaneResult *controller.DataPlaneResult,
	observabilityPlaneReleaseResources []openritiv1alpha1.RenderedManifest,
) (observabilityReleaseResult, error) {
	logger := log.FromContext(ctx)

	// Determine if we should create/manage an observability Release:
	// 1. There must be observability plane resources to deploy
	// 2. ObservabilityPlane must resolve (with default fallback)
	shouldManage := false
	var skipReason string
	if len(observabilityPlaneReleaseResources) == 0 {
		skipReason = "no observability resources to deploy"
	} else {
		// Resolve the ObservabilityPlane (falls back to the default when not explicitly specified).
		// Only a genuine not-found means there is nothing to attach to, so skipping is correct. A
		// transient lookup failure must requeue instead: skipping it would tear down an already-deployed
		// observability Release (see the cleanup below) and leave it absent until an unrelated reconcile.
		if _, err := dataPlaneResult.GetObservabilityPlane(ctx, r.Client); err != nil {
			if !apierrors.IsNotFound(err) {
				// Surface the transient failure on the status the same way the create/update path
				// below does, then return so the item requeues with backoff.
				msg := fmt.Sprintf("Failed to resolve ObservabilityPlane: %v", err)
				controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
					ReasonReleaseUpdateFailed, msg)
				return observabilityReleaseResult{}, fmt.Errorf("failed to resolve ObservabilityPlane: %w", err)
			}
			skipReason = fmt.Sprintf("ObservabilityPlane not found: %v", err)
			logger.Info("Skipping observability Release reconciliation", "reason", skipReason)
		} else {
			shouldManage = true
		}
	}

	releaseName := makeObservabilityReleaseName(componentRelease, releaseBinding)

	result := observabilityReleaseResult{
		releaseName:   releaseName,
		resourceCount: len(observabilityPlaneReleaseResources),
		managed:       shouldManage,
		skipReason:    skipReason,
	}

	if shouldManage {
		// Create or update observability plane Release
		observabilityRelease := &openritiv1alpha1.RenderedRelease{
			ObjectMeta: metav1.ObjectMeta{
				Name:      releaseName,
				Namespace: releaseBinding.Namespace,
			},
		}

		opOp, err := controllerutil.CreateOrUpdate(ctx, r.Client, observabilityRelease, func() error {
			// Check if we own this Release (only for existing releases)
			if observabilityRelease.UID != "" {
				hasOwner, err := controllerutil.HasOwnerReference(observabilityRelease.GetOwnerReferences(), releaseBinding, r.Scheme)
				if err != nil {
					return fmt.Errorf("failed to check owner reference: %w", err)
				}
				if !hasOwner {
					return fmt.Errorf("release exists but is not owned by this ReleaseBinding")
				}
			}

			observabilityRelease.Labels = map[string]string{
				labels.LabelKeyNamespaceName:   releaseBinding.Namespace,
				labels.LabelKeyProjectName:     releaseBinding.Spec.Owner.ProjectName,
				labels.LabelKeyComponentName:   releaseBinding.Spec.Owner.ComponentName,
				labels.LabelKeyEnvironmentName: releaseBinding.Spec.Environment,
			}
			if line := releaseBinding.Spec.Owner.ReleaseLine; line != "" {
				observabilityRelease.Labels[labels.LabelKeyReleaseLine] = line
			}

			observabilityRelease.Spec = openritiv1alpha1.RenderedReleaseSpec{
				Owner: openritiv1alpha1.RenderedReleaseOwner{
					ProjectName:   releaseBinding.Spec.Owner.ProjectName,
					ComponentName: releaseBinding.Spec.Owner.ComponentName,
				},
				EnvironmentName: releaseBinding.Spec.Environment,
				TargetPlane:     openritiv1alpha1.TargetPlaneObservabilityPlane,
				Mode:            renderedrelease.ManageMode(observabilityRelease.Spec.Mode),
				Resources:       observabilityPlaneReleaseResources,
			}

			return controllerutil.SetControllerReference(releaseBinding, observabilityRelease, r.Scheme)
		})

		if err != nil {
			// Check for ownership conflict
			if strings.Contains(err.Error(), "not owned by") {
				msg := fmt.Sprintf("Release %q exists but is owned by another resource", releaseName)
				controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
					ReasonReleaseOwnershipConflict, msg)
				logger.Error(err, msg)
				result.ownershipConflict = true
				return result, nil
			}

			// Transient errors
			msg := fmt.Sprintf("Failed to reconcile observability plane Release: %v", err)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
				ReasonReleaseUpdateFailed, msg)
			logger.Error(err, "Failed to reconcile observability plane Release", "release", releaseName)
			return result, err
		}

		result.operation = opOp
		return result, nil
	}

	// Clean up existing observability Release if it exists but we no longer need it
	// (e.g., ObservabilityPlaneRef was removed or no more observability resources)
	existingObsRelease := &openritiv1alpha1.RenderedRelease{}
	switch err := r.Get(ctx, types.NamespacedName{
		Name:      releaseName,
		Namespace: releaseBinding.Namespace,
	}, existingObsRelease); {
	case apierrors.IsNotFound(err):
		// Nothing to clean up.
	case err != nil:
		// A transient read failure must requeue rather than silently leave a stale Release behind,
		// and it is surfaced on the status the same way the resolution path above is.
		msg := fmt.Sprintf("Failed to get observability Release for cleanup: %v", err)
		controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced,
			ReasonReleaseUpdateFailed, msg)
		return result, fmt.Errorf("failed to get observability Release %q for cleanup: %w", releaseName, err)
	default:
		// Only delete a Release this ReleaseBinding owns.
		hasOwner, ownerErr := controllerutil.HasOwnerReference(existingObsRelease.GetOwnerReferences(), releaseBinding, r.Scheme)
		if ownerErr != nil {
			msg := fmt.Sprintf("Failed to check owner reference for observability Release %q: %v", releaseName, ownerErr)
			controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced, ReasonReleaseUpdateFailed, msg)
			return result, fmt.Errorf("failed to check owner reference for observability Release %q: %w", releaseName, ownerErr)
		}
		if hasOwner {
			if deleteErr := r.Delete(ctx, existingObsRelease); deleteErr != nil && !apierrors.IsNotFound(deleteErr) {
				msg := fmt.Sprintf("Failed to delete stale observability Release %q: %v", releaseName, deleteErr)
				controller.MarkFalseCondition(releaseBinding, ConditionReleaseSynced, ReasonReleaseUpdateFailed, msg)
				logger.Error(deleteErr, "Failed to delete stale observability Release", "release", releaseName)
				return result, fmt.Errorf("failed to delete stale observability Release %q: %w", releaseName, deleteErr)
			}
			logger.Info("Deleted stale observability Release", "release", releaseName, "reason", skipReason)
		}
	}

	// Mark as "skipped" for logging purposes
	result.operation = controllerutil.OperationResultNone
	return result, nil
}

// setReleaseSyncedCondition sets the ReleaseSynced condition based on operation results.
func (r *Reconciler) setReleaseSyncedCondition(
	releaseBinding *openritiv1alpha1.ReleaseBinding,
	dpReleaseName string,
	dpOp controllerutil.OperationResult,
	dpResourceCount int,
	obsResult observabilityReleaseResult,
) {
	switch dpOp {
	case controllerutil.OperationResultCreated, controllerutil.OperationResultUpdated:
		var msg string
		if obsResult.managed {
			msg = fmt.Sprintf("Dataplane Release %q %s with %d resources; observability Release %q %s with %d resources",
				dpReleaseName, dpOp, dpResourceCount,
				obsResult.releaseName, obsResult.operation, obsResult.resourceCount)
		} else {
			msg = fmt.Sprintf("Dataplane Release %q %s with %d resources (observability release skipped: %s)",
				dpReleaseName, dpOp, dpResourceCount, obsResult.skipReason)
		}
		controller.MarkTrueCondition(releaseBinding, ConditionReleaseSynced, ReasonReleaseCreated, msg)

	case controllerutil.OperationResultNone:
		var msg string
		if obsResult.managed {
			msg = fmt.Sprintf("Dataplane Release %q is up to date; observability Release %q is %s",
				dpReleaseName, obsResult.releaseName, obsResult.operation)
		} else {
			msg = fmt.Sprintf("Dataplane Release %q is up to date (observability release skipped: %s)",
				dpReleaseName, obsResult.skipReason)
		}
		controller.MarkTrueCondition(releaseBinding, ConditionReleaseSynced, ReasonReleaseSynced, msg)
	}
}

// Release naming helper functions

// makeDataPlaneReleaseName returns the name for a dataplane Release.
// Format: releaseline.RenderedReleaseName
func makeDataPlaneReleaseName(componentRelease *openritiv1alpha1.ComponentRelease, releaseBinding *openritiv1alpha1.ReleaseBinding) string {
	return releaseName(componentRelease, releaseBinding.Spec.Environment)
}

// makeObservabilityReleaseName returns the name for an observability plane Release.
// Format: the dataplane Release name followed by "-observability"
func makeObservabilityReleaseName(componentRelease *openritiv1alpha1.ComponentRelease, releaseBinding *openritiv1alpha1.ReleaseBinding) string {
	return releaseName(componentRelease, releaseBinding.Spec.Environment) + "-observability"
}

func releaseName(componentRelease *openritiv1alpha1.ComponentRelease, environment string) string {
	owner := componentRelease.Spec.Owner
	return releaseline.RenderedReleaseName(owner.ComponentName, owner.ReleaseLine, environment)
}

// previousDataPlaneResources returns the resources of the existing dataplane Release of the
// ReleaseBinding. It returns nil if the Release does not exist yet or is not controlled by the
// ReleaseBinding, and skips resources that cannot be decoded. The Release is replaced after
// rendering, so the render then goes ahead with what is available.
func (r *Reconciler) previousDataPlaneResources(
	ctx context.Context,
	releaseBinding *openritiv1alpha1.ReleaseBinding,
	releaseName string,
) ([]map[string]any, error) {
	release := &openritiv1alpha1.RenderedRelease{}
	key := client.ObjectKey{Namespace: releaseBinding.Namespace, Name: releaseName}
	if err := r.Get(ctx, key, release); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get dataplane Release %q: %w", releaseName, err)
	}
	if !metav1.IsControlledBy(release, releaseBinding) {
		return nil, nil
	}

	resources := make([]map[string]any, 0, len(release.Spec.Resources))
	for _, resource := range release.Spec.Resources {
		if resource.Object == nil || len(resource.Object.Raw) == 0 {
			continue
		}
		// Decode with encoding/json rather than unstructured, which turns whole numbers into int64.
		// The pipeline compares against a JSON copy of the current render, which has float64 numbers.
		var obj map[string]any
		if err := json.Unmarshal(resource.Object.Raw, &obj); err != nil {
			continue
		}
		if obj != nil {
			resources = append(resources, obj)
		}
	}
	return resources, nil
}

// Helper functions to build snapshot structures from ComponentRelease

func buildComponentFromRelease(componentRelease *openritiv1alpha1.ComponentRelease) *openritiv1alpha1.Component {
	var parameters *runtime.RawExtension
	var traits []openritiv1alpha1.ComponentTrait

	if componentRelease.Spec.ComponentProfile != nil {
		parameters = componentRelease.Spec.ComponentProfile.Parameters
		profileTraits := componentRelease.Spec.ComponentProfile.Traits
		traits = make([]openritiv1alpha1.ComponentTrait, 0, len(profileTraits))
		for _, pt := range profileTraits {
			traits = append(traits, openritiv1alpha1.ComponentTrait(pt))
		}
	}

	return &openritiv1alpha1.Component{
		ObjectMeta: metav1.ObjectMeta{
			Name:      componentRelease.Spec.Owner.ComponentName,
			Namespace: componentRelease.Namespace,
		},
		Spec: openritiv1alpha1.ComponentSpec{
			Owner: openritiv1alpha1.ComponentOwner{
				ProjectName: componentRelease.Spec.Owner.ProjectName,
			},
			Parameters: parameters,
			Traits:     traits,
		},
	}
}

func buildComponentTypeFromRelease(componentRelease *openritiv1alpha1.ComponentRelease) *openritiv1alpha1.ComponentType {
	return &openritiv1alpha1.ComponentType{
		ObjectMeta: metav1.ObjectMeta{
			// Name identifies the ComponentType in post-render validation error messages,
			// so use the frozen reference name rather than a placeholder.
			Name:      componentRelease.Spec.ComponentType.Name,
			Namespace: componentRelease.Namespace,
		},
		Spec: componentRelease.Spec.ComponentType.Spec,
	}
}

func buildTraitsFromRelease(componentRelease *openritiv1alpha1.ComponentRelease) []openritiv1alpha1.Trait {
	if len(componentRelease.Spec.Traits) == 0 {
		return nil
	}

	traits := make([]openritiv1alpha1.Trait, 0, len(componentRelease.Spec.Traits))
	for _, rt := range componentRelease.Spec.Traits {
		traits = append(traits, openritiv1alpha1.Trait{
			TypeMeta: metav1.TypeMeta{
				Kind:       string(rt.Kind),
				APIVersion: openritiv1alpha1.GroupVersion.String(),
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      rt.Name,
				Namespace: componentRelease.Namespace,
			},
			Spec: rt.Spec,
		})
	}
	return traits
}

func buildWorkloadFromRelease(componentRelease *openritiv1alpha1.ComponentRelease) *openritiv1alpha1.Workload {
	return &openritiv1alpha1.Workload{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "from-release", // Name doesn't matter for rendering
			Namespace: componentRelease.Namespace,
		},
		Spec: openritiv1alpha1.WorkloadSpec{
			Owner: openritiv1alpha1.WorkloadOwner{
				ProjectName:   componentRelease.Spec.Owner.ProjectName,
				ComponentName: componentRelease.Spec.Owner.ComponentName,
			},
			WorkloadTemplateSpec: componentRelease.Spec.Workload,
		},
	}
}

// convertToReleaseResources converts unstructured resources to Release.Resource format
func (r *Reconciler) convertToReleaseResources(
	resources []map[string]any,
) ([]openritiv1alpha1.RenderedManifest, error) {
	releaseResources := make([]openritiv1alpha1.RenderedManifest, 0, len(resources))

	for i, resource := range resources {
		// Generate resource ID
		id := r.generateResourceID(resource, i)

		// Marshal to JSON bytes
		rawJSON, err := json.Marshal(resource)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal resource to JSON (resourceID: %s): %w", id, err)
		}

		releaseResources = append(releaseResources, openritiv1alpha1.RenderedManifest{
			ID: id,
			Object: &runtime.RawExtension{
				Raw: rawJSON,
			},
		})
	}
	return releaseResources, nil
}

// generateResourceID creates a unique ID for a resource
func (r *Reconciler) generateResourceID(resource map[string]any, index int) string {
	kind, _ := resource["kind"].(string)
	metadata, _ := resource["metadata"].(map[string]any)
	name, _ := metadata["name"].(string)

	if kind != "" && name != "" {
		resourceID := fmt.Sprintf("%s-%s", strings.ToLower(kind), name)
		if len(resourceID) > dpkubernetes.MaxLabelNameLength {
			return dpkubernetes.GenerateK8sNameWithLengthLimit(dpkubernetes.MaxLabelNameLength,
				strings.ToLower(kind),
				name)
		}
		return resourceID
	}

	// Fallback: use index
	return fmt.Sprintf("resource-%d", index)
}

// endpointMeta holds the type and visibility configuration of a workload endpoint.
type endpointMeta struct {
	endpointType openritiv1alpha1.EndpointProtocol
	visibility   []openritiv1alpha1.EndpointVisibility
}

// indexedRoute is a Gateway API route resource paired with its kind so the URL
// resolution pass can pick path-extraction and listener-targeting rules without
// re-inspecting the unstructured object.
type indexedRoute struct {
	obj  *unstructured.Unstructured
	kind string
}

// endpointRoutes holds the indexed Gateway API route for a single endpoint,
// split into external and internal buckets. The TLS trait keeps route kinds
// mutually exclusive per visibility, so a single pointer per bucket is enough.
type endpointRoutes struct {
	external *indexedRoute
	internal *indexedRoute
}

// resolveEndpointURLStatuses matches each rendered Gateway API route (HTTPRoute,
// GRPCRoute, or TLSRoute) to a named workload endpoint using the
// openriti.dev/endpoint-name and openriti.dev/endpoint-visibility labels,
// then derives the invoke URLs from the route hostname (and HTTPRoute path).
// The gateway port is selected based on endpoint visibility: external visibility
// uses the external ingress gateway; all other visibilities use the internal
// ingress gateway. Environment-level gateway configuration takes precedence over
// dataplane-level configuration. HTTPRoute and GRPCRoute populate the http/https
// listener URLs; TLSRoute populates the tls listener URL. URL schemes are
// derived from the endpoint type (e.g. ws/wss for Websocket, grpc/grpcs for gRPC).
func resolveEndpointURLStatuses(
	ctx context.Context,
	resources []openritiv1alpha1.RenderedManifest,
	endpoints map[string]openritiv1alpha1.WorkloadEndpoint,
	environment *openritiv1alpha1.Environment,
	dataPlane *openritiv1alpha1.DataPlane,
) []openritiv1alpha1.EndpointURLStatus {
	logger := log.FromContext(ctx).WithName("endpoint-resolver")

	if len(endpoints) == 0 {
		logger.Info("No workload endpoints defined, skipping endpoint URL resolution")
		return nil
	}

	// Build a map of endpoint name → endpointMeta for endpoint types that some
	// route kind can expose. Routes targeting any other endpoint type are skipped
	// during the indexing pass below.
	routableEndpoints := make(map[string]endpointMeta, len(endpoints))
	for name, ep := range endpoints {
		protocol := ep.EffectiveProtocol()
		if !isRoutableEndpointType(protocol) {
			logger.Info("Skipping endpoint type not exposed by any Gateway API route",
				"name", name, "protocol", protocol)
			continue
		}
		routableEndpoints[name] = endpointMeta{
			endpointType: protocol,
			visibility:   ep.Visibility, //nolint:staticcheck // deprecated field still supported for backward compatibility
		}
		logger.Info("Registered routable endpoint", "name", name, "protocol", protocol)
	}

	// First pass: index Gateway API routes by endpoint name into external/internal
	// buckets. No URL resolution happens here — just collect the objects.
	routeIndex := make(map[string]*endpointRoutes)
	for i := range resources {
		res := &resources[i]
		if res.Object == nil || len(res.Object.Raw) == 0 {
			continue
		}

		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(res.Object.Raw); err != nil {
			logger.Error(err, "Failed to unmarshal resource", "resourceID", res.ID)
			continue
		}

		if obj.GetObjectKind().GroupVersionKind().Group != gatewayAPIGroup {
			continue
		}
		kind := obj.GetKind()
		compat, isRoute := routeKindCompat[kind]
		if !isRoute {
			continue
		}

		objLabels := obj.GetLabels()
		endpointName := objLabels[labels.LabelKeyEndpointName]
		if endpointName == "" {
			logger.Info("Route missing endpoint-name label, skipping",
				"kind", kind, "routeName", obj.GetName())
			continue
		}

		meta, ok := routableEndpoints[endpointName]
		if !ok {
			logger.Info("Route endpoint name not in routable endpoints, skipping",
				"kind", kind, "routeName", obj.GetName(), "endpointName", endpointName)
			continue
		}

		if !compat[meta.endpointType] {
			logger.Info("Route kind incompatible with endpoint type, skipping",
				"kind", kind, "routeName", obj.GetName(),
				"endpointName", endpointName, "endpointType", meta.endpointType)
			continue
		}

		if _, ok := routeIndex[endpointName]; !ok {
			routeIndex[endpointName] = &endpointRoutes{}
		}

		route := &indexedRoute{obj: obj, kind: kind}
		visibility := openritiv1alpha1.EndpointVisibility(objLabels[labels.LabelKeyEndpointVisibility])
		bucket := &routeIndex[endpointName].internal
		if visibility == openritiv1alpha1.EndpointVisibilityExternal {
			bucket = &routeIndex[endpointName].external
		}
		if *bucket != nil {
			logger.Info("Multiple routes target the same endpoint+visibility, overwriting",
				"endpointName", endpointName, "visibility", visibility,
				"existingKind", (*bucket).kind, "newKind", kind)
		}
		*bucket = route
	}

	// Second pass: iterate endpoints in sorted order and build one EndpointURLStatus per endpoint.
	endpointNames := make([]string, 0, len(routableEndpoints))
	for name := range routableEndpoints {
		endpointNames = append(endpointNames, name)
	}
	sort.Strings(endpointNames)

	result := make([]openritiv1alpha1.EndpointURLStatus, 0, len(endpointNames))
	for _, name := range endpointNames {
		routes, ok := routeIndex[name]
		if !ok {
			continue
		}

		epType := routableEndpoints[name].endpointType
		status := openritiv1alpha1.EndpointURLStatus{
			Name: name,
			Type: epType,
		}

		if r := routes.external; r != nil {
			hostname := extractFirstHostname(r.obj)
			gwEndpoint := resolveGatewayEndpointByVisibility(openritiv1alpha1.EndpointVisibilityExternal, environment, dataPlane)
			if hostname == "" || gwEndpoint == nil {
				logger.Info("No external gateway endpoint configured, skipping", "endpointName", name)
			} else {
				status.ExternalURLs = buildRouteURLs(r.kind, epType, hostname, routePath(r), gwEndpoint)
				logger.Info("Resolved external endpoint URLs",
					"endpointName", name, "kind", r.kind, "hostname", hostname)
			}
		}

		if r := routes.internal; r != nil {
			hostname := extractFirstHostname(r.obj)
			visibilityStr := r.obj.GetLabels()[labels.LabelKeyEndpointVisibility]
			gwEndpoint := resolveGatewayEndpointByVisibility(openritiv1alpha1.EndpointVisibility(visibilityStr), environment, dataPlane)
			if hostname == "" || gwEndpoint == nil {
				logger.Info("No internal gateway endpoint configured, skipping",
					"endpointName", name, "visibility", visibilityStr)
			} else {
				status.InternalURLs = buildRouteURLs(r.kind, epType, hostname, routePath(r), gwEndpoint)
				logger.Info("Resolved internal endpoint URLs",
					"endpointName", name, "kind", r.kind,
					"hostname", hostname, "visibility", visibilityStr)
			}
		}

		result = append(result, status)
	}
	return result
}

// isRoutableEndpointType reports whether any route kind can expose this endpoint type.
func isRoutableEndpointType(t openritiv1alpha1.EndpointProtocol) bool {
	for _, compat := range routeKindCompat {
		if compat[t] {
			return true
		}
	}
	return false
}

// routePath returns the URL base path that clients use to reach the endpoint via
// the gateway. A route may advertise this explicitly through the
// openriti.dev/endpoint-base-path annotation; this is required for routes that
// render one match per API resource (e.g. an HTTPRoute with an Exact match per
// OpenAPI path), where the first match is a specific operation rather than the
// endpoint base. When the annotation is absent, fall back to the first HTTPRoute
// match path — the prefix-routing convention where the single match value is the
// exposed base. GRPCRoute (method-based) and TLSRoute (SNI-based) carry no path.
func routePath(r *indexedRoute) string {
	if base := r.obj.GetAnnotations()[labels.AnnotationKeyEndpointBasePath]; base != "" {
		return base
	}
	if r.kind == httpRouteKind {
		return extractFirstPathValue(r.obj)
	}
	return ""
}

// buildRouteURLs constructs an EndpointGatewayURLs by writing into the listener
// fields that the given route kind targets. HTTPRoute and GRPCRoute populate
// urls.HTTP (cleartext) and urls.HTTPS (gateway-terminated TLS); TLSRoute
// populates urls.TLS (SNI passthrough, application terminates TLS). The URL
// scheme inside each entry is derived from the workload endpoint type — the
// field name reflects the gateway listener, not the scheme.
func buildRouteURLs(
	routeKind string,
	epType openritiv1alpha1.EndpointProtocol,
	hostname, path string,
	ep *openritiv1alpha1.GatewayEndpointSpec,
) *openritiv1alpha1.EndpointGatewayURLs {
	if ep == nil {
		return nil
	}
	urls := &openritiv1alpha1.EndpointGatewayURLs{}
	switch routeKind {
	case httpRouteKind, grpcRouteKind:
		if ep.HTTP != nil {
			urls.HTTP = buildInvokeURL(schemeFor(epType, false), hostname, path, ep.HTTP.Port)
		}
		if ep.HTTPS != nil {
			urls.HTTPS = buildInvokeURL(schemeFor(epType, true), hostname, path, ep.HTTPS.Port)
		}
	case tlsRouteKind:
		if ep.TLS != nil {
			urls.TLS = buildInvokeURL(schemeFor(epType, true), hostname, path, ep.TLS.Port)
		}
	}
	if urls.HTTP == nil && urls.HTTPS == nil && urls.TLS == nil {
		return nil
	}
	return urls
}

// schemeFor returns the URL scheme used by clients of the given endpoint type.
// The tls flag selects between the cleartext form (over the http listener) and
// the TLS form (over the https or tls listener). Returns "" for endpoint types
// that don't have a meaningful URL scheme for the requested TLS variant
// (e.g. TCP without TLS).
func schemeFor(t openritiv1alpha1.EndpointProtocol, tls bool) string {
	switch t {
	case openritiv1alpha1.EndpointProtocolHTTP, openritiv1alpha1.EndpointProtocolGraphQL:
		if tls {
			return schemeHTTPS
		}
		return schemeHTTP
	case openritiv1alpha1.EndpointProtocolWebsocket:
		if tls {
			return schemeWSS
		}
		return schemeWS
	case openritiv1alpha1.EndpointProtocolGRPC:
		if tls {
			return schemeGRPCS
		}
		return schemeGRPC
	case openritiv1alpha1.EndpointProtocolTCP:
		if tls {
			return schemeTLS
		}
	}
	return ""
}

// buildInvokeURL constructs a single EndpointURL from the given components.
func buildInvokeURL(scheme, hostname, path string, port int32) *openritiv1alpha1.EndpointURL {
	return &openritiv1alpha1.EndpointURL{
		Scheme: scheme,
		Host:   hostname,
		Port:   port,
		Path:   path,
	}
}

// extractFirstHostname returns the first entry of spec.hostnames[], or "" if absent.
func extractFirstHostname(obj *unstructured.Unstructured) string {
	hostnames, found, err := unstructured.NestedStringSlice(obj.Object, "spec", "hostnames")
	if err != nil || !found || len(hostnames) == 0 {
		return ""
	}
	return hostnames[0]
}

// extractFirstPathValue walks spec.rules[0].matches[0].path.value and returns the path string.
// Returns "" when the HTTPRoute has no path match rule (e.g. root-path webapps).
func extractFirstPathValue(obj *unstructured.Unstructured) string {
	rules, found, err := unstructured.NestedSlice(obj.Object, "spec", "rules")
	if err != nil || !found || len(rules) == 0 {
		return ""
	}

	firstRule, ok := rules[0].(map[string]interface{})
	if !ok {
		return ""
	}

	matches, found, err := unstructured.NestedSlice(firstRule, "matches")
	if err != nil || !found || len(matches) == 0 {
		return ""
	}

	firstMatch, ok := matches[0].(map[string]interface{})
	if !ok {
		return ""
	}

	value, _, _ := unstructured.NestedString(firstMatch, "path", "value")
	return value
}

// resolveGatewayEndpointByVisibility returns the GatewayEndpointSpec for the ingress gateway
// based on endpoint visibility. External visibility maps to the external gateway endpoint;
// all other visibilities (internal, namespace, project) map to the internal gateway endpoint.
// Environment-level gateway configuration takes precedence over dataplane-level configuration.
// Returns nil if no gateway endpoint is configured for the given visibility.
func resolveGatewayEndpointByVisibility(
	visibility openritiv1alpha1.EndpointVisibility,
	env *openritiv1alpha1.Environment,
	dp *openritiv1alpha1.DataPlane,
) *openritiv1alpha1.GatewayEndpointSpec {
	if dp == nil {
		return nil
	}

	// Use environment-level gateway config if present, otherwise fall back to dataplane.
	spec := dp.Spec.Gateway
	if env != nil && env.Spec.Gateway.Ingress != nil {
		spec = env.Spec.Gateway
	}

	// If no ingress configured, we can't resolve an endpoint as we don't support egress gateways.
	// TODO: Add support for egress gateway endpoints and update this logic accordingly.
	if spec.Ingress == nil {
		return nil
	}

	if visibility == openritiv1alpha1.EndpointVisibilityExternal {
		return spec.Ingress.External
	}
	return spec.Ingress.Internal
}

// getDefaultNotificationChannelName returns the name of the environment's default
// ObservabilityAlertsNotificationChannel, or "" when no channel is marked as default.
// When several are marked, the most recently created one wins, with the name as tie-break.
func (r *Reconciler) getDefaultNotificationChannelName(ctx context.Context, namespace, environment string) (string, error) {
	var channels openritiv1alpha1.ObservabilityAlertsNotificationChannelList
	if err := r.List(ctx, &channels, client.InNamespace(namespace)); err != nil {
		return "", fmt.Errorf("failed to list ObservabilityAlertsNotificationChannels: %w", err)
	}

	var def *openritiv1alpha1.ObservabilityAlertsNotificationChannel
	marked := 0
	for i := range channels.Items {
		ch := &channels.Items[i]
		if ch.Spec.Environment != environment || !ch.Spec.IsEnvDefault || !ch.DeletionTimestamp.IsZero() {
			continue
		}
		marked++
		if def == nil ||
			ch.CreationTimestamp.After(def.CreationTimestamp.Time) ||
			(ch.CreationTimestamp.Time.Equal(def.CreationTimestamp.Time) && ch.Name < def.Name) {
			def = ch
		}
	}
	if def == nil {
		return "", nil
	}
	if marked > 1 {
		log.FromContext(ctx).V(1).Info("Multiple default notification channels found, using the most recently created",
			"environment", environment, "channel", def.Name, "count", marked)
	}
	return def.Name, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.APIReader == nil {
		r.APIReader = mgr.GetAPIReader()
	}
	if r.Pipeline == nil {
		r.Pipeline = componentpipeline.NewPipeline(
			componentpipeline.WithCostLimit(r.CELCostLimit),
			componentpipeline.WithRenderTimeout(r.RenderTimeout),
			componentpipeline.WithReferencedConfigRollout(r.ReferencedConfigRollout),
		)
	}
	if r.Recorder == nil {
		r.Recorder = mgr.GetEventRecorderFor("releasebinding-controller")
	}

	ctx := context.Background()

	// Setup field index for SecretReferences (reads from status.secretReferenceNames)
	if err := r.setupSecretReferencesIndex(ctx, mgr); err != nil {
		return fmt.Errorf("failed to setup SecretReferences index: %w", err)
	}

	// Setup field index for connection targets (reads from status.connectionTargets)
	if err := r.setupConnectionTargetsIndex(ctx, mgr); err != nil {
		return fmt.Errorf("failed to setup connection targets index: %w", err)
	}

	// Setup field index for resource dependency targets (reads from status.resourceDependencyTargets)
	if err := r.setupResourceDependencyTargetsIndex(ctx, mgr); err != nil {
		return fmt.Errorf("failed to setup resource dependency targets index: %w", err)
	}

	// Setup field index for the target Environment (reads from spec.environment)
	if err := r.setupEnvironmentIndex(ctx, mgr); err != nil {
		return fmt.Errorf("failed to setup environment index: %w", err)
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&openritiv1alpha1.ReleaseBinding{}).
		Owns(&openritiv1alpha1.RenderedRelease{}).
		// Revisions are listed from the cache when recording. Their spec never
		// changes, so the predicate passes only create and delete events and the
		// controller's own status writes on revisions do not re-trigger it.
		Owns(&openritiv1alpha1.ReleaseBindingRevision{},
			builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(&openritiv1alpha1.Component{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForComponent)).
		Watches(&openritiv1alpha1.ComponentRelease{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForComponentRelease),
			builder.WithPredicates(componentReleaseCreatedPredicate())).
		Watches(&openritiv1alpha1.ReleaseLine{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForReleaseLine)).
		Watches(&openritiv1alpha1.ProjectReleaseBinding{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForProjectReleaseBinding),
			builder.WithPredicates(projectreleasebinding.ObserveChangedPredicate())).
		Watches(
			&openritiv1alpha1.SecretReference{},
			handler.EnqueueRequestsFromMapFunc(r.listReleaseBindingsForSecretReference),
		).
		Watches(
			&openritiv1alpha1.ReleaseBinding{},
			handler.EnqueueRequestsFromMapFunc(r.findConsumerReleaseBindings),
			builder.WithPredicates(endpointStatusChangedPredicate()),
		).
		// The two consumer-side watches do not form a cycle: the endpoint watch enqueues
		// on Status.Endpoints changes, while the resource-dep watch enqueues on a
		// ResourceReleaseBinding's Status.Outputs changes. A consumer reconcile may
		// update its own Status.Endpoints (re-entering the endpoint watch) but never
		// updates a ResourceReleaseBinding, so the resource-dep watch is fed only by the
		// independent ResourceReleaseBinding controller.
		Watches(
			&openritiv1alpha1.ResourceReleaseBinding{},
			handler.EnqueueRequestsFromMapFunc(r.findConsumerReleaseBindingsForResourceReleaseBinding),
			builder.WithPredicates(resourceReleaseBindingOutputsChangedPredicate()),
		).
		// A DataPlane's annotations and spec feed the render context (annotations are exposed
		// to CEL as dataplane.annotations), so re-render the bindings that use it when it
		// changes instead of waiting for the periodic resync.
		Watches(
			&openritiv1alpha1.DataPlane{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForDataPlane),
			builder.WithPredicates(dataPlaneRenderInputsChangedPredicate()),
		).
		Watches(
			&openritiv1alpha1.ClusterDataPlane{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForClusterDataPlane),
			builder.WithPredicates(dataPlaneRenderInputsChangedPredicate()),
		).
		// Wake bindings stuck on EnvironmentNotFound when their Environment appears, and
		// re-render on spec changes (the gateway settings feed the render context). The
		// Environment controller also writes status and a finalizer, which rendering
		// never reads, so skip updates that leave the generation unchanged.
		Watches(
			&openritiv1alpha1.Environment{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForEnvironment),
			builder.WithPredicates(predicate.GenerationChangedPredicate{}),
		).
		// The environment's default notification channel feeds the render context
		// (environment.defaultNotificationChannel), so re-render when it may have changed.
		Watches(
			&openritiv1alpha1.ObservabilityAlertsNotificationChannel{},
			handler.EnqueueRequestsFromMapFunc(r.findReleaseBindingsForNotificationChannel),
			builder.WithPredicates(notificationChannelDefaultChangedPredicate()),
		).
		Named("releasebinding").
		Complete(r)
}

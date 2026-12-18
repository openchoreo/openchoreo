// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package renderedrelease

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	kubernetesClient "github.com/openchoreo/openchoreo/internal/clients/kubernetes"
	"github.com/openchoreo/openchoreo/internal/controller"
	"github.com/openchoreo/openchoreo/internal/labels"
)

const (
	// ControllerName is the name of the controller managing RenderedRelease resources
	ControllerName = "renderedrelease-controller"

	targetPlaneDataPlane          = "dataplane"
	targetPlaneObservabilityPlane = "observabilityplane"

	appsAPIGroup    = "apps"
	deploymentKind  = "Deployment"
	statefulSetKind = "StatefulSet"

	namespaceKind = "Namespace"

	batchAPIGroup = "batch"
	cronJobKind   = "CronJob"

	// reasonProgressDeadlineExceeded is the Deployment Progressing condition reason
	// Kubernetes sets when a rollout exceeds progressDeadlineSeconds.
	reasonProgressDeadlineExceeded = "ProgressDeadlineExceeded"

	// DefaultStableInterval is the stable requeue interval when neither the release nor
	// the controller sets one. Every stable release costs one reconcile per interval, so
	// with many releases on a remote plane it can need more workers than the controller
	// has; raise --renderedrelease-stable-interval there.
	DefaultStableInterval = 1 * time.Minute
	// DefaultProgressingInterval is the progressing requeue interval when neither the
	// release nor the controller sets one.
	DefaultProgressingInterval = 10 * time.Second
)

// Reconciler reconciles a RenderedRelease object
type Reconciler struct {
	client.Client
	PlaneClientProvider kubernetesClient.PlaneClientProvider
	Scheme              *runtime.Scheme

	// StableInterval is how long a release whose resources are all stable waits before
	// the next check, when its spec.interval is unset. Zero uses DefaultStableInterval.
	StableInterval time.Duration
	// ProgressingInterval is how long a release with transitioning resources waits before
	// the next check, when its spec.progressingInterval is unset. Zero uses
	// DefaultProgressingInterval.
	ProgressingInterval time.Duration
}

// TODO: Optimize to apply resource only if spec has changed
// TODO: Add events and conditions

// +kubebuilder:rbac:groups=openchoreo.dev,resources=renderedreleases,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openchoreo.dev,resources=renderedreleases/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=renderedreleases/finalizers,verbs=update
// +kubebuilder:rbac:groups=openchoreo.dev,resources=clusterdataplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups=openchoreo.dev,resources=clusterobservabilityplanes,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create
// +kubebuilder:rbac:groups="",resources=events,verbs=create
// +kubebuilder:rbac:groups="networking.k8s.io",resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.19.1/pkg/reconcile
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	// Fetch the RenderedRelease instance
	release := &openchoreov1alpha1.RenderedRelease{}
	if err := r.Get(ctx, req.NamespacedName, release); err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("RenderedRelease resource not found. Ignoring since it must be deleted.")
			return ctrl.Result{}, nil
		}
		logger.Error(err, "Failed to get RenderedRelease")
		return ctrl.Result{}, err
	}

	old := release.DeepCopy()

	// Handle the deletion of the Release
	if !release.DeletionTimestamp.IsZero() {
		logger.Info("Finalizing Release")
		return r.finalize(ctx, old, release)
	}

	// Ensure the finalizer is added to the Release
	if finalizerAdded, err := r.ensureFinalizer(ctx, release); err != nil || finalizerAdded {
		// Return after adding the finalizer to ensure the finalizer is persisted
		return ctrl.Result{}, err
	}

	// Get plane client (dataplane or observabilityplane) for the environment based on targetPlane
	targetPlane := release.Spec.TargetPlane
	if targetPlane == "" {
		targetPlane = targetPlaneDataPlane // Default to dataplane if not specified (avoid breaking change)
	}

	var planeClient client.Client
	var err error
	switch targetPlane {
	case targetPlaneObservabilityPlane:
		planeClient, err = r.getOPClient(ctx, release.Namespace, release.Spec.EnvironmentName)
		if err != nil {
			logger.Error(err, "Failed to get observability plane client")
			return ctrl.Result{}, err
		}
	case targetPlaneDataPlane:
		fallthrough
	default:
		planeClient, err = r.getDPClient(ctx, release.Namespace, release.Spec.EnvironmentName)
		if err != nil {
			logger.Error(err, "Failed to get dataplane client")
			return ctrl.Result{}, err
		}
	}

	// Observed resources are read in both modes. They are read before the apply so that
	// a failed apply still publishes them.
	observedEntries := resolveObservedResources(release.Spec.ObservedResources)
	observed := r.readObservedResources(ctx, planeClient, old, observedEntries)
	setObservedConditions(release, observedEntries, observed.failures)

	// The mode only decides what happens to spec.resources. In Observe mode nothing
	// is desired, so the cleanup below removes whatever this release applied
	// earlier, and gives back what is or was claimed: that is the rollback when a
	// binding moves back to observing.
	var desiredResources []*unstructured.Unstructured
	if effectiveMode(release) == openchoreov1alpha1.RenderedReleaseModeManage {
		desiredResources, err = r.makeDesiredResources(release)
		if err != nil {
			logger.Error(err, "Failed to make desired resources")
			return ctrl.Result{}, err
		}

		// Nothing is written, not even a namespace, unless everything may be.
		resources, err := checkOwnership(ctx, planeClient, release, desiredResources)
		if err != nil {
			var refused *refusedError
			if errors.As(err, &refused) {
				return r.markApplyRefused(ctx, old, release, observed.statuses, refused)
			}
			logger.Error(err, "Failed to check who owns the resources to apply")
			return r.markApplyFailed(ctx, old, release, observed.statuses, err)
		}

		// Record the kinds before anything is written, so that cleanup finds what this
		// pass applies even when it fails partway or the release is deleted before its end.
		if err := r.recordAppliedKinds(ctx, old, release, desiredResources); err != nil {
			logger.Error(err, "Failed to record the kinds to apply")
			return ctrl.Result{}, err
		}

		// Ensure namespaces exist before applying resources on the observability plane only.
		// The data plane's cell namespace is owned by the ProjectReleaseBinding, so the DP
		// apply path must not regain implicit namespace creation. On the observability plane
		// nothing else creates the target namespace, so we create it here.
		if targetPlane == targetPlaneObservabilityPlane {
			desiredNamespaces := r.makeDesiredNamespaces(release, desiredResources)
			created, err := r.ensureNamespaces(ctx, planeClient, desiredNamespaces)
			if err != nil {
				logger.Error(err, "Failed to ensure namespaces on observability plane")
				return ctrl.Result{}, err
			}
			markCreatedNamespaces(resources, created)
		}

		// PHASE 1: Apply desired resources to the target plane
		// This ensures all resources in the spec are created/updated with proper tracking labels
		if err := r.applyResources(ctx, planeClient, resources); err != nil {
			logger.Error(err, "Failed to apply resources to target plane", "targetPlane", targetPlane)
			return r.markApplyFailed(ctx, old, release, observed.statuses, err)
		}

		// Mark resources as successfully applied, but leave persisting it to the status
		// update at the end of this reconcile.
		// Writing it here would publish a state that contradicts itself: the condition
		// would report this generation as applied while Status.Resources still holds
		// the health of the generation being replaced. A consumer that reads the
		// condition to decide whether the health beside it is current -- which is the
		// only signal available for that -- would act on the previous revision's
		// health. The delivery events built on it reported a rollout as succeeded
		// before its pods existed.
		//
		// The apply-failure branch above still persists immediately, because there the
		// point is to surface the error before returning.
		controller.MarkTrueCondition(release, controller.ConditionType(ConditionResourcesApplied),
			controller.ConditionReason(ReasonApplySucceeded), "All resources applied successfully")
	} else {
		// Nothing in spec.resources is applied in Observe mode, so the condition is
		// False, with a reason of its own to tell it from an apply failure. How the
		// observed resources were read is ObservedResourcesRead's to report. Like the
		// apply success above, this is persisted with the status at the end, not at
		// once like an apply failure.
		controller.MarkFalseCondition(release, controller.ConditionType(ConditionResourcesApplied),
			controller.ConditionReason(ReasonObserveMode),
			"Observe mode: spec.resources are not applied, and anything applied earlier is removed, "+
				"except objects protected by observedResources, which are given back")
	}

	// PHASE 2: Discover live resources that we manage in the target plane
	// This queries current resource types (from spec), previous ones (from status.resources)
	// and every kind recorded in status.appliedKinds, to ensure we find all resources that
	// might need cleanup, preventing resource leaks
	gvks := cleanupGVKs(release, desiredResources, targetPlane)
	liveResources, err := r.listLiveResourcesByGVKs(ctx, planeClient, release, gvks)
	if err != nil {
		logger.Error(err, "Failed to list live resources from target plane", "targetPlane", targetPlane)
		return ctrl.Result{}, err
	}

	// PHASE 3: Clean up what is no longer rendered
	// Stale = live resources that are no longer in the desired spec (e.g., user removed a ConfigMap)
	// This implements Flux-style inventory cleanup to prevent resource accumulation over time
	// Stale resources are deleted, except the ones that are or were claimed, which are given
	// back. The claims' own reads find those of a kind that isn't listed.
	rendered := renderedSetOf(desiredResources)
	plan := planCleanup(release, rendered, slices.Concat(liveResources, observed.live))
	if err := r.cleanUp(ctx, planeClient, plan); err != nil {
		logger.Error(err, "Failed to clean up stale resources")
		return ctrl.Result{}, err
	}

	// Build the resource statuses first so delivery events and the status update
	// share one health evaluation
	resourceStatuses := r.buildResourceStatus(ctx, old, desiredResources, liveResources)
	release.Status.AppliedKinds = keptAppliedKinds(release.Status.AppliedKinds, desiredResources, liveResources)

	// PHASE 4: Update status with applied resources inventory (done last after all operations)
	// This maintains an inventory of what we applied for future cleanup operations.
	//
	// A successful write does not end the reconcile. The watch drops the
	// controller's own status writes (ignoreStatusOnlyUpdates), so the requeue
	// below is what brings this release back. Re-queuing on the write instead
	// loops forever when a live object's status changes on its own, such as an
	// ExternalSecret's refreshTime.
	if _, err := r.updateStatus(ctx, old, release, resourceStatuses, observed.statuses); err != nil {
		return ctrl.Result{}, err
	}

	// Pick the next check from the state just observed. Both the delay and the
	// queue priority are set on every path, so they follow the release's state
	// rather than whatever priority the request happened to be dequeued with.
	// Polls run at low priority so that real changes (spec, restart annotation,
	// deletion), which arrive through the watch at priority 0, never wait behind them.
	// Observed resources count too; transitioningRequeuePriority weighs them. So does
	// a failed read, whose entry may still show its last health. One that does not exist
	// counts only in Observe mode, or when the release renders it: otherwise it may never
	// exist, such as the old name of an object the release renders under a new one.
	awaited := observed
	if effectiveMode(release) == openchoreov1alpha1.RenderedReleaseModeManage {
		awaited = observed.withoutMissing(rendered)
	}
	if r.hasTransitioningResources(release.Status.Resources) || r.hasTransitioningResources(awaited.statuses) ||
		len(awaited.failures) > 0 {
		requeueAfter := getProgressingRequeueInterval(release, r.ProgressingInterval)
		priority := transitioningRequeuePriority(release.Status.Resources, release.Status.ObservedResources)
		logger.Info("Resources are transitioning, requeuing with configured interval",
			"requeueAfter", requeueAfter, "priority", priority)
		// A zero progressingInterval disables the requeue: RequeueAfter 0 means
		// none, and with the controller's own status writes filtered nothing else
		// brings the release back until its spec or metadata changes.
		return ctrl.Result{RequeueAfter: requeueAfter, Priority: ptr.To(priority)}, nil
	}

	// Poll workloads scaled to zero faster so an autoscaler-driven scale-up is noticed promptly.
	if hasResurrectableWorkload(desiredResources, liveResources) || hasResurrectableLiveWorkload(observed.live) {
		requeueAfter := getResurrectableRequeueInterval()
		logger.Info("Workload is scaled to zero, requeuing to detect autoscaler-driven scale-up",
			"requeueAfter", requeueAfter)
		return ctrl.Result{RequeueAfter: requeueAfter, Priority: ptr.To(requeuePriorityPoll)}, nil
	}

	requeueAfter := getStableRequeueInterval(release, r.StableInterval)
	logger.Info("Successfully applied the Release resources to the target plane",
		"targetPlane", targetPlane, "requeueAfter", requeueAfter)
	return ctrl.Result{RequeueAfter: requeueAfter, Priority: ptr.To(requeuePriorityPoll)}, nil
}

// markApplyFailed persists ResourcesApplied=False with err and returns err. It is
// written at once, so upstream controllers (e.g., ReleaseBinding) can surface the
// error before the reconcile returns. The observed resources read in this pass are
// written with it; the applied inventory is kept as it was, since nothing new was
// applied.
func (r *Reconciler) markApplyFailed(ctx context.Context, old, release *openchoreov1alpha1.RenderedRelease,
	observedStatuses []openchoreov1alpha1.RenderedManifestStatus, err error) (ctrl.Result, error) {
	controller.MarkFalseCondition(release, controller.ConditionType(ConditionResourcesApplied),
		controller.ConditionReason(ReasonApplyFailed),
		fmt.Sprintf("Failed to apply resources to target plane: %v", err))
	if _, statusErr := r.updateStatus(ctx, old, release, release.Status.Resources, observedStatuses); statusErr != nil {
		log.FromContext(ctx).Error(statusErr, "Failed to update Release status with apply error")
	}
	return ctrl.Result{}, err
}

// markApplyRefused persists ResourcesApplied=False with what was refused, the way
// markApplyFailed does. A refusal is not an error: it lasts until someone changes the
// objects or the release, so the release is checked again at the progressing interval
// instead of backing off, and at low priority.
func (r *Reconciler) markApplyRefused(ctx context.Context, old, release *openchoreov1alpha1.RenderedRelease,
	observedStatuses []openchoreov1alpha1.RenderedManifestStatus, refused *refusedError) (ctrl.Result, error) {
	log.FromContext(ctx).Info("Refused to apply resources", "refused", refused.Error())
	controller.MarkFalseCondition(release, controller.ConditionType(ConditionResourcesApplied),
		controller.ConditionReason(ReasonApplyRefused),
		fmt.Sprintf("Refused to apply, and nothing was changed: %v", refused))
	if _, err := r.updateStatus(ctx, old, release, release.Status.Resources, observedStatuses); err != nil {
		return ctrl.Result{}, err
	}
	requeueAfter := getProgressingRequeueInterval(release, r.ProgressingInterval)
	return ctrl.Result{RequeueAfter: requeueAfter, Priority: ptr.To(requeuePriorityPoll)}, nil
}

// getDPClient gets the dataplane client for the specified environment
func (r *Reconciler) getDPClient(ctx context.Context, namespaceName string, environmentName string) (client.Client, error) {
	env := &openchoreov1alpha1.Environment{}
	if err := r.Get(ctx, client.ObjectKey{Name: environmentName, Namespace: namespaceName}, env); err != nil {
		return nil, fmt.Errorf("failed to get environment %s: %w", environmentName, err)
	}

	dataPlaneResult, err := controller.GetDataPlaneFromRef(ctx, r.Client, env.Namespace, env.Spec.DataPlaneRef)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve dataplane for environment %s: %w", environmentName, err)
	}

	dpClient, err := dataPlaneResult.GetK8sClient(r.PlaneClientProvider)
	if err != nil {
		return nil, fmt.Errorf("failed to create dataplane client for %s: %w", dataPlaneResult.GetName(), err)
	}

	return dpClient, nil
}

// getOPClient gets the observability plane client for the specified environment
// It follows the chain: Environment -> DataPlane -> ObservabilityPlane
func (r *Reconciler) getOPClient(ctx context.Context, namespaceName string, environmentName string) (client.Client, error) {
	env := &openchoreov1alpha1.Environment{}
	if err := r.Get(ctx, client.ObjectKey{Name: environmentName, Namespace: namespaceName}, env); err != nil {
		return nil, fmt.Errorf("failed to get environment %s: %w", environmentName, err)
	}

	dataPlaneResult, err := controller.GetDataPlaneFromRef(ctx, r.Client, env.Namespace, env.Spec.DataPlaneRef)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve dataplane for environment %s: %w", environmentName, err)
	}

	obsResult, err := dataPlaneResult.GetObservabilityPlane(ctx, r.Client)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve observability plane for dataplane %s: %w", dataPlaneResult.GetName(), err)
	}

	opClient, err := obsResult.GetK8sClient(r.PlaneClientProvider)
	if err != nil {
		return nil, fmt.Errorf("failed to create observability plane client for %s: %w", obsResult.GetName(), err)
	}

	return opClient, nil
}

// applyResources applies the given resources to the target plane. Takeovers come last, so
// that a new object that is rejected leaves the existing ones alone.
func (r *Reconciler) applyResources(ctx context.Context, planeClient client.Client, resources []checkedResource) error {
	for _, takeOver := range []bool{false, true} {
		for _, resource := range resources {
			if resource.takeOver != takeOver {
				continue
			}
			resourceID := resource.desired.GetLabels()[labels.LabelKeyRenderedReleaseResourceID]
			if err := applyResource(ctx, planeClient, resource); err != nil {
				return fmt.Errorf("failed to apply resource %s: %w", resourceID, err)
			}
			if takeOver {
				log.FromContext(ctx).Info("Took over an existing object", "object", describeObject(resource.live))
			}
		}
	}

	return nil
}

// applyResource applies a resource using server-side apply. The plane may have changed since
// the check.
//
// An object the check found is named by its UID, so the apply is rejected when it has been
// recreated or deleted, instead of writing over the new one or creating it again.
//
// Where the check found none, one may have appeared. So the object is created without force:
// a value of the one that appeared that differs from the manifest fails the apply, and nothing
// is written. When none differs, the apply merges into it and succeeds, but then its answer
// shows another field manager, while a new object has only ours. Such an object is given back,
// and the apply fails.
func applyResource(ctx context.Context, planeClient client.Client, resource checkedResource) error {
	obj := resource.desired
	if resource.live != nil {
		// The label comes first, so a claimed object is protected before the release owns it,
		// and a crash in between leaves an object that nobody took over. One that is created now
		// is labeled right after it.
		if resource.claimed && !hasClaimedLabel(resource.live) {
			if _, err := addClaimedLabel(ctx, planeClient, resource.live); err != nil {
				return err
			}
		}
		obj.SetUID(resource.live.GetUID())
	}
	opts := []client.PatchOption{client.FieldOwner(ControllerName)}
	if !resource.missing {
		opts = append(opts, client.ForceOwnership)
	}
	if err := planeClient.Patch(ctx, obj, client.Apply, opts...); err != nil {
		if resource.missing && apierrors.IsConflict(err) {
			return fmt.Errorf("%s appeared while it was being created: %w", describeObject(obj), err)
		}
		return err
	}
	if resource.missing && hasOtherManager(obj) {
		if err := giveBack(ctx, planeClient, obj); err != nil {
			return fmt.Errorf("%s appeared while it was being created: %w", describeObject(obj), err)
		}
		return fmt.Errorf("%s appeared while it was being created, and was given back", describeObject(obj))
	}
	// A claimed object this pass created is protected from the start. If the label fails,
	// the next pass adds it before it applies the object again.
	if resource.missing && resource.claimed {
		if _, err := addClaimedLabel(ctx, planeClient, obj); err != nil {
			return err
		}
	}
	return nil
}

// hasOtherManager reports whether anything but an apply of this controller has an entry in an
// object's managedFields.
func hasOtherManager(obj *unstructured.Unstructured) bool {
	for _, entry := range obj.GetManagedFields() {
		if entry.Manager != ControllerName || entry.Operation != metav1.ManagedFieldsOperationApply {
			return true
		}
	}
	return false
}

// makeDesiredResources creates the desired resources from the Release spec
func (r *Reconciler) makeDesiredResources(release *openchoreov1alpha1.RenderedRelease) ([]*unstructured.Unstructured, error) {
	desiredObjects := make([]*unstructured.Unstructured, 0, len(release.Spec.Resources))

	restartedAt := release.Annotations[controller.AnnotationKeyRestartedAt]

	for _, resource := range release.Spec.Resources {
		// Convert RawExtension to Unstructured
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(resource.Object.Raw); err != nil {
			return nil, fmt.Errorf("failed to unmarshal resource %s: %w", resource.ID, err)
		}

		// Add tracking labels
		resourceLabels := obj.GetLabels()
		if resourceLabels == nil {
			resourceLabels = make(map[string]string)
		}
		resourceLabels[labels.LabelKeyManagedBy] = ControllerName
		resourceLabels[labels.LabelKeyRenderedReleaseResourceID] = resource.ID
		resourceLabels[labels.LabelKeyRenderedReleaseUID] = string(release.UID)
		resourceLabels[labels.LabelKeyRenderedReleaseName] = release.Name
		resourceLabels[labels.LabelKeyRenderedReleaseNamespace] = release.Namespace

		obj.SetLabels(resourceLabels)

		if restartedAt != "" {
			if err := injectRestartedAt(obj, restartedAt); err != nil {
				return nil, fmt.Errorf("failed to inject restartedAt on resource %s: %w", resource.ID, err)
			}
		}

		desiredObjects = append(desiredObjects, obj)
	}

	return desiredObjects, nil
}

// injectRestartedAt sets openchoreo.dev/restartedAt on the pod template of an
// apps/v1 Deployment so a change to the value causes the data plane to perform
// a rolling restart. It is a no-op for any other kind. Returns an error if the
// manifest is malformed (e.g. annotations is not a string map), so the caller
// can surface it instead of silently dropping the restart trigger.
func injectRestartedAt(obj *unstructured.Unstructured, value string) error {
	gvk := obj.GroupVersionKind()
	if gvk.Group != appsAPIGroup || gvk.Kind != deploymentKind {
		return nil
	}
	annotations, _, err := unstructured.NestedStringMap(obj.Object, "spec", "template", "metadata", "annotations")
	if err != nil {
		return fmt.Errorf("read pod template annotations: %w", err)
	}
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[controller.AnnotationKeyRestartedAt] = value
	if err := unstructured.SetNestedStringMap(obj.Object, annotations, "spec", "template", "metadata", "annotations"); err != nil {
		return fmt.Errorf("set pod template annotations: %w", err)
	}
	return nil
}

// makeDesiredNamespaces creates namespace objects from the desired resources with proper labels
func (r *Reconciler) makeDesiredNamespaces(release *openchoreov1alpha1.RenderedRelease, resources []*unstructured.Unstructured) []*corev1.Namespace {
	namespaceMap := make(map[string]*corev1.Namespace)

	for _, obj := range resources {
		namespaceName := obj.GetNamespace()
		if namespaceName != "" {
			if _, exists := namespaceMap[namespaceName]; !exists {
				namespaceMap[namespaceName] = &corev1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						Name: namespaceName,
						Labels: map[string]string{
							// Audit labels - track which release created this namespace
							labels.LabelKeyCreatedBy:                ControllerName,
							labels.LabelKeyRenderedReleaseName:      release.Name,
							labels.LabelKeyRenderedReleaseNamespace: release.Namespace,
							labels.LabelKeyRenderedReleaseUID:       string(release.UID),

							// Identification labels - track where this namespace belongs
							labels.LabelKeyNamespaceName:   release.Namespace,
							labels.LabelKeyEnvironmentName: release.Spec.EnvironmentName,
							labels.LabelKeyProjectName:     release.Spec.Owner.ProjectName,
						},
					},
				}
			}
		}
	}

	// Convert the map to a slice
	namespaces := make([]*corev1.Namespace, 0, len(namespaceMap))
	for _, ns := range namespaceMap {
		namespaces = append(namespaces, ns)
	}

	return namespaces
}

// markCreatedNamespaces marks the rendered Namespaces that this pass has just created as no
// longer missing: they did not appear from elsewhere.
func markCreatedNamespaces(resources []checkedResource, created sets.Set[string]) {
	for i := range resources {
		gvk := resources[i].desired.GroupVersionKind()
		if resources[i].missing && gvk.Group == "" && gvk.Kind == namespaceKind && created.Has(resources[i].desired.GetName()) {
			resources[i].missing = false
		}
	}
}

// ensureNamespaces ensures all required namespaces exist in the target plane, and returns the
// names of the ones it created.
func (r *Reconciler) ensureNamespaces(ctx context.Context, planeClient client.Client, namespaces []*corev1.Namespace) (sets.Set[string], error) {
	created := sets.New[string]()
	for _, namespace := range namespaces {
		existingNs := &corev1.Namespace{}
		err := planeClient.Get(ctx, client.ObjectKey{Name: namespace.Name}, existingNs)

		// Namespace already exists, skip to next
		if err == nil {
			continue
		}

		// Error other than NotFound
		if !apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("failed to check namespace %s: %w", namespace.Name, err)
		}

		// Namespace doesn't exist, create it
		if err := planeClient.Create(ctx, namespace); err != nil {
			if apierrors.IsAlreadyExists(err) {
				// Another controller/release created it concurrently - that's fine
				continue
			}
			return nil, fmt.Errorf("failed to create namespace %s: %w", namespace.Name, err)
		}
		created.Insert(namespace.Name)
	}

	return created, nil
}

// wellKnownDataPlaneGVKs is the safety-net list for data-plane rendered releases.
// It covers common Kubernetes resource types that the data-plane agent has permission
// to list, so orphaned resources are caught even when status update fails. Secrets,
// ClusterRoles and ClusterRoleBindings are left out: they are listed only when the
// release renders them now or did before, so a release that never used them needs no
// list rights on them.
var wellKnownDataPlaneGVKs = []schema.GroupVersionKind{
	// Core Kubernetes Resources
	{Group: "", Version: "v1", Kind: "Service"},
	{Group: "", Version: "v1", Kind: "ConfigMap"},
	{Group: "", Version: "v1", Kind: "ServiceAccount"},
	{Group: "", Version: "v1", Kind: namespaceKind},
	{Group: "", Version: "v1", Kind: "PersistentVolumeClaim"},

	// Apps
	{Group: appsAPIGroup, Version: "v1", Kind: deploymentKind},
	{Group: appsAPIGroup, Version: "v1", Kind: statefulSetKind},

	// Batch
	{Group: "batch", Version: "v1", Kind: "Job"},
	{Group: "batch", Version: "v1", Kind: "CronJob"},

	// Autoscaling & Policy
	{Group: "autoscaling", Version: "v2", Kind: "HorizontalPodAutoscaler"},
	{Group: "policy", Version: "v1", Kind: "PodDisruptionBudget"},

	// Networking
	{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"},
	{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"},

	// RBAC
	{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "Role"},
	{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "RoleBinding"},

	// Gateway API
	{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "HTTPRoute"},
	{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "Gateway"},
}

// wellKnownObservabilityPlaneGVKs is the safety-net list for observability-plane rendered
// releases. It is intentionally narrow: only the CRDs that the observability-plane agent
// reconciles and has RBAC permission to list. Broad Kubernetes types (Services, Deployments,
// etc.) and control-plane-only CRDs (e.g. ObservabilityAlertsNotificationChannel) are
// excluded because the observability-plane agent's RBAC does not cover them.
var wellKnownObservabilityPlaneGVKs = []schema.GroupVersionKind{
	{Group: "openchoreo.dev", Version: "v1alpha1", Kind: "ObservabilityAlertRule"},
}

// findAllKnownGVKs finds all GroupVersionKinds that we should query for cleanup.
//
// This function is critical for preventing resource leaks during cleanup. It combines resource types
// from three sources to ensure comprehensive coverage:
//
// 1. DESIRED RESOURCES (current spec): Resource types the user wants now
//   - Handles new resource types added to the spec
//   - Ensures we query current resource types for updates
//
// 2. APPLIED RESOURCES (previously applied): Resource types we managed before
//   - Handles resource types that were removed from the spec
//   - Prevents orphaned resources when user removes entire resource types
//
// 3. WELL-KNOWN TYPES: Plane-specific resource types we typically manage
//   - Handles edge cases where resources exist but status update failed
//   - Provides safety net for orphaned resources from failed reconciliations
//   - Scoped per target plane so only types the plane's agent can list are queried
//
// Example scenario:
//   - Previous reconciliation: Applied ConfigMap + Secret
//   - Current reconciliation: User removed ConfigMap, kept Secret
//   - Without status: Would only query Secret, miss orphaned ConfigMap
//   - With status: Queries both Secret + ConfigMap, finds and deletes orphaned ConfigMap
func findAllKnownGVKs(desiredResources []*unstructured.Unstructured, appliedResources []openchoreov1alpha1.RenderedManifestStatus, targetPlane string) []schema.GroupVersionKind {
	gvkSet := make(map[schema.GroupVersionKind]bool)

	// Add GVKs from desired resources (current spec)
	// This ensures we query resource types the user wants now
	for _, obj := range desiredResources {
		gvk := obj.GroupVersionKind()
		gvkSet[gvk] = true
	}

	// Add GVKs from applied resources (previously applied)
	// This ensures we query resource types we managed before, even if removed from spec
	for _, appliedResource := range appliedResources {
		gvk := schema.GroupVersionKind{
			Group:   appliedResource.Group,
			Version: appliedResource.Version,
			Kind:    appliedResource.Kind,
		}
		gvkSet[gvk] = true
	}

	// Add plane-specific well-known GVKs as a safety net for orphaned resources.
	// Using a plane-scoped list ensures we only probe types the plane agent can list,
	// avoiding spurious RBAC errors from querying types the plane doesn't manage.
	wellKnownGVKs := wellKnownDataPlaneGVKs
	if targetPlane == targetPlaneObservabilityPlane {
		wellKnownGVKs = wellKnownObservabilityPlaneGVKs
	}
	for _, gvk := range wellKnownGVKs {
		gvkSet[gvk] = true
	}

	// Convert set to slice after all sources have been merged
	gvks := make([]schema.GroupVersionKind, 0, len(gvkSet))
	for gvk := range gvkSet {
		gvks = append(gvks, gvk)
	}

	return gvks
}

// listLiveResourcesByGVKs lists the objects of the given kinds that carry this release's
// tracking labels. A namespaced kind is listed only in the namespaces the release renders
// into now or did before: the label selector is not an access boundary, and listing every
// namespace would need list rights on every kind cluster-wide, Secrets included. An orphan
// in a namespace the release no longer records is therefore not found, unless its kind is
// one releaseScope lists cluster-wide.
func (r *Reconciler) listLiveResourcesByGVKs(ctx context.Context, planeClient client.Client, release *openchoreov1alpha1.RenderedRelease, gvks []schema.GroupVersionKind) ([]*unstructured.Unstructured, error) {
	selector, err := metav1.LabelSelectorAsSelector(&metav1.LabelSelector{
		MatchLabels: map[string]string{
			labels.LabelKeyManagedBy:          ControllerName,
			labels.LabelKeyRenderedReleaseUID: string(release.UID),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create label selector: %w", err)
	}
	namespaces, clusterWide := releaseScope(release)

	var allLiveResources []*unstructured.Unstructured
	for _, gvk := range gvks {
		listIn := namespaces
		if clusterWide.Has(gvk.GroupKind()) {
			listIn = []string{metav1.NamespaceAll}
		}
		for _, namespace := range listIn {
			list := &unstructured.UnstructuredList{}
			list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
			if err := planeClient.List(ctx, list, &client.ListOptions{
				LabelSelector: selector,
				Namespace:     namespace,
			}); err != nil {
				if apimeta.IsNoMatchError(err) {
					// GVK is not registered in this cluster — silently skip
					break
				}
				// ProxyClient reports a kind the plane does not serve as NotFound, since the plane's
				// API server answers its list with a 404. Neither the gateway nor the agent answers
				// 404 on this path, so there are no objects of this kind, such as after the release
				// deleted the CRD that served it.
				if apierrors.IsNotFound(err) {
					break
				}
				return nil, fmt.Errorf("failed to list resources for %s: %w", gvk.String(), err)
			}

			// Stamp each item with the GVK it was listed under: live resources are paired
			// with desired ones by group and kind as well as name. The unstructured decoder
			// only fills an item's kind from the list when the response names the list's
			// own, so this does not rely on the plane client to do it.
			for i := range list.Items {
				item := &list.Items[i]
				item.SetGroupVersionKind(gvk)
				allLiveResources = append(allLiveResources, item)
			}
		}
	}

	return allLiveResources, nil
}

// releaseScope returns, sorted, the namespaces a release renders into now or did before,
// and the kinds to list cluster-wide instead. Those are Namespace, every kind the release
// renders without a namespace, and every kind only status.appliedKinds records: the
// release no longer shows that kind's scope, and a pass that failed partway may have left
// objects of it in a namespace it never recorded. Secrets and ServiceAccounts stay
// namespaced, because the cluster-gateway refuses those collections cluster-wide.
//
// The spec counts as well as the status, so objects applied by a pass whose status write
// failed are still found. A manifest that does not parse was never applied, so it is
// skipped.
func releaseScope(release *openchoreov1alpha1.RenderedRelease) ([]string, sets.Set[schema.GroupKind]) {
	namespaces := sets.New[string]()
	clusterWide := sets.New(schema.GroupKind{Kind: namespaceKind})
	recorded := sets.New[schema.GroupKind]()
	add := func(gk schema.GroupKind, namespace string) {
		recorded.Insert(gk)
		if namespace == "" {
			clusterWide.Insert(gk)
		} else {
			namespaces.Insert(namespace)
		}
	}
	for _, resource := range release.Spec.Resources {
		if resource.Object == nil {
			continue
		}
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(resource.Object.Raw); err != nil {
			continue
		}
		add(obj.GroupVersionKind().GroupKind(), obj.GetNamespace())
	}
	for _, applied := range release.Status.Resources {
		add(schema.GroupKind{Group: applied.Group, Kind: applied.Kind}, applied.Namespace)
	}
	for _, kind := range release.Status.AppliedKinds {
		gk := schema.GroupKind{Group: kind.Group, Kind: kind.Kind}
		if !recorded.Has(gk) && !namespacedOnlyKinds.Has(gk) {
			clusterWide.Insert(gk)
		}
	}
	return sets.List(namespaces), clusterWide
}

// namespacedOnlyKinds are the kinds the cluster-gateway refuses to list cluster-wide.
var namespacedOnlyKinds = sets.New(schema.GroupKind{Kind: "Secret"}, schema.GroupKind{Kind: "ServiceAccount"})

// getStableRequeueInterval returns the requeue interval for stable resources: the
// release's spec.interval when set, else defaultInterval, else DefaultStableInterval.
// Returns zero duration if spec.interval is set to 0 (no requeue)
func getStableRequeueInterval(release *openchoreov1alpha1.RenderedRelease, defaultInterval time.Duration) time.Duration {
	baseInterval := defaultInterval
	if baseInterval <= 0 {
		baseInterval = DefaultStableInterval
	}
	if release.Spec.Interval != nil {
		baseInterval = release.Spec.Interval.Duration
		// If set to 0, don't requeue
		if baseInterval == 0 {
			return 0
		}
	}

	// Add 20% jitter
	jitterMax := time.Duration(float64(baseInterval) * 0.2)
	return addJitter(baseInterval, jitterMax)
}

// getResurrectableRequeueInterval returns the requeue interval for workloads scaled to zero
// that an autoscaler may resurrect: faster than the stable cadence so a scale-up is noticed
// promptly, but slow enough not to hammer the plane agent when many workloads sit idle.
func getResurrectableRequeueInterval() time.Duration {
	baseInterval := 1 * time.Minute
	jitterMax := time.Duration(float64(baseInterval) * 0.2)
	return addJitter(baseInterval, jitterMax)
}

// getProgressingRequeueInterval returns the requeue interval for transitioning resources:
// the release's spec.progressingInterval when set, else defaultInterval, else
// DefaultProgressingInterval.
// Returns zero duration if progressingInterval is set to 0 (no requeue)
func getProgressingRequeueInterval(release *openchoreov1alpha1.RenderedRelease, defaultInterval time.Duration) time.Duration {
	baseInterval := defaultInterval
	if baseInterval <= 0 {
		baseInterval = DefaultProgressingInterval
	}
	if release.Spec.ProgressingInterval != nil {
		baseInterval = release.Spec.ProgressingInterval.Duration
		// If set to 0, don't requeue
		if baseInterval == 0 {
			return 0
		}
	}

	// Add 20% jitter
	jitterMax := time.Duration(float64(baseInterval) * 0.2)
	return addJitter(baseInterval, jitterMax)
}

// addJitter adds a random jitter to the base duration to prevent thundering herd
// For example, addJitter(10*time.Second, 5*time.Second) returns 10-15 seconds
func addJitter(base time.Duration, maxJitter time.Duration) time.Duration {
	if maxJitter <= 0 {
		return base
	}
	jitter := time.Duration(rand.Intn(int(maxJitter))) //nolint:gosec // Non-cryptographic randomness is acceptable for jitter
	return base + jitter
}

// SetupWithManager sets up the controller with the Manager.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&openchoreov1alpha1.RenderedRelease{}, builder.WithPredicates(ignoreStatusOnlyUpdates())).
		Named("renderedrelease").
		Complete(r)
}

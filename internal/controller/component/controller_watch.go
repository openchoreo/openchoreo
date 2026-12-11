// Copyright 2025 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/controller"
)

const (
	// componentTypeIndex is the field index name for componentType reference
	componentTypeIndex = "spec.componentType"
	// traitsIndex is the field index name for traits used
	traitsIndex = "spec.traits"
	// workflowIndex is the field index name for workflow reference
	workflowIndex = "spec.workflow.name"
	// workloadOwnerIndex is the field index name for workload owner references
	workloadOwnerIndex = "spec.owner"
)

// setupComponentTypeRefIndex sets up the field index for componentType references.
// Index key format: "{kind}:{name}" (e.g., "ComponentType:deployment/web-app")
func (r *Reconciler) setupComponentTypeRefIndex(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.Component{},
		componentTypeIndex, indexComponentTypeRef)
}

// setupTraitsRefIndex sets up the field index for trait references.
// Index key format: "{kind}:{name}" (e.g., "Trait:autoscaler", "ClusterTrait:rate-limiter")
func (r *Reconciler) setupTraitsRefIndex(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.Component{},
		traitsIndex, indexComponentTraits)
}

// setupEmbeddedTraitsIndexes sets up the field indexes for traits embedded in ComponentTypes and
// ClusterComponentTypes, so a Trait or ClusterTrait change can reach Components that use it only
// through their type. Index key format: "{kind}:{name}", as for setupTraitsRefIndex.
func (r *Reconciler) setupEmbeddedTraitsIndexes(ctx context.Context, mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.ComponentType{},
		traitsIndex, indexComponentTypeTraits); err != nil {
		return err
	}
	return mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.ClusterComponentType{},
		traitsIndex, indexClusterComponentTypeTraits)
}

func indexComponentTypeRef(obj client.Object) []string {
	comp := obj.(*openchoreov1alpha1.Component)
	return []string{string(comp.Spec.ComponentType.Kind) + ":" + comp.Spec.ComponentType.Name}
}

func traitKey(kind openchoreov1alpha1.TraitRefKind, name string) string {
	if kind == "" {
		kind = openchoreov1alpha1.TraitRefKindTrait
	}
	return string(kind) + ":" + name
}

func indexComponentTraits(obj client.Object) []string {
	comp := obj.(*openchoreov1alpha1.Component)
	keys := make([]string, 0, len(comp.Spec.Traits))
	for _, trait := range comp.Spec.Traits {
		keys = append(keys, traitKey(trait.Kind, trait.Name))
	}
	return keys
}

func indexComponentTypeTraits(obj client.Object) []string {
	ct := obj.(*openchoreov1alpha1.ComponentType)
	keys := make([]string, 0, len(ct.Spec.Traits))
	for _, trait := range ct.Spec.Traits {
		keys = append(keys, traitKey(trait.Kind, trait.Name))
	}
	return keys
}

func indexClusterComponentTypeTraits(obj client.Object) []string {
	cct := obj.(*openchoreov1alpha1.ClusterComponentType)
	keys := make([]string, 0, len(cct.Spec.Traits))
	for _, trait := range cct.Spec.Traits {
		// ClusterComponentTypes can embed only ClusterTraits.
		keys = append(keys, traitKey(openchoreov1alpha1.TraitRefKindClusterTrait, trait.Name))
	}
	return keys
}

// setupWorkflowRefIndex sets up the field index for workflow references.
// Index key format: "{kind}:{name}" (e.g., "Workflow:docker", "ClusterWorkflow:docker")
func (r *Reconciler) setupWorkflowRefIndex(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.Component{},
		workflowIndex, func(obj client.Object) []string {
			comp := obj.(*openchoreov1alpha1.Component)
			if comp.Spec.Workflow == nil || comp.Spec.Workflow.Name == "" {
				return []string{}
			}
			kind := comp.Spec.Workflow.Kind
			return []string{string(kind) + ":" + comp.Spec.Workflow.Name}
		})
}

// setupWorkloadOwnerIndex sets up the field index for workload owner references
func (r *Reconciler) setupWorkloadOwnerIndex(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.Workload{},
		workloadOwnerIndex, func(obj client.Object) []string {
			workload := obj.(*openchoreov1alpha1.Workload)
			// Create a composite key: projectName/componentName
			ownerKey := fmt.Sprintf("%s/%s",
				workload.Spec.Owner.ProjectName,
				workload.Spec.Owner.ComponentName)
			return []string{ownerKey}
		})
}

// setupComponentReleaseOwnerIndex registers an index for ComponentRelease by owner component name.
// This enables efficient lookup of ComponentReleases owned by a specific Component.
func (r *Reconciler) setupComponentReleaseOwnerIndex(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(ctx, &openchoreov1alpha1.ComponentRelease{},
		"spec.owner.componentName", func(obj client.Object) []string {
			release := obj.(*openchoreov1alpha1.ComponentRelease)
			if release.Spec.Owner.ComponentName == "" {
				return nil
			}
			return []string{release.Spec.Owner.ComponentName}
		})
}

// listComponentsForComponentType returns reconcile requests for all Components using this ComponentType
func (r *Reconciler) listComponentsForComponentType(ctx context.Context, obj client.Object) []reconcile.Request {
	ct := obj.(*openchoreov1alpha1.ComponentType)

	// Find all components using this ComponentType
	// Index key format: "ComponentType:{workloadType}/{ctName}"
	indexKey := string(openchoreov1alpha1.ComponentTypeRefKindComponentType) + ":" + fmt.Sprintf("%s/%s", ct.Spec.WorkloadType, ct.Name)

	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.InNamespace(ct.Namespace),
		client.MatchingFields{componentTypeIndex: indexKey}); err != nil {
		logger := ctrl.LoggerFrom(ctx)
		logger.Error(err, "Failed to list components for ComponentType", "componentType", ct.Name)
		return nil
	}

	requests := make([]reconcile.Request, len(components.Items))
	for i, comp := range components.Items {
		requests[i] = reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      comp.Name,
				Namespace: comp.Namespace,
			},
		}
	}
	return requests
}

// listComponentsForClusterComponentType returns reconcile requests for all Components using this ClusterComponentType
func (r *Reconciler) listComponentsForClusterComponentType(ctx context.Context, obj client.Object) []reconcile.Request {
	cct := obj.(*openchoreov1alpha1.ClusterComponentType)

	// Find all components using this ClusterComponentType
	// Index key format: "ClusterComponentType:{workloadType}/{cctName}"
	indexKey := string(openchoreov1alpha1.ComponentTypeRefKindClusterComponentType) + ":" + fmt.Sprintf("%s/%s", cct.Spec.WorkloadType, cct.Name)

	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.MatchingFields{componentTypeIndex: indexKey}); err != nil {
		logger := ctrl.LoggerFrom(ctx)
		logger.Error(err, "Failed to list components for ClusterComponentType", "clusterComponentType", cct.Name)
		return nil
	}

	requests := make([]reconcile.Request, len(components.Items))
	for i, comp := range components.Items {
		requests[i] = reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      comp.Name,
				Namespace: comp.Namespace,
			},
		}
	}
	return requests
}

// listComponentsUsingTrait returns reconcile requests for all Components using this Trait, either
// directly or as a trait embedded in their ComponentType. A Trait resolves only within its own
// namespace, so only Components and ComponentTypes in that namespace are considered.
func (r *Reconciler) listComponentsUsingTrait(ctx context.Context, obj client.Object) []reconcile.Request {
	trait := obj.(*openchoreov1alpha1.Trait)
	logger := ctrl.LoggerFrom(ctx)
	indexKey := traitKey(openchoreov1alpha1.TraitRefKindTrait, trait.Name)

	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.InNamespace(trait.Namespace),
		client.MatchingFields{traitsIndex: indexKey}); err != nil {
		logger.Error(err, "Failed to list components for Trait", "trait", trait.Name, "namespace", trait.Namespace)
		return nil
	}
	requests := componentRequests(components.Items)

	var componentTypes openchoreov1alpha1.ComponentTypeList
	if err := r.List(ctx, &componentTypes,
		client.InNamespace(trait.Namespace),
		client.MatchingFields{traitsIndex: indexKey}); err != nil {
		logger.Error(err, "Failed to list component types embedding Trait", "trait", trait.Name, "namespace", trait.Namespace)
		return dedupeRequests(requests)
	}
	for i := range componentTypes.Items {
		requests = append(requests, r.listComponentsForComponentType(ctx, &componentTypes.Items[i])...)
	}
	return dedupeRequests(requests)
}

// listComponentsUsingClusterTrait returns reconcile requests for all Components using this
// ClusterTrait, either directly or as a trait embedded in their ComponentType or ClusterComponentType.
// ClusterTraits are cluster-scoped, so users in every namespace are considered.
func (r *Reconciler) listComponentsUsingClusterTrait(ctx context.Context, obj client.Object) []reconcile.Request {
	clusterTrait := obj.(*openchoreov1alpha1.ClusterTrait)
	logger := ctrl.LoggerFrom(ctx)
	indexKey := traitKey(openchoreov1alpha1.TraitRefKindClusterTrait, clusterTrait.Name)

	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.MatchingFields{traitsIndex: indexKey}); err != nil {
		logger.Error(err, "Failed to list components for ClusterTrait", "clusterTrait", clusterTrait.Name)
		return nil
	}
	requests := componentRequests(components.Items)

	var componentTypes openchoreov1alpha1.ComponentTypeList
	if err := r.List(ctx, &componentTypes,
		client.MatchingFields{traitsIndex: indexKey}); err != nil {
		logger.Error(err, "Failed to list component types embedding ClusterTrait", "clusterTrait", clusterTrait.Name)
	} else {
		for i := range componentTypes.Items {
			requests = append(requests, r.listComponentsForComponentType(ctx, &componentTypes.Items[i])...)
		}
	}

	var clusterComponentTypes openchoreov1alpha1.ClusterComponentTypeList
	if err := r.List(ctx, &clusterComponentTypes,
		client.MatchingFields{traitsIndex: indexKey}); err != nil {
		logger.Error(err, "Failed to list cluster component types embedding ClusterTrait", "clusterTrait", clusterTrait.Name)
	} else {
		for i := range clusterComponentTypes.Items {
			requests = append(requests, r.listComponentsForClusterComponentType(ctx, &clusterComponentTypes.Items[i])...)
		}
	}
	return dedupeRequests(requests)
}

func componentRequests(components []openchoreov1alpha1.Component) []reconcile.Request {
	requests := make([]reconcile.Request, len(components))
	for i, comp := range components {
		requests[i] = reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      comp.Name,
				Namespace: comp.Namespace,
			},
		}
	}
	return requests
}

// dedupeRequests drops repeated requests, keeping the first occurrence of each.
func dedupeRequests(requests []reconcile.Request) []reconcile.Request {
	seen := make(map[types.NamespacedName]struct{}, len(requests))
	out := requests[:0]
	for _, req := range requests {
		if _, ok := seen[req.NamespacedName]; ok {
			continue
		}
		seen[req.NamespacedName] = struct{}{}
		out = append(out, req)
	}
	return out
}

// listComponentsForWorkflow returns reconcile requests for all Components using this Workflow.
func (r *Reconciler) listComponentsForWorkflow(ctx context.Context, obj client.Object) []reconcile.Request {
	workflow := obj.(*openchoreov1alpha1.Workflow)

	indexKey := string(openchoreov1alpha1.WorkflowRefKindWorkflow) + ":" + workflow.Name
	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.InNamespace(workflow.Namespace),
		client.MatchingFields{workflowIndex: indexKey}); err != nil {
		logger := ctrl.LoggerFrom(ctx)
		logger.Error(err, "Failed to list components for Workflow", "workflow", workflow.Name)
		return nil
	}

	requests := make([]reconcile.Request, len(components.Items))
	for i, comp := range components.Items {
		requests[i] = reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      comp.Name,
				Namespace: comp.Namespace,
			},
		}
	}
	return requests
}

// listComponentsForClusterWorkflow returns reconcile requests for all Components using this ClusterWorkflow.
func (r *Reconciler) listComponentsForClusterWorkflow(ctx context.Context, obj client.Object) []reconcile.Request {
	clusterWorkflow := obj.(*openchoreov1alpha1.ClusterWorkflow)

	indexKey := string(openchoreov1alpha1.WorkflowRefKindClusterWorkflow) + ":" + clusterWorkflow.Name
	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.MatchingFields{workflowIndex: indexKey}); err != nil {
		logger := ctrl.LoggerFrom(ctx)
		logger.Error(err, "Failed to list components for ClusterWorkflow", "clusterWorkflow", clusterWorkflow.Name)
		return nil
	}

	requests := make([]reconcile.Request, len(components.Items))
	for i, comp := range components.Items {
		requests[i] = reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      comp.Name,
				Namespace: comp.Namespace,
			},
		}
	}
	return requests
}

// listComponentsForWorkload returns reconcile requests for the Component owning this Workload
func (r *Reconciler) listComponentsForWorkload(ctx context.Context, obj client.Object) []reconcile.Request {
	workload := obj.(*openchoreov1alpha1.Workload)

	// Use the owner reference from workload spec to find the owning component
	return []reconcile.Request{{
		NamespacedName: types.NamespacedName{
			Name:      workload.Spec.Owner.ComponentName,
			Namespace: workload.Namespace,
		},
	}}
}

// findComponentsForComponentRelease maps a ComponentRelease to its owner Component
func (r *Reconciler) findComponentsForComponentRelease(ctx context.Context, obj client.Object) []ctrl.Request {
	release := obj.(*openchoreov1alpha1.ComponentRelease)
	if release.Spec.Owner.ComponentName == "" {
		return nil
	}
	return []ctrl.Request{{
		NamespacedName: types.NamespacedName{
			Name:      release.Spec.Owner.ComponentName,
			Namespace: release.Namespace,
		},
	}}
}

// findComponentsForReleaseBinding maps a ReleaseBinding to its owner Component
func (r *Reconciler) findComponentsForReleaseBinding(ctx context.Context, obj client.Object) []ctrl.Request {
	binding := obj.(*openchoreov1alpha1.ReleaseBinding)
	if binding.Spec.Owner.ComponentName == "" {
		return nil
	}
	return []ctrl.Request{{
		NamespacedName: types.NamespacedName{
			Name:      binding.Spec.Owner.ComponentName,
			Namespace: binding.Namespace,
		},
	}}
}

// listComponentsForProject returns reconcile requests for all Components owned by this Project.
// This ensures Components are re-reconciled when their owning Project changes, particularly when
// the deploymentPipelineRef is added or modified.
func (r *Reconciler) listComponentsForProject(ctx context.Context, obj client.Object) []reconcile.Request {
	project := obj.(*openchoreov1alpha1.Project)
	logger := ctrl.LoggerFrom(ctx)

	var components openchoreov1alpha1.ComponentList
	if err := r.List(ctx, &components,
		client.InNamespace(project.Namespace),
		client.MatchingFields{controller.IndexKeyComponentOwnerProjectName: project.Name}); err != nil {
		logger.Error(err, "Failed to list components for Project", "project", project.Name)
		return nil
	}

	requests := make([]reconcile.Request, len(components.Items))
	for i, comp := range components.Items {
		requests[i] = reconcile.Request{
			NamespacedName: types.NamespacedName{
				Name:      comp.Name,
				Namespace: comp.Namespace,
			},
		}
	}
	return requests
}

// listComponentsForDeploymentPipeline returns reconcile requests for Components that belong to Projects
// using the changed DeploymentPipeline. Components depend on the DeploymentPipeline's promotion paths
// to determine the root environment for ReleaseBindings, so they need to be re-reconciled when the
// pipeline changes.
func (r *Reconciler) listComponentsForDeploymentPipeline(ctx context.Context, obj client.Object) []reconcile.Request {
	pipeline := obj.(*openchoreov1alpha1.DeploymentPipeline)
	logger := ctrl.LoggerFrom(ctx)

	// Find Projects that reference this DeploymentPipeline
	var projects openchoreov1alpha1.ProjectList
	if err := r.List(ctx, &projects,
		client.InNamespace(pipeline.Namespace),
		client.MatchingFields{controller.IndexKeyProjectDeploymentPipelineRef: pipeline.Name}); err != nil {
		logger.Error(err, "Failed to list projects for DeploymentPipeline", "deploymentPipeline", pipeline.Name)
		return nil
	}

	if len(projects.Items) == 0 {
		return nil
	}

	// For each Project, find its Components
	var requests []reconcile.Request
	for _, project := range projects.Items {
		var components openchoreov1alpha1.ComponentList
		if err := r.List(ctx, &components,
			client.InNamespace(pipeline.Namespace),
			client.MatchingFields{controller.IndexKeyComponentOwnerProjectName: project.Name}); err != nil {
			logger.Error(err, "Failed to list components for Project",
				"project", project.Name, "deploymentPipeline", pipeline.Name)
			continue
		}

		for _, comp := range components.Items {
			requests = append(requests, reconcile.Request{
				NamespacedName: types.NamespacedName{
					Name:      comp.Name,
					Namespace: comp.Namespace,
				},
			})
		}
	}
	return requests
}

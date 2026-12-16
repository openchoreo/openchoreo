// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterresourcetype

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

// Reconciler reconciles a ClusterResourceType object
type Reconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=openriti.dev,resources=clusterresourcetypes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterresourcetypes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterresourcetypes/finalizers,verbs=update

// Reconcile is part of the main kubernetes reconciliation loop
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// No-op controller - ClusterResourceTypes are managed externally
	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *Reconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&openritiv1alpha1.ClusterResourceType{}).
		Named("clusterresourcetype").
		Complete(r)
}

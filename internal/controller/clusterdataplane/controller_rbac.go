// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterdataplane

// RBAC annotations for the clusterdataplane controller are defined in this file.

// +kubebuilder:rbac:groups=openriti.dev,resources=clusterdataplanes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterdataplanes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=openriti.dev,resources=clusterdataplanes/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch

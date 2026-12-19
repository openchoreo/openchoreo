// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package releasebinding

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

func observePRB(mode openritiv1alpha1.BindingMode, namespace string) *openritiv1alpha1.ProjectReleaseBinding {
	return &openritiv1alpha1.ProjectReleaseBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "payments-prod", Namespace: "acme"},
		Spec: openritiv1alpha1.ProjectReleaseBindingSpec{
			Owner:       openritiv1alpha1.ProjectReleaseBindingOwner{ProjectName: "payments"},
			Environment: "prod",
			Mode:        mode,
		},
		Status: openritiv1alpha1.ProjectReleaseBindingStatus{Namespace: namespace},
	}
}

func TestFindReleaseBindingsForProjectReleaseBinding(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, openritiv1alpha1.AddToScheme(scheme))

	binding := func(name, project, env string, mode openritiv1alpha1.BindingMode) client.Object {
		return &openritiv1alpha1.ReleaseBinding{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "acme"},
			Spec: openritiv1alpha1.ReleaseBindingSpec{
				Owner:       openritiv1alpha1.ReleaseBindingOwner{ProjectName: project, ComponentName: name},
				Environment: env,
				Mode:        mode,
			},
		}
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		binding("api-prod", "payments", "prod", openritiv1alpha1.BindingModeObserve),
		binding("worker-prod", "payments", "prod", openritiv1alpha1.BindingModeManage),
		binding("api-dev", "payments", "dev", openritiv1alpha1.BindingModeObserve),
		binding("orders-prod", "orders", "prod", openritiv1alpha1.BindingModeObserve),
	).Build()
	r := &Reconciler{Client: c}

	got := r.findReleaseBindingsForProjectReleaseBinding(context.Background(), observePRB(openritiv1alpha1.BindingModeObserve, "payments"))

	names := make([]string, 0, len(got))
	for _, req := range got {
		names = append(names, req.Name)
	}
	assert.ElementsMatch(t, []string{"api-prod", "worker-prod"}, names)
}

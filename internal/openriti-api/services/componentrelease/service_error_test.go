// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package componentrelease

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/openriti-api/services"
	"github.com/openriti-platform/openriti/internal/openriti-api/services/testutil"
)

func TestCreateComponentReleaseInfraErrorNot422(t *testing.T) {
	ctx := context.Background()
	objs, spec := validLiveState(t, "")
	boom := errors.New("etcd unavailable")

	c := fake.NewClientBuilder().WithScheme(testutil.NewScheme()).
		WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*openritiv1alpha1.Component); ok {
					return boom
				}
				return cl.Get(ctx, key, obj, opts...)
			},
		}).Build()

	svc := NewService(c, testutil.TestLogger())
	_, err := svc.CreateComponentRelease(ctx, testNamespace,
		&openritiv1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "cr"}, Spec: *spec})
	require.Error(t, err)
	var vErr *services.ValidationError
	require.False(t, errors.As(err, &vErr), "infra error must not be surfaced as a 4xx ValidationError")
}

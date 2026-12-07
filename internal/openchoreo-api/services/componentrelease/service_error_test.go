// Copyright 2026 The OpenChoreo Authors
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

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services"
	"github.com/openchoreo/openchoreo/internal/openchoreo-api/services/testutil"
)

// TestCreateComponentReleaseInfraErrorNot422 asserts that a transient failure while building the
// expected release from live state surfaces as a server error (500), not a client ValidationError
// (422): only a not-found reference is a client error, an infrastructure failure is not.
func TestCreateComponentReleaseInfraErrorNot422(t *testing.T) {
	ctx := context.Background()
	objs, spec := validLiveState(t, "")
	boom := errors.New("etcd unavailable")

	c := fake.NewClientBuilder().WithScheme(testutil.NewScheme()).
		WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*openchoreov1alpha1.Component); ok {
					return boom
				}
				return cl.Get(ctx, key, obj, opts...)
			},
		}).Build()

	svc := NewService(c, testutil.TestLogger())
	_, err := svc.CreateComponentRelease(ctx, testNamespace,
		&openchoreov1alpha1.ComponentRelease{ObjectMeta: metav1.ObjectMeta{Name: "cr"}, Spec: *spec})
	require.Error(t, err)
	var vErr *services.ValidationError
	require.False(t, errors.As(err, &vErr), "infra error must not be surfaced as a 4xx ValidationError")
}

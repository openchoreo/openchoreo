// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package endpoint

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

var _ = Describe("EndpointRelease immutability", func() {
	It("refuses reordering the backends of a release", func() {
		ctx := context.Background()
		release := &openritiv1alpha1.EndpointRelease{
			ObjectMeta: metav1.ObjectMeta{Name: "reorder", Namespace: "default"},
			Spec: openritiv1alpha1.EndpointReleaseSpec{
				Owner: openritiv1alpha1.EndpointReleaseOwner{ProjectName: "p", EndpointName: "reorder"},
				EndpointType: openritiv1alpha1.EndpointReleaseEndpointType{
					Kind: openritiv1alpha1.EndpointTypeRefKindClusterEndpointType,
					Name: "t",
					Spec: openritiv1alpha1.EndpointTypeSpec{
						Resources: []openritiv1alpha1.ResourceTemplate{{
							ID:       "route",
							Template: &runtime.RawExtension{Raw: []byte(routeTemplate)},
						}},
					},
				},
				Visibility: []openritiv1alpha1.EndpointVisibility{openritiv1alpha1.EndpointVisibilityExternal},
				BackendRefs: []openritiv1alpha1.EndpointBackendRef{
					componentBackend("stable", "greeter", "http", 1),
					componentBackend("canary", "greeter-v2", "http", 1),
				},
			},
		}
		Expect(k8sClient.Create(ctx, release)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, release) })

		refs := release.Spec.BackendRefs
		release.Spec.BackendRefs = []openritiv1alpha1.EndpointBackendRef{refs[1], refs[0]}
		err := k8sClient.Update(ctx, release)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		Expect(err.Error()).To(ContainSubstring("including the order of backendRefs"))
	})
})

// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterendpointtype

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
)

var _ = Describe("ClusterEndpointType Controller", func() {
	Context("When reconciling a ClusterEndpointType resource", func() {
		const crtName = "test-clusterendpointtype"

		crtNamespacedName := types.NamespacedName{
			Name: crtName,
			// ClusterEndpointType is cluster-scoped, so no namespace
		}

		It("should successfully reconcile the resource", func() {
			By("Creating the ClusterEndpointType resource")
			crt := &openritiv1alpha1.ClusterEndpointType{}
			err := k8sClient.Get(ctx, crtNamespacedName, crt)
			if err != nil && !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
			}
			if errors.IsNotFound(err) {
				crt = &openritiv1alpha1.ClusterEndpointType{
					ObjectMeta: metav1.ObjectMeta{
						Name: crtName,
					},
					Spec: openritiv1alpha1.ClusterEndpointTypeSpec{
						Resources: []openritiv1alpha1.ResourceTemplate{
							{
								ID: "route",
								Template: &runtime.RawExtension{
									Raw: []byte(`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute","metadata":{"name":"test"}}`),
								},
							},
						},
					},
				}
				Expect(k8sClient.Create(ctx, crt)).To(Succeed())
			}

			By("Reconciling the ClusterEndpointType resource")
			crtReconciler := &Reconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}
			_, err = crtReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: crtNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("Checking the ClusterEndpointType resource exists")
			Eventually(func() error {
				return k8sClient.Get(ctx, crtNamespacedName, crt)
			}, time.Second*10, time.Millisecond*500).Should(Succeed())

			By("Cleaning up the ClusterEndpointType resource")
			Expect(k8sClient.Delete(ctx, crt)).To(Succeed())
		})
	})
})

// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusterobservabilityplane_test

import (
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	gw "github.com/openriti-platform/openriti/internal/clients/gateway"
	"github.com/openriti-platform/openriti/internal/controller/clusterobservabilityplane"
	"github.com/openriti-platform/openriti/internal/controller/testutils/testgateway"
)

var _ = Describe("ClusterObservabilityPlane Controller — spec change after create (shouldIgnoreReconcile=true)", func() {
	const copName = "cop-gw-spec-change"
	nn := types.NamespacedName{Name: copName}

	BeforeEach(func() {
		cop := newClusterObservabilityPlaneWithFinalizer(copName)
		Expect(k8sClient.Create(ctx, cop)).To(Succeed())
		Expect(k8sClient.Get(ctx, nn, cop)).To(Succeed())
		cop.Status.Conditions = []metav1.Condition{clusterobservabilityplane.NewClusterObservabilityPlaneCreatedCondition(cop.Generation)}
		cop.Status.ObservedGeneration = cop.Generation
		Expect(k8sClient.Status().Update(ctx, cop)).To(Succeed())

		Expect(k8sClient.Get(ctx, nn, cop)).To(Succeed())
		cop.Spec.FinOpsAgentURL = "http://finops-agent.example.com"
		Expect(k8sClient.Update(ctx, cop)).To(Succeed())
		Expect(k8sClient.Get(ctx, nn, cop)).To(Succeed())
		Expect(cop.Generation).To(BeNumerically(">", cop.Status.ObservedGeneration))
	})
	AfterEach(func() { forceDeleteCOP(ctx, copName) })

	It("re-notifies gateway and advances ObservedGeneration", func() {
		gwClient, calls, shutdown := testgateway.StartFakeGateway(http.StatusOK, &gw.PlaneConnectionStatus{Connected: false})
		defer shutdown()

		r := &clusterobservabilityplane.Reconciler{
			Client:        k8sClient,
			Scheme:        k8sClient.Scheme(),
			Recorder:      record.NewFakeRecorder(100),
			GatewayClient: gwClient,
		}
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
		Expect(err).NotTo(HaveOccurred())
		Expect(*calls).To(Equal(1))

		fresh := &openritiv1alpha1.ClusterObservabilityPlane{}
		Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
		Expect(fresh.Status.ObservedGeneration).To(Equal(fresh.Generation))
	})
})

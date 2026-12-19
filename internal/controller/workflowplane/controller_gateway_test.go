// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package workflowplane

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
	"github.com/openriti-platform/openriti/internal/controller"
	"github.com/openriti-platform/openriti/internal/controller/testutils/testgateway"
)

func reconcilerWithGateway(gwClient *gw.Client) *Reconciler {
	return &Reconciler{
		Client:        k8sClient,
		Scheme:        k8sClient.Scheme(),
		Recorder:      record.NewFakeRecorder(100),
		GatewayClient: gwClient,
	}
}

var _ = Describe("WorkflowPlane Controller — gateway paths", func() {

	Describe("Create reconcile path", func() {
		const wpName = "wp-gw-create"
		nn := types.NamespacedName{Name: wpName, Namespace: "default"}

		BeforeEach(func() {
			Expect(k8sClient.Create(ctx, newWorkflowPlaneWithFinalizer(wpName))).To(Succeed())
		})
		AfterEach(func() { forceDeleteWP(ctx, nn) })

		It("notifies gateway once and skips immediate status poll to avoid HA flapping", func() {
			gwClient, calls, shutdown := testgateway.StartFakeGateway(http.StatusOK, &gw.PlaneConnectionStatus{
				Connected: true, ConnectedAgents: 2,
			})
			defer shutdown()

			result, err := reconcilerWithGateway(gwClient).Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeNumerically(">=", controller.StatusUpdateInterval))
			Expect(result.RequeueAfter).To(BeNumerically("<", controller.StatusUpdateInterval+controller.StatusUpdateJitter))
			Expect(*calls).To(Equal(1))

			// After gateway notification, status poll is intentionally skipped to avoid
			// catching agents mid-reconnect (HA flapping). AgentConnection will be
			// populated on the next periodic requeue.
			fresh := &openritiv1alpha1.WorkflowPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			Expect(fresh.Status.AgentConnection).To(BeNil())
		})

		It("returns error on transient gateway failure (5xx)", func() {
			gwClient, _, shutdown := testgateway.StartFakeGateway(http.StatusServiceUnavailable, nil)
			defer shutdown()

			_, err := reconcilerWithGateway(gwClient).Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).To(HaveOccurred())
		})

		It("swallows permanent gateway failure (4xx) and returns RequeueAfter", func() {
			gwClient, _, shutdown := testgateway.StartFakeGateway(http.StatusBadRequest, nil)
			defer shutdown()

			result, err := reconcilerWithGateway(gwClient).Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeNumerically(">=", controller.StatusUpdateInterval))
			Expect(result.RequeueAfter).To(BeNumerically("<", controller.StatusUpdateInterval+controller.StatusUpdateJitter))
		})
	})

	Describe("Spec-change re-notification (shouldIgnoreReconcile=true)", func() {
		const wpName = "wp-gw-spec-change"
		nn := types.NamespacedName{Name: wpName, Namespace: "default"}

		BeforeEach(func() {
			wp := newWorkflowPlaneWithFinalizer(wpName)
			Expect(k8sClient.Create(ctx, wp)).To(Succeed())
			Expect(k8sClient.Get(ctx, nn, wp)).To(Succeed())
			wp.Status.Conditions = []metav1.Condition{NewWorkflowPlaneCreatedCondition(wp.Generation)}
			wp.Status.ObservedGeneration = wp.Generation
			Expect(k8sClient.Status().Update(ctx, wp)).To(Succeed())
		})
		AfterEach(func() { forceDeleteWP(ctx, nn) })

		It("re-notifies gateway when generation has advanced beyond ObservedGeneration", func() {
			wp := &openritiv1alpha1.WorkflowPlane{}
			Expect(k8sClient.Get(ctx, nn, wp)).To(Succeed())
			wp.Spec.ClusterAgent.ClientCA.Value = "updated-ca-cert"
			Expect(k8sClient.Update(ctx, wp)).To(Succeed())
			Expect(k8sClient.Get(ctx, nn, wp)).To(Succeed())
			Expect(wp.Generation).To(BeNumerically(">", wp.Status.ObservedGeneration))

			gwClient, calls, shutdown := testgateway.StartFakeGateway(http.StatusOK, &gw.PlaneConnectionStatus{Connected: false})
			defer shutdown()

			_, err := reconcilerWithGateway(gwClient).Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(*calls).To(Equal(1))
		})
	})

	Describe("Finalization path", func() {
		const wpName = "wp-gw-finalize"
		nn := types.NamespacedName{Name: wpName, Namespace: "default"}

		BeforeEach(func() {
			Expect(k8sClient.Create(ctx, newWorkflowPlaneWithFinalizer(wpName))).To(Succeed())
		})
		AfterEach(func() { forceDeleteWP(ctx, nn) })

		It("notifies gateway on deletion", func() {
			wp := &openritiv1alpha1.WorkflowPlane{}
			Expect(k8sClient.Get(ctx, nn, wp)).To(Succeed())
			Expect(k8sClient.Delete(ctx, wp)).To(Succeed())

			gwClient, calls, shutdown := testgateway.StartFakeGateway(http.StatusOK, nil)
			defer shutdown()

			_, err := reconcilerWithGateway(gwClient).Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(*calls).To(Equal(1))
		})
	})
})

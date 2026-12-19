// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package observabilityplane

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	openritiv1alpha1 "github.com/openriti-platform/openriti/api/v1alpha1"
	"github.com/openriti-platform/openriti/internal/controller"
)

// testReconciler returns a Reconciler configured for tests (no gateway or client manager).
func testReconciler() *Reconciler {
	return &Reconciler{
		Client:   k8sClient,
		Scheme:   k8sClient.Scheme(),
		Recorder: record.NewFakeRecorder(100),
	}
}

// newObservabilityPlane creates an ObservabilityPlane object with the required spec fields.
func newObservabilityPlane(name, namespace string) *openritiv1alpha1.ObservabilityPlane {
	return &openritiv1alpha1.ObservabilityPlane{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: openritiv1alpha1.ObservabilityPlaneSpec{
			ClusterAgent: openritiv1alpha1.ClusterAgentConfig{
				ClientCA: openritiv1alpha1.ValueFrom{
					Value: "test-ca-cert",
				},
			},
			ObserverURL: "https://observer.example.com",
		},
	}
}

// newObservabilityPlaneWithFinalizer creates an ObservabilityPlane with the cleanup finalizer pre-set.
func newObservabilityPlaneWithFinalizer(name string) *openritiv1alpha1.ObservabilityPlane {
	op := newObservabilityPlane(name, "default")
	op.Finalizers = []string{ObservabilityPlaneCleanupFinalizer}
	return op
}

// forceDeleteOP strips the cleanup finalizer from an ObservabilityPlane and deletes it,
// ensuring cleanup even if a test fails mid-way.
func forceDeleteOP(ctx context.Context, nn types.NamespacedName) {
	op := &openritiv1alpha1.ObservabilityPlane{}
	if err := k8sClient.Get(ctx, nn, op); err != nil {
		return
	}
	if controllerutil.ContainsFinalizer(op, ObservabilityPlaneCleanupFinalizer) {
		controllerutil.RemoveFinalizer(op, ObservabilityPlaneCleanupFinalizer)
		_ = k8sClient.Update(ctx, op)
	}
	_ = k8sClient.Delete(ctx, op)
}

var _ = Describe("ObservabilityPlane Controller", func() {

	Context("When reconciling a non-existent ObservabilityPlane", func() {
		It("should return no error and no requeue", func() {
			r := testReconciler()
			result, err := r.Reconcile(ctx, reconcile.Request{
				NamespacedName: types.NamespacedName{Name: "does-not-exist", Namespace: "default"},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Requeue).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())
		})
	})

	Context("When reconciling a newly created ObservabilityPlane (first reconcile)", func() {
		const opName = "op-first-reconcile"
		nn := types.NamespacedName{Name: opName, Namespace: "default"}

		BeforeEach(func() {
			op := newObservabilityPlane(opName, "default")
			Expect(k8sClient.Create(ctx, op)).To(Succeed())
		})

		AfterEach(func() {
			forceDeleteOP(ctx, nn)
		})

		It("should add finalizer and return empty result", func() {
			r := testReconciler()
			result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			// First reconcile returns early after adding finalizer
			Expect(result.Requeue).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			fresh := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			Expect(controllerutil.ContainsFinalizer(fresh, ObservabilityPlaneCleanupFinalizer)).To(BeTrue())
		})
	})

	Context("When reconciling an ObservabilityPlane with finalizer already set (second reconcile)", func() {
		const opName = "op-second-reconcile"
		nn := types.NamespacedName{Name: opName, Namespace: "default"}

		BeforeEach(func() {
			op := newObservabilityPlaneWithFinalizer(opName)
			Expect(k8sClient.Create(ctx, op)).To(Succeed())
		})

		AfterEach(func() {
			forceDeleteOP(ctx, nn)
		})

		It("should set Created condition and return RequeueAfter", func() {
			r := testReconciler()
			result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeNumerically(">=", controller.StatusUpdateInterval))
			Expect(result.RequeueAfter).To(BeNumerically("<", controller.StatusUpdateInterval+controller.StatusUpdateJitter))

			fresh := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			cond := apimeta.FindStatusCondition(fresh.Status.Conditions, string(controller.TypeCreated))
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
			Expect(cond.Reason).To(Equal("ObservabilityPlaneCreated"))
		})

		It("should update ObservedGeneration to match the current generation", func() {
			r := testReconciler()
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())

			fresh := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			Expect(fresh.Status.ObservedGeneration).To(Equal(fresh.Generation))
		})
	})

	Context("When reconciling an ObservabilityPlane that already has the Created condition (shouldIgnoreReconcile=true)", func() {
		const opName = "op-already-created"
		nn := types.NamespacedName{Name: opName, Namespace: "default"}

		BeforeEach(func() {
			op := newObservabilityPlaneWithFinalizer(opName)
			Expect(k8sClient.Create(ctx, op)).To(Succeed())

			// Manually set the Created condition so shouldIgnoreReconcile returns true
			Expect(k8sClient.Get(ctx, nn, op)).To(Succeed())
			op.Status.Conditions = []metav1.Condition{
				NewObservabilityPlaneCreatedCondition(op.Generation),
			}
			op.Status.ObservedGeneration = op.Generation
			Expect(k8sClient.Status().Update(ctx, op)).To(Succeed())
		})

		AfterEach(func() {
			forceDeleteOP(ctx, nn)
		})

		It("should return RequeueAfter without error", func() {
			r := testReconciler()
			result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeNumerically(">=", controller.StatusUpdateInterval))
			Expect(result.RequeueAfter).To(BeNumerically("<", controller.StatusUpdateInterval+controller.StatusUpdateJitter))
		})

		It("should not overwrite the Created condition", func() {
			r := testReconciler()
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())

			fresh := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			cond := apimeta.FindStatusCondition(fresh.Status.Conditions, string(controller.TypeCreated))
			Expect(cond).NotTo(BeNil())
			Expect(cond.Status).To(Equal(metav1.ConditionTrue))
		})
	})

	Context("When deleting an ObservabilityPlane (finalization)", func() {
		const opName = "op-finalize"
		nn := types.NamespacedName{Name: opName, Namespace: "default"}

		BeforeEach(func() {
			op := newObservabilityPlaneWithFinalizer(opName)
			Expect(k8sClient.Create(ctx, op)).To(Succeed())
		})

		AfterEach(func() {
			forceDeleteOP(ctx, nn)
		})

		It("should remove finalizer and delete ObservabilityPlane on deletion reconcile", func() {
			op := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, op)).To(Succeed())
			Expect(k8sClient.Delete(ctx, op)).To(Succeed())

			r := testReconciler()
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())

			// ObservabilityPlane should be fully deleted (finalizer removed -> API server garbage collects)
			Eventually(func() bool {
				err := k8sClient.Get(ctx, nn, &openritiv1alpha1.ObservabilityPlane{})
				return apierrors.IsNotFound(err)
			}, "10s", "500ms").Should(BeTrue())
		})
	})

	Context("When deleting an ObservabilityPlane without a finalizer", func() {
		const opName = "op-no-finalizer"
		nn := types.NamespacedName{Name: opName, Namespace: "default"}

		It("should return empty result if finalizer is not present", func() {
			op := newObservabilityPlane(opName, "default")
			Expect(k8sClient.Create(ctx, op)).To(Succeed())

			// Delete immediately (no finalizer, so it gets deleted by API server)
			Expect(k8sClient.Delete(ctx, op)).To(Succeed())

			// Reconcile the now-deleted resource — should return not-found path
			r := testReconciler()
			result, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())
			Expect(result.Requeue).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())
		})
	})

	Context("Status persistence via status subresource", func() {
		const opName = "op-status-persist"
		nn := types.NamespacedName{Name: opName, Namespace: "default"}

		BeforeEach(func() {
			op := newObservabilityPlaneWithFinalizer(opName)
			Expect(k8sClient.Create(ctx, op)).To(Succeed())
		})

		AfterEach(func() {
			forceDeleteOP(ctx, nn)
		})

		It("should persist status conditions after reconcile", func() {
			r := testReconciler()
			_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: nn})
			Expect(err).NotTo(HaveOccurred())

			// Re-fetch and verify status was persisted
			fresh := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			Expect(fresh.Status.Conditions).NotTo(BeEmpty())
			Expect(fresh.Status.ObservedGeneration).To(Equal(fresh.Generation))
		})

		It("should persist manually updated status fields", func() {
			op := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, op)).To(Succeed())

			op.Status.AgentConnection = &openritiv1alpha1.AgentConnectionStatus{
				Connected:       true,
				ConnectedAgents: 2,
				Message:         "2 agents connected (HA mode)",
			}
			Expect(k8sClient.Status().Update(ctx, op)).To(Succeed())

			// Re-fetch and verify
			fresh := &openritiv1alpha1.ObservabilityPlane{}
			Expect(k8sClient.Get(ctx, nn, fresh)).To(Succeed())
			Expect(fresh.Status.AgentConnection).NotTo(BeNil())
			Expect(fresh.Status.AgentConnection.Connected).To(BeTrue())
			Expect(fresh.Status.AgentConnection.ConnectedAgents).To(BeEquivalentTo(2))
			Expect(fresh.Status.AgentConnection.Message).To(Equal("2 agents connected (HA mode)"))
		})
	})
})

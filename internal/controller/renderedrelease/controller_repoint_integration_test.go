// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package renderedrelease

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	k8sMocks "github.com/openchoreo/openchoreo/internal/clients/kubernetes/mocks"
)

// Repointing a data plane changes only its planeID. The release that renders the
// cell namespace is not edited, so the next pass must resolve the plane again
// and write everything, the namespace included, to the cluster it now names.
var _ = Describe("RenderedRelease after its data plane is repointed to another cluster", func() {
	const (
		releaseName = "release-repoint"
		envName     = "env-repoint"
		planeName   = "plane-repoint"
		clusterA    = "cluster-repoint-a"
		clusterB    = "cluster-repoint-b"
		cellNs      = "dp-repoint-cell"
	)

	var clusters map[string]client.Client

	// reconciler routes each plane client lookup to the fake cluster that the
	// plane's current planeID names, the way the cluster gateway routes by planeID.
	reconciler := func() *Reconciler {
		provider := &k8sMocks.MockPlaneClientProvider{}
		provider.EXPECT().DataPlaneClient(mock.Anything).RunAndReturn(
			func(dp *openchoreov1alpha1.DataPlane) (client.Client, error) {
				return clusters[dp.Spec.PlaneID], nil
			}).Maybe()
		provider.EXPECT().ClusterDataPlaneClient(mock.Anything).RunAndReturn(
			func(cdp *openchoreov1alpha1.ClusterDataPlane) (client.Client, error) {
				return clusters[cdp.Spec.PlaneID], nil
			}).Maybe()
		return &Reconciler{Client: k8sClient, Scheme: k8sClient.Scheme(), PlaneClientProvider: provider}
	}

	createDataPlane := func(planeID string) {
		GinkgoHelper()
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.DataPlane{
			ObjectMeta: metav1.ObjectMeta{Name: planeName, Namespace: testNs},
			Spec: openchoreov1alpha1.DataPlaneSpec{
				PlaneID:      planeID,
				ClusterAgent: openchoreov1alpha1.ClusterAgentConfig{ClientCA: openchoreov1alpha1.ValueFrom{Value: "test-ca-cert"}},
			},
		})).To(Succeed())
		env := makeEnvironment(envName, planeName)
		env.Spec.DataPlaneRef.Kind = openchoreov1alpha1.DataPlaneRefKindDataPlane
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
	}
	repointDataPlane := func(planeID string) {
		GinkgoHelper()
		dp := &openchoreov1alpha1.DataPlane{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: planeName, Namespace: testNs}, dp)).To(Succeed())
		dp.Spec.PlaneID = planeID
		Expect(k8sClient.Update(ctx, dp)).To(Succeed())
	}

	createClusterDataPlane := func(planeID string) {
		GinkgoHelper()
		Expect(k8sClient.Create(ctx, makeClusterDataPlane(planeName, planeID))).To(Succeed())
		Expect(k8sClient.Create(ctx, makeEnvironment(envName, planeName))).To(Succeed())
	}
	repointClusterDataPlane := func(planeID string) {
		GinkgoHelper()
		cdp := &openchoreov1alpha1.ClusterDataPlane{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: planeName}, cdp)).To(Succeed())
		cdp.Spec.PlaneID = planeID
		Expect(k8sClient.Update(ctx, cdp)).To(Succeed())
	}

	BeforeEach(func() {
		clusters = map[string]client.Client{
			clusterA: fake.NewClientBuilder().WithReturnManagedFields().Build(),
			clusterB: fake.NewClientBuilder().WithReturnManagedFields().Build(),
		}
	})

	AfterEach(func() {
		forceDelete(ctx, types.NamespacedName{Name: releaseName, Namespace: testNs})
		forceDeleteEnvironment(ctx, types.NamespacedName{Name: envName, Namespace: testNs})
		forceDeleteClusterDataPlane(ctx, planeName)
		dp := &openchoreov1alpha1.DataPlane{}
		if err := k8sClient.Get(ctx, client.ObjectKey{Name: planeName, Namespace: testNs}, dp); err == nil {
			_ = k8sClient.Delete(ctx, dp)
		}
	})

	DescribeTable("applies the cell namespace and its resources to the new cluster",
		func(createPlane, repointPlane func(planeID string)) {
			createPlane(clusterA)
			release := makeMinimalRelease(releaseName, envName)
			release.Spec.Resources = []openchoreov1alpha1.RenderedManifest{
				{ID: "cell-namespace", Object: &runtime.RawExtension{Raw: []byte(
					`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"` + cellNs + `"}}`)}},
				{ID: "cell-config", Object: &runtime.RawExtension{Raw: []byte(
					`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"config","namespace":"` + cellNs + `"},"data":{"key":"value"}}`)}},
			}
			Expect(k8sClient.Create(ctx, release)).To(Succeed())
			r := reconciler()

			By("applying the release to cluster A")
			mustReconcile(r, reconcileRequest(releaseName)) // adds the finalizer
			mustReconcile(r, reconcileRequest(releaseName))
			Expect(clusters[clusterA].Get(ctx, client.ObjectKey{Name: cellNs}, &corev1.Namespace{})).To(Succeed())
			Expect(clusters[clusterB].Get(ctx, client.ObjectKey{Name: cellNs}, &corev1.Namespace{})).NotTo(Succeed())

			By("repointing the plane to cluster B, leaving the release as it is")
			repointPlane(clusterB)
			before := fetchRelease(releaseName).Generation

			By("reconciling once more, as the periodic requeue does")
			mustReconcile(r, reconcileRequest(releaseName))
			Expect(clusters[clusterB].Get(ctx, client.ObjectKey{Name: cellNs}, &corev1.Namespace{})).To(Succeed())
			cm := &corev1.ConfigMap{}
			Expect(clusters[clusterB].Get(ctx, client.ObjectKey{Name: "config", Namespace: cellNs}, cm)).To(Succeed())
			Expect(cm.Data).To(HaveKeyWithValue("key", "value"))

			updated := fetchRelease(releaseName)
			Expect(updated.Generation).To(Equal(before), "the release spec must not need to change")
			applied := apimeta.FindStatusCondition(updated.Status.Conditions, ConditionResourcesApplied)
			Expect(applied).NotTo(BeNil())
			Expect(applied.Status).To(Equal(metav1.ConditionTrue))
		},
		Entry("namespace-scoped DataPlane", createDataPlane, repointDataPlane),
		Entry("ClusterDataPlane", createClusterDataPlane, repointClusterDataPlane),
	)
})

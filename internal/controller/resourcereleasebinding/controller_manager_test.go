// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package resourcereleasebinding

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/controller"
	"github.com/openchoreo/openchoreo/internal/labels"
)

const (
	watchTimeout  = 10 * time.Second
	watchInterval = 250 * time.Millisecond

	// watchSettleTime is how long a spec waits, after a binding reaches a NotFound reason,
	// for the reconciles it set off itself to finish. Its own status write is an update
	// event on the binding, which triggers one more reconcile. If that reconcile were still
	// pending when the spec creates the missing object, it would see the object without
	// any watch.
	watchSettleTime = time.Second
)

// The other specs call Reconcile by hand, so they never exercise the watches that
// SetupWithManager registers. This starts the real controller and only creates
// objects, leaving it to the watches to wake the binding.
var _ = Describe("ResourceReleaseBinding controller — watches", func() {
	// startController runs the controller on a fresh manager until the spec ends.
	startController := func() {
		GinkgoHelper()
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:     k8sClient.Scheme(),
			Metrics:    metricsserver.Options{BindAddress: "0"},
			Controller: config.Controller{SkipNameValidation: ptr.To(true)},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(controller.SetupSharedIndexes(ctx, mgr)).To(Succeed())

		r := &Reconciler{Client: mgr.GetClient(), Scheme: mgr.GetScheme()}
		Expect(r.SetupWithManager(mgr)).To(Succeed())

		mgrCtx, stop := context.WithCancel(ctx)
		stopped := make(chan struct{})
		go func() {
			defer GinkgoRecover()
			defer close(stopped)
			Expect(mgr.Start(mgrCtx)).To(Succeed())
		}()
		// DeferCleanup runs last-in, first-out. Object cleanup is registered before this,
		// so the controller stops before the objects are deleted.
		DeferCleanup(func() {
			stop()
			<-stopped
		})
	}

	syncedReason := func(key client.ObjectKey) func() string {
		return func() string {
			b := &openchoreov1alpha1.ResourceReleaseBinding{}
			if err := k8sClient.Get(ctx, key, b); err != nil {
				return ""
			}
			if cond := meta.FindStatusCondition(b.Status.Conditions, string(ConditionSynced)); cond != nil {
				return cond.Reason
			}
			return ""
		}
	}

	// deleteBinding drops the finalizer first: the controller is already stopped when
	// cleanup runs, so nothing else would remove it.
	deleteBinding := func(key client.ObjectKey) {
		b := &openchoreov1alpha1.ResourceReleaseBinding{}
		if err := k8sClient.Get(ctx, key, b); err != nil {
			return
		}
		b.Finalizers = nil
		_ = k8sClient.Update(ctx, b)
		_ = k8sClient.Delete(ctx, b)
	}

	deleteObj := func(obj client.Object) {
		_ = k8sClient.Delete(ctx, obj)
	}

	// deleteRenderedReleases removes the RenderedReleases the controller emitted for a
	// Resource. envtest runs no garbage collector, so the owner reference on them does not
	// delete them with the binding, and a leftover would break specs that count the
	// RenderedReleases in the namespace.
	deleteRenderedReleases := func(resource string) {
		_ = k8sClient.DeleteAllOf(ctx, &openchoreov1alpha1.RenderedRelease{},
			client.InNamespace("default"),
			client.MatchingLabels{labels.LabelKeyResourceName: resource})
	}

	It("wakes a binding stuck on EnvironmentNotFound when the Environment is created", func() {
		const (
			projName = "watch-env-proj"
			resName  = "watch-env-res"
			relName  = "watch-env-release"
			dpName   = "watch-env-dp"
			envName  = "watch-env-env"
			rbName   = "watch-env-binding"
		)
		key := client.ObjectKey{Namespace: "default", Name: rbName}
		DeferCleanup(deleteBinding, key)
		DeferCleanup(deleteObj, &openchoreov1alpha1.ResourceRelease{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: relName}})
		DeferCleanup(deleteObj, &openchoreov1alpha1.DataPlane{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: dpName}})
		DeferCleanup(deleteObj, &openchoreov1alpha1.Environment{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: envName}})
		DeferCleanup(deleteObj, &openchoreov1alpha1.Resource{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: resName}})
		DeferCleanup(deleteObj, &openchoreov1alpha1.Project{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: projName}})
		DeferCleanup(deleteRenderedReleases, resName)
		startController()

		By("Creating the binding and everything it needs except its Environment")
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.Project{
			ObjectMeta: metav1.ObjectMeta{Name: projName, Namespace: "default"},
			Spec: openchoreov1alpha1.ProjectSpec{
				DeploymentPipelineRef: openchoreov1alpha1.DeploymentPipelineRef{Name: "default"},
				Type:                  openchoreov1alpha1.ProjectTypeRef{Name: "default"},
			},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.Resource{
			ObjectMeta: metav1.ObjectMeta{Name: resName, Namespace: "default"},
			Spec: openchoreov1alpha1.ResourceSpec{
				Owner: openchoreov1alpha1.ResourceOwner{ProjectName: projName},
				Type: openchoreov1alpha1.ResourceTypeRef{
					Kind: openchoreov1alpha1.ResourceTypeRefKindResourceType,
					Name: "mysql",
				},
			},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.ResourceRelease{
			ObjectMeta: metav1.ObjectMeta{Name: relName, Namespace: "default"},
			Spec: openchoreov1alpha1.ResourceReleaseSpec{
				Owner: openchoreov1alpha1.ResourceReleaseOwner{ProjectName: projName, ResourceName: resName},
				ResourceType: openchoreov1alpha1.ResourceReleaseResourceType{
					Kind: openchoreov1alpha1.ResourceTypeRefKindResourceType,
					Name: "mysql",
					Spec: openchoreov1alpha1.ResourceTypeSpec{
						Resources: []openchoreov1alpha1.ResourceTypeManifest{{
							ID: "claim",
							Template: &runtime.RawExtension{
								Raw: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"x"}}`),
							},
						}},
					},
				},
			},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.DataPlane{
			ObjectMeta: metav1.ObjectMeta{Name: dpName, Namespace: "default"},
		})).To(Succeed())
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.ResourceReleaseBinding{
			ObjectMeta: metav1.ObjectMeta{
				Name:       rbName,
				Namespace:  "default",
				Finalizers: []string{ResourceReleaseBindingFinalizer},
			},
			Spec: openchoreov1alpha1.ResourceReleaseBindingSpec{
				Owner:           openchoreov1alpha1.ResourceReleaseBindingOwner{ProjectName: projName, ResourceName: resName},
				Environment:     envName,
				ResourceRelease: relName,
			},
		})).To(Succeed())
		Eventually(syncedReason(key), watchTimeout, watchInterval).Should(Equal(string(ReasonEnvironmentNotFound)))
		Consistently(syncedReason(key), watchSettleTime, watchInterval).Should(Equal(string(ReasonEnvironmentNotFound)))

		By("Creating the Environment; the Environment watch must wake the binding")
		// NotFound exits schedule no requeue, so only the watch can move the binding on.
		// Every other dependency exists, so the binding renders and reaches ReleaseSynced.
		Expect(k8sClient.Create(ctx, &openchoreov1alpha1.Environment{
			ObjectMeta: metav1.ObjectMeta{Name: envName, Namespace: "default"},
			Spec: openchoreov1alpha1.EnvironmentSpec{
				DataPlaneRef: &openchoreov1alpha1.DataPlaneRef{
					Kind: openchoreov1alpha1.DataPlaneRefKindDataPlane,
					Name: dpName,
				},
			},
		})).To(Succeed())
		Eventually(syncedReason(key), watchTimeout, watchInterval).Should(Equal(string(ReasonReleaseSynced)))
	})
})

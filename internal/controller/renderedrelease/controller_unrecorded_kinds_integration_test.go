// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package renderedrelease

import (
	"context"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// status.resources is written at the end of a pass that applied everything. These specs
// leave objects on the plane that it does not list: a pass that fails partway, and a release
// deleted before its pass writes the status. DaemonSet is not on the well-known list, so only
// what the release recorded finds it.
var _ = Describe("RenderedRelease cleanup of kinds its status does not list", func() {
	object := func(apiVersion, kind, name string, fields map[string]any) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{Object: fields}
		obj.SetAPIVersion(apiVersion)
		obj.SetKind(kind)
		obj.SetNamespace(testNs)
		obj.SetName(name)
		return obj
	}
	configMap := func(name string) *unstructured.Unstructured {
		return object("v1", "ConfigMap", name, map[string]any{"data": map[string]any{"k": "v"}})
	}
	daemonSet := func(name string) *unstructured.Unstructured {
		return object("apps/v1", "DaemonSet", name, map[string]any{"spec": map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": name}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": map[string]any{"app": name}},
				"spec":     map[string]any{"containers": []any{map[string]any{"name": "c", "image": "busybox"}}},
			},
		}})
	}
	// invalid is rejected by the API server, so a pass applies what comes before it and fails.
	invalid := func(name string) *unstructured.Unstructured {
		return object("apps/v1", "Deployment", name, map[string]any{"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{"labels": map[string]any{"app": name}},
				"spec":     map[string]any{"containers": []any{map[string]any{"name": "c", "image": "busybox"}}},
			},
		}})
	}
	alertRule := func(name string) *unstructured.Unstructured {
		return object("openchoreo.dev/v1alpha1", "ObservabilityAlertRule", name, map[string]any{"spec": map[string]any{
			"name":      name,
			"source":    map[string]any{"type": "log", "query": "error"},
			"condition": map[string]any{"window": "5m", "interval": "1m", "operator": "gt", "threshold": int64(1)},
			"actions":   map[string]any{"notifications": map[string]any{"channels": []any{"default"}}},
		}})
	}
	manifests := func(objs ...*unstructured.Unstructured) []openchoreov1alpha1.RenderedManifest {
		GinkgoHelper()
		out := make([]openchoreov1alpha1.RenderedManifest, 0, len(objs))
		for _, obj := range objs {
			raw, err := obj.MarshalJSON()
			Expect(err).NotTo(HaveOccurred())
			out = append(out, openchoreov1alpha1.RenderedManifest{ID: obj.GetName(), Object: &runtime.RawExtension{Raw: raw}})
		}
		return out
	}

	// newRelease creates a release that renders objs into planeClient's plane, with the planes
	// and the environment it needs, and runs the pass that adds its finalizer.
	newRelease := func(name, targetPlane string, planeClient client.Client, objs ...*unstructured.Unstructured) *Reconciler {
		GinkgoHelper()
		cdpName, envName, planeID := "cdp-"+name, "env-"+name, "plane-"+name
		if targetPlane == targetPlaneObservabilityPlane {
			copName := "cop-" + name
			Expect(k8sClient.Create(ctx, makeClusterObservabilityPlane(copName, "obs-"+planeID))).To(Succeed())
			Expect(k8sClient.Create(ctx, makeClusterDataPlaneWithOPRef(cdpName, planeID, copName))).To(Succeed())
			DeferCleanup(func() { forceDeleteClusterObservabilityPlane(ctx, copName) })
		} else {
			Expect(k8sClient.Create(ctx, makeClusterDataPlane(cdpName, planeID))).To(Succeed())
		}
		Expect(k8sClient.Create(ctx, makeEnvironment(envName, cdpName))).To(Succeed())
		release := makeMinimalRelease(name, envName)
		release.Spec.TargetPlane = targetPlane
		release.Spec.Resources = manifests(objs...)
		Expect(k8sClient.Create(ctx, release)).To(Succeed())
		DeferCleanup(func() {
			forceDelete(ctx, types.NamespacedName{Name: name, Namespace: testNs})
			forceDeleteEnvironment(ctx, types.NamespacedName{Name: envName, Namespace: testNs})
			forceDeleteClusterDataPlane(ctx, cdpName)
		})
		r := testReconcilerWithDPClient(planeClient, planeID, cdpName)
		mustReconcile(r, reconcileRequest(name))
		return r
	}
	render := func(name string, objs ...*unstructured.Unstructured) {
		GinkgoHelper()
		release := fetchRelease(name)
		release.Spec.Resources = manifests(objs...)
		Expect(k8sClient.Update(ctx, release)).To(Succeed())
	}
	failingPass := func(r *Reconciler, name string) {
		GinkgoHelper()
		_, err := r.Reconcile(ctx, reconcileRequest(name))
		Expect(err).To(HaveOccurred())
	}
	// live reads an object from the plane, and returns nil when there is none.
	live := func(obj *unstructured.Unstructured) *unstructured.Unstructured {
		GinkgoHelper()
		got := &unstructured.Unstructured{}
		got.SetGroupVersionKind(obj.GroupVersionKind())
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), got)
		if apierrors.IsNotFound(err) {
			return nil
		}
		Expect(err).NotTo(HaveOccurred())
		return got
	}
	released := func(name string) bool {
		return apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: testNs},
			&openchoreov1alpha1.RenderedRelease{}))
	}
	// finishDeletion runs passes until the release is gone, as the controller would. Deletes
	// finish asynchronously, such as a CRD's, which waits for its objects, so it waits for the
	// release rather than counting passes.
	finishDeletion := func(r *Reconciler, name string) {
		GinkgoHelper()
		var err error
		Eventually(func() bool {
			if !released(name) {
				_, err = r.Reconcile(ctx, reconcileRequest(name))
			}
			return released(name)
		}).WithTimeout(30*time.Second).WithPolling(200*time.Millisecond).Should(BeTrue(), func() string {
			return fmt.Sprintf("the release is still there, the last pass returned: %v", err)
		})
	}
	deleteRelease := func(name string) {
		GinkgoHelper()
		Expect(k8sClient.Delete(ctx, fetchRelease(name))).To(Succeed())
	}
	// planeWith returns a client to the plane with funcs intercepting its calls.
	planeWith := func(funcs interceptor.Funcs) client.Client {
		GinkgoHelper()
		base, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		return interceptor.NewClient(base, funcs)
	}
	// asProxy answers a list of a kind in the specs' group that the plane does not serve with
	// NotFound, as ProxyClient reports it, rather than with a no-match error. Other kinds are
	// left alone: envtest does not serve some of the well-known ones, such as HTTPRoute.
	asProxy := interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			err := c.List(ctx, list, opts...)
			if gvk := list.GetObjectKind().GroupVersionKind(); apimeta.IsNoMatchError(err) && gvk.Group == "test.openchoreo.dev" {
				resource := strings.ToLower(strings.TrimSuffix(gvk.Kind, "List")) + "s"
				return apierrors.NewNotFound(schema.GroupResource{Group: gvk.Group, Resource: resource}, "")
			}
			return err
		},
	}

	It("deletes what a pass applied before it failed, when the release is deleted", func() {
		name := "bp-failed-pass"
		cm, ds := configMap(name+"-cm"), daemonSet(name+"-ds")
		r := newRelease(name, "", k8sClient, cm, ds, invalid(name+"-invalid"))
		failingPass(r, name)
		Expect(live(ds)).NotTo(BeNil(), "the pass applied the DaemonSet before it failed")

		deleteRelease(name)
		finishDeletion(r, name)

		Expect(live(cm)).To(BeNil())
		Expect(live(ds)).To(BeNil())
	})

	DescribeTable("deletes what a pass applied, when the release is deleted before the pass writes its status",
		func(name string, after func(client.Object) bool) {
			cm, ds := configMap(name+"-cm"), daemonSet(name+"-ds")

			// The release is deleted once the plane has stored the write, the way a user
			// deletes it while the pass is still running. The pass's own status write then
			// fails, since the deletion changed the release.
			var deleteErr error
			deleted := false
			plane := planeWith(interceptor.Funcs{
				Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
					if err := c.Patch(ctx, obj, patch, opts...); err != nil {
						return err
					}
					if !deleted && after(obj) {
						deleted = true
						deleteErr = k8sClient.Delete(ctx, &openchoreov1alpha1.RenderedRelease{
							ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNs},
						})
					}
					return nil
				},
			})
			r := newRelease(name, "", plane, cm, ds)
			_, _ = r.Reconcile(ctx, reconcileRequest(name))
			Expect(deleted).To(BeTrue(), "the release was deleted during the pass")
			Expect(deleteErr).NotTo(HaveOccurred())
			Expect(live(ds)).NotTo(BeNil(), "the pass applied the DaemonSet")

			finishDeletion(r, name)

			Expect(live(cm)).To(BeNil())
			Expect(live(ds)).To(BeNil())
		},
		Entry("after the DaemonSet is applied", "bp-deleted-mid-pass",
			func(obj client.Object) bool { return obj.GetObjectKind().GroupVersionKind().Kind == "DaemonSet" }),
		Entry("after the first write", "bp-deleted-first-write",
			func(client.Object) bool { return true }),
	)

	It("deletes the objects of a kind dropped from the spec after a pass that failed", func() {
		name := "bp-dropped-kind"
		ds := daemonSet(name + "-ds")
		r := newRelease(name, "", k8sClient, ds, invalid(name+"-invalid"))
		failingPass(r, name)
		Expect(live(ds)).NotTo(BeNil(), "the pass applied the DaemonSet before it failed")

		render(name, configMap(name+"-cm"))
		mustReconcile(r, reconcileRequest(name))
		Expect(live(ds)).To(BeNil())

		// The pass that deleted the DaemonSet still found it. The next one finds none, and
		// stops recording the kind.
		mustReconcile(r, reconcileRequest(name))
		Expect(fetchRelease(name).Status.AppliedKinds).To(ConsistOf(
			openchoreov1alpha1.AppliedKind{Version: "v1", Kind: "ConfigMap"},
		))
	})

	It("records the kinds of a pass before it applies anything", func() {
		name := "bp-recorded-first"
		var recorded []openchoreov1alpha1.AppliedKind
		var getErr error
		seen := false
		plane := planeWith(interceptor.Funcs{
			Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				if !seen {
					seen = true
					release := &openchoreov1alpha1.RenderedRelease{}
					getErr = k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: testNs}, release)
					recorded = release.Status.AppliedKinds
				}
				return c.Patch(ctx, obj, patch, opts...)
			},
		})
		r := newRelease(name, "", plane, configMap(name+"-cm"), daemonSet(name+"-ds"))
		mustReconcile(r, reconcileRequest(name))

		Expect(seen).To(BeTrue(), "the pass applied something")
		Expect(getErr).NotTo(HaveOccurred())
		Expect(recorded).To(ConsistOf(
			openchoreov1alpha1.AppliedKind{Version: "v1", Kind: "ConfigMap"},
			openchoreov1alpha1.AppliedKind{Group: "apps", Version: "v1", Kind: "DaemonSet"},
		), "the kinds were stored before the first apply")
	})

	It("deletes what a pass applied before it failed on the observability plane", func() {
		name := "bp-op"
		rule := alertRule(name + "-rule")
		r := newRelease(name, targetPlaneObservabilityPlane, k8sClient, rule, invalid(name+"-invalid"))
		failingPass(r, name)
		Expect(live(rule)).NotTo(BeNil(), "the pass applied the rule before it failed")

		deleteRelease(name)
		finishDeletion(r, name)

		Expect(live(rule)).To(BeNil())
	})

	It("finishes deleting a release that renders a kind the plane does not serve", func() {
		name := "bp-unserved"
		cm := configMap(name + "-cm")
		r := newRelease(name, "", planeWith(asProxy), cm, object("test.openchoreo.dev/v1", "Gadget", name+"-gadget", map[string]any{}))
		failingPass(r, name)

		deleteRelease(name)
		finishDeletion(r, name)

		Expect(live(cm)).To(BeNil())
	})

	It("finishes deleting a release that applied a CRD with an object of it", func() {
		name := "bp-crd"
		crd := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "apiextensions.k8s.io/v1",
			"kind":       "CustomResourceDefinition",
			"metadata":   map[string]any{"name": "gizmos.test.openchoreo.dev"},
			"spec": map[string]any{
				"group": "test.openchoreo.dev",
				"scope": "Namespaced",
				"names": map[string]any{"kind": "Gizmo", "listKind": "GizmoList", "plural": "gizmos", "singular": "gizmo"},
				"versions": []any{map[string]any{
					"name": "v1", "served": true, "storage": true,
					"schema": map[string]any{"openAPIV3Schema": map[string]any{
						"type": "object", "x-kubernetes-preserve-unknown-fields": true,
					}},
				}},
			},
		}}
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, crd.DeepCopy()) })
		cm := configMap(name + "-cm")
		gizmo := object("test.openchoreo.dev/v1", "Gizmo", name+"-gizmo", map[string]any{})
		r := newRelease(name, "", planeWith(asProxy), cm, crd, gizmo)

		// The Gizmo can't be applied until the API server serves the CRD it just got.
		Eventually(func() error {
			_, err := r.Reconcile(ctx, reconcileRequest(name))
			return err
		}).WithTimeout(10 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())
		Expect(live(gizmo)).NotTo(BeNil())

		deleteRelease(name)
		finishDeletion(r, name)

		Expect(live(cm)).To(BeNil())
		crdLeft := &unstructured.Unstructured{}
		crdLeft.SetGroupVersionKind(crd.GroupVersionKind())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(crd), crdLeft))).To(BeTrue())
	})
})

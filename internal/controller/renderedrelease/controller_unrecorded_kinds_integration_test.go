// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package renderedrelease

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
)

// status.resources is written at the end of a pass that applied everything. These specs
// leave objects on the plane that it does not list: a pass that fails partway, and a release
// deleted before its pass writes the status. Widget is not on the well-known list, so only
// what the release recorded finds it.
var _ = Describe("RenderedRelease cleanup of kinds its status does not list", func() {
	var f *releaseFixture

	widget := func(name string) *unstructured.Unstructured {
		obj := unstructuredObj("test.openchoreo.dev/v1", "Widget", f.own, name)
		obj.Object["spec"] = map[string]any{"size": int64(1)}
		return obj
	}
	// invalid is rejected by the API server, so a pass applies what comes before it and fails.
	invalid := func(name string) *unstructured.Unstructured {
		obj := unstructuredObj("apps/v1", "Deployment", f.own, name)
		obj.Object["spec"] = map[string]any{"template": map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"app": name}},
			"spec":     map[string]any{"containers": []any{map[string]any{"name": "c", "image": "busybox"}}},
		}}
		return obj
	}
	released := func() bool {
		return apierrors.IsNotFound(k8sClient.Get(ctx, f.key(), &openchoreov1alpha1.RenderedRelease{}))
	}
	// finishDeletion runs passes until the release is gone, as the controller would. Deletes
	// finish asynchronously, such as a CRD's, which waits for its objects, so it waits for the
	// release rather than counting passes.
	finishDeletion := func() {
		GinkgoHelper()
		var err error
		Eventually(func() bool {
			if !released() {
				_, err = f.pass()
			}
			return released()
		}).WithTimeout(30*time.Second).WithPolling(200*time.Millisecond).Should(BeTrue(), func() string {
			return fmt.Sprintf("the release is still there, the last pass returned: %v", err)
		})
	}
	failingPass := func() {
		GinkgoHelper()
		_, err := f.pass()
		Expect(err).To(HaveOccurred())
	}

	It("deletes what a pass applied before it failed, when the release is deleted", func() {
		f = newReleaseFixture("unrecorded-failed-pass", "")
		cm, w := f.object("unrecorded-cm"), widget("unrecorded-widget")
		f.render(cm, w, invalid("unrecorded-invalid"))
		failingPass()
		Expect(f.live(w)).NotTo(BeNil(), "the pass applied the widget before it failed")

		f.deleteRelease()
		finishDeletion()

		Expect(f.live(cm)).To(BeNil())
		Expect(f.live(w)).To(BeNil())
	})

	DescribeTable("deletes what a pass applied, when the release is deleted before the pass writes its status",
		func(name string, after func(*planeRequest) bool) {
			f = newReleaseFixture(name, "")
			cm, w := f.object(name+"-cm"), widget(name+"-widget")
			f.render(cm, w)

			// The release is deleted once the plane has stored the write, the way a user
			// deletes it while the pass is still running. The pass's own status write then
			// fails, since the deletion changed the release.
			var deleteErr error
			deleted := false
			f.proxy.hook(planeHook{match: after, after: func() {
				deleted = true
				deleteErr = k8sClient.Delete(ctx, &openchoreov1alpha1.RenderedRelease{
					ObjectMeta: metav1.ObjectMeta{Name: f.name, Namespace: testNs},
				})
			}})
			_, _ = f.pass()
			Expect(deleted).To(BeTrue(), "the hook ran")
			Expect(deleteErr).NotTo(HaveOccurred())
			Expect(f.live(w)).NotTo(BeNil(), "the pass applied the widget")

			finishDeletion()

			Expect(f.live(cm)).To(BeNil())
			Expect(f.live(w)).To(BeNil())
		},
		Entry("after the widget is applied", "unrecorded-deleted-mid-pass",
			func(r *planeRequest) bool {
				return r.method == http.MethodPatch && strings.Contains(r.path, "/widgets/")
			}),
		Entry("after the first write", "unrecorded-deleted-first-write",
			func(r *planeRequest) bool { return r.method == http.MethodPatch }),
	)

	It("deletes the objects of a kind dropped from the spec after a pass that failed", func() {
		f = newReleaseFixture("unrecorded-dropped-kind", "")
		w := widget("dropped-widget")
		f.render(w, invalid("dropped-invalid"))
		failingPass()
		Expect(f.live(w)).NotTo(BeNil(), "the pass applied the widget before it failed")

		f.render(f.object("dropped-cm"))
		f.mustPass()
		Expect(f.live(w)).To(BeNil())

		// The pass that deleted the widget still found it. The next one finds none, and
		// stops recording the kind.
		f.mustPass()
		Expect(fetchRelease(f.name).Status.AppliedKinds).To(ConsistOf(
			openchoreov1alpha1.AppliedKind{Version: "v1", Kind: "ConfigMap"},
		))
	})

	It("records the kinds of a pass before it applies anything", func() {
		f = newReleaseFixture("unrecorded-recorded-first", "")
		f.render(f.object("recorded-cm"), widget("recorded-widget"))

		var recorded []openchoreov1alpha1.AppliedKind
		var getErr error
		f.proxy.hook(planeHook{
			match: func(r *planeRequest) bool { return r.method == http.MethodPatch },
			before: func() {
				release := &openchoreov1alpha1.RenderedRelease{}
				getErr = k8sClient.Get(ctx, f.key(), release)
				recorded = release.Status.AppliedKinds
			},
		})
		f.mustPass()

		Expect(getErr).NotTo(HaveOccurred())
		Expect(recorded).To(ConsistOf(
			openchoreov1alpha1.AppliedKind{Version: "v1", Kind: "ConfigMap"},
			openchoreov1alpha1.AppliedKind{Group: "test.openchoreo.dev", Version: "v1", Kind: "Widget"},
		), "the kinds were stored before the first apply")
	})

	It("deletes what a pass applied before it failed on the observability plane", func() {
		f = newReleaseFixture("unrecorded-op", targetPlaneObservabilityPlane)
		rule := f.object("unrecorded-op-rule")
		f.render(rule, invalid("unrecorded-op-invalid"))
		failingPass()
		Expect(f.live(rule)).NotTo(BeNil(), "the pass applied the rule before it failed")

		f.deleteRelease()
		finishDeletion()

		Expect(f.live(rule)).To(BeNil())
	})

	It("finishes deleting a release that renders a kind the plane does not serve", func() {
		f = newReleaseFixture("unrecorded-unserved", "")
		cm := f.object("unserved-cm")
		f.render(cm, unstructuredObj("test.openchoreo.dev/v1", "Gadget", f.own, "unserved-gadget"))
		failingPass()

		f.deleteRelease()
		finishDeletion()

		Expect(f.live(cm)).To(BeNil())
	})

	It("finishes deleting a release that applied a CRD with an object of it", func() {
		f = newReleaseFixture("unrecorded-crd", "")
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
		cm := f.object("crd-cm")
		gizmo := unstructuredObj("test.openchoreo.dev/v1", "Gizmo", f.own, "crd-gizmo")
		f.render(cm, crd, gizmo)

		// The Gizmo can't be applied until the API server serves the CRD it just got.
		Eventually(func() error {
			_, err := f.pass()
			return err
		}).WithTimeout(10 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())
		Expect(f.live(gizmo)).NotTo(BeNil())

		f.deleteRelease()
		finishDeletion()

		Expect(f.live(cm)).To(BeNil())
		Expect(f.live(crd)).To(BeNil())
	})
})

// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package renderedrelease

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	openchoreov1alpha1 "github.com/openchoreo/openchoreo/api/v1alpha1"
	"github.com/openchoreo/openchoreo/internal/labels"
)

// A release stops rendering its objects in three places, and all of them clean up the
// same way.
var _ = Describe("RenderedRelease cleanup", func() {
	type place struct {
		name        string
		targetPlane string
		finalizes   bool
	}
	places := []place{
		{name: "a pass"},
		{name: "the finalizer", finalizes: true},
		{name: "the observability plane's finalizer", targetPlane: targetPlaneObservabilityPlane, finalizes: true},
	}

	// leave makes the release stop rendering everything.
	leave := func(p place, f *releaseFixture) {
		GinkgoHelper()
		if p.finalizes {
			f.deleteRelease()
			return
		}
		f.render()
	}
	// expectFailed checks that the last pass reported an error.
	expectFailed := func(p place, f *releaseFixture, err error, message string) {
		GinkgoHelper()
		Expect(err).To(MatchError(ContainSubstring(message)))
		if p.finalizes {
			finalizing := findCondition(fetchRelease(f.name), string(ConditionFinalizing))
			Expect(finalizing.Reason).To(Equal(string(ReasonCleanupFailed)))
			Expect(finalizing.Message).To(ContainSubstring(message))
		}
	}
	// expectDone checks that nothing is left to do.
	expectDone := func(p place, f *releaseFixture) {
		GinkgoHelper()
		f.mustPass()
		Expect(f.deletes()).To(BeEmpty())
		if p.finalizes {
			err := k8sClient.Get(ctx, f.key(), &openchoreov1alpha1.RenderedRelease{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "the finalizer is done, got %v", err)
		}
	}
	// recreate creates an object the release did not apply in the place of a deleted one.
	recreate := func(f *releaseFixture, name string) *unstructured.Unstructured {
		GinkgoHelper()
		obj := f.object(name)
		Expect(k8sClient.Create(ctx, obj, client.FieldOwner("helm"))).To(Succeed())
		return obj
	}

	for i, p := range places {
		Context("in "+p.name, func() {
			var f *releaseFixture
			start := func(name string) {
				GinkgoHelper()
				f = newReleaseFixture(fmt.Sprintf("cleanup-%s-%d", name, i), p.targetPlane)
				f.render(f.object("a"), f.object("b"), f.object("c"))
				f.mustPass()
				for _, name := range []string{"a", "b", "c"} {
					Expect(f.live(f.object(name))).NotTo(BeNil())
				}
				DeferCleanup(func() {
					for _, name := range []string{"a", "b", "c"} {
						_ = k8sClient.Delete(ctx, f.object(name))
					}
				})
			}

			It("keeps an object that is recreated between the list and the delete", func() {
				start("recreated")
				leave(p, f)
				var recreated *unstructured.Unstructured
				f.proxy.hook(planeHook{match: withMethod(http.MethodDelete), before: func() {
					Expect(k8sClient.Delete(ctx, f.object("a"))).To(Succeed())
					recreated = recreate(f, "a")
				}})

				_, err := f.pass()
				expectFailed(p, f, err, "the UID in the precondition")
				Expect(f.live(f.object("a")).GetUID()).To(Equal(recreated.GetUID()))
				Expect(f.live(f.object("b"))).To(BeNil())
				Expect(f.live(f.object("c"))).To(BeNil())

				expectDone(p, f)
				Expect(f.live(f.object("a")).GetResourceVersion()).To(Equal(recreated.GetResourceVersion()), "nobody wrote it")
			})

			It("deletes an object that changes between the list and the delete", func() {
				start("busy")
				leave(p, f)
				changed := f.proxy.hook(planeHook{match: withMethod(http.MethodDelete), before: func() {
					busy := f.live(f.object("a"))
					busy.SetAnnotations(map[string]string{"example.com/refreshed": "now"})
					Expect(k8sClient.Update(ctx, busy, client.FieldOwner("operator"))).To(Succeed())
				}})

				f.mustPass()
				Expect(changed.used).To(BeTrue(), "it changed")
				Expect(f.live(f.object("a"))).To(BeNil())
				expectDone(p, f)
			})

			It("asks once to delete an object a finalizer holds", func() {
				start("held")
				hold := func(finalizers ...string) {
					GinkgoHelper()
					held := f.live(f.object("a"))
					held.SetFinalizers(finalizers)
					Expect(k8sClient.Update(ctx, held, client.FieldOwner("operator"))).To(Succeed())
				}
				hold("example.com/hold")
				DeferCleanup(func() {
					if held := f.live(f.object("a")); held != nil {
						held.SetFinalizers(nil)
						_ = k8sClient.Update(ctx, held)
					}
				})
				leave(p, f)

				f.mustPass()
				Expect(f.deletes()).To(HaveLen(3))
				Expect(f.live(f.object("a")).GetDeletionTimestamp()).NotTo(BeNil())

				f.mustPass()
				Expect(f.deletes()).To(BeEmpty(), "it is being deleted already")
				Expect(f.live(f.object("a"))).NotTo(BeNil())

				hold()
				expectDone(p, f)
			})

			It("tries the rest after a delete fails, and the next pass completes", func() {
				start("one-fails")
				leave(p, f)
				f.proxy.hook(planeHook{match: withMethod(http.MethodDelete),
					answer: &planeAnswer{status: http.StatusForbidden, contentType: "text/plain", body: "Forbidden: no"}})

				_, err := f.pass()
				expectFailed(p, f, err, "failed to delete stale resource a")
				Expect(f.deletes()).To(HaveLen(3))
				Expect(f.live(f.object("a"))).NotTo(BeNil())
				Expect(f.live(f.object("b"))).To(BeNil())
				Expect(f.live(f.object("c"))).To(BeNil())

				f.mustPass()
				Expect(f.live(f.object("a"))).To(BeNil())
				expectDone(p, f)
			})

			It("reports every delete that fails", func() {
				start("all-fail")
				leave(p, f)
				f.proxy.hook(planeHook{match: withMethod(http.MethodDelete), every: true,
					answer: &planeAnswer{status: http.StatusBadGateway, contentType: "text/plain", body: "no agents"}})

				_, err := f.pass()
				expectFailed(p, f, err, "failed to delete stale resource a")
				expectFailed(p, f, err, "failed to delete stale resource c")
				Expect(f.deletes()).To(HaveLen(3))
			})

			for _, status := range []int{http.StatusForbidden, http.StatusBadGateway} {
				It(fmt.Sprintf("deletes nothing when a list answers %d", status), func() {
					start(fmt.Sprintf("list-%d", status))
					leave(p, f)
					f.proxy.hook(planeHook{match: isList,
						answer: &planeAnswer{status: status, contentType: "text/plain", body: "no"}})

					_, err := f.pass()
					expectFailed(p, f, err, "failed to list resources")
					Expect(f.deletes()).To(BeEmpty())
					Expect(fetchRelease(f.name).Finalizers).NotTo(BeEmpty())

					f.mustPass()
					Expect(f.deletes()).To(HaveLen(3))
					expectDone(p, f)
				})
			}

			It("leaves an object whose labels name another release", func() {
				start("relabelled")
				relabelled := f.live(f.object("a"))
				relabelled.SetLabels(withLabel(relabelled.GetLabels(), labels.LabelKeyRenderedReleaseName, "another"))
				Expect(k8sClient.Update(ctx, relabelled, client.FieldOwner("kubectl-edit"))).To(Succeed())
				f.render(f.object("b"), f.object("c"))
				leave(p, f)

				f.mustPass()
				Expect(f.live(f.object("a"))).NotTo(BeNil())
				Expect(f.live(f.object("b"))).To(BeNil())
				expectDone(p, f)
			})
		})
	}

	It("deletes an object once when two API versions list it", func() {
		f := newReleaseFixture("cleanup-two-versions", "")
		hpa := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
			"maxReplicas":    int64(3),
			"scaleTargetRef": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "api"},
		}}}
		hpa.SetAPIVersion("autoscaling/v1") // the controller always lists v2
		hpa.SetKind("HorizontalPodAutoscaler")
		hpa.SetNamespace(f.own)
		hpa.SetName("api")
		f.render(hpa)
		f.mustPass()
		Expect(f.live(hpa)).NotTo(BeNil())

		f.render()
		f.mustPass()
		Expect(f.deletes()).To(HaveLen(1))
		Expect(f.live(hpa)).To(BeNil())
	})

	It("finalizes a release that renders a kind the plane does not serve", func() {
		f := newReleaseFixture("cleanup-unserved", "")
		gizmo := &unstructured.Unstructured{}
		gizmo.SetAPIVersion("nope.example.com/v1")
		gizmo.SetKind("Gizmo")
		gizmo.SetNamespace(f.own)
		gizmo.SetName("g")
		f.render(gizmo)
		_, err := f.pass()
		Expect(err).To(HaveOccurred())

		f.deleteRelease()
		f.mustPass()
		err = k8sClient.Get(ctx, f.key(), &openchoreov1alpha1.RenderedRelease{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "got %v", err)
	})

	type versionTransition struct {
		*releaseFixture
		crd      *apiextensionsv1.CustomResourceDefinition
		widget   *unstructured.Unstructured
		recorded openchoreov1alpha1.AppliedKind
	}

	const widgetHold = "example.com/hold"
	removeWidgetHold := func(widget *unstructured.Unstructured) {
		GinkgoHelper()
		Eventually(func() error {
			current := &unstructured.Unstructured{}
			current.SetGroupVersionKind(widget.GroupVersionKind())
			if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(widget), current); err != nil {
				return client.IgnoreNotFound(err)
			}
			if current.GetUID() != widget.GetUID() || !controllerutil.RemoveFinalizer(current, widgetHold) {
				return nil
			}
			return client.IgnoreNotFound(k8sClient.Update(ctx, current))
		}).WithTimeout(30 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())
	}

	prepareTransition := func(name, group string, hold bool) versionTransition {
		GinkgoHelper()
		const (
			kind         = "CleanupWidget"
			plural       = "cleanupwidgets"
			singular     = "cleanupwidget"
			resourceName = "version-transition"
		)
		crdName := plural + "." + group
		structuralSchema := func() *apiextensionsv1.CustomResourceValidation {
			return &apiextensionsv1.CustomResourceValidation{
				OpenAPIV3Schema: &apiextensionsv1.JSONSchemaProps{
					Type: "object",
					Properties: map[string]apiextensionsv1.JSONSchemaProps{
						"spec": {
							Type: "object",
							Properties: map[string]apiextensionsv1.JSONSchemaProps{
								"value": {Type: "string"},
							},
						},
					},
				},
			}
		}
		crd := &apiextensionsv1.CustomResourceDefinition{
			ObjectMeta: metav1.ObjectMeta{Name: crdName},
			Spec: apiextensionsv1.CustomResourceDefinitionSpec{
				Group: group,
				Names: apiextensionsv1.CustomResourceDefinitionNames{
					Plural:   plural,
					Singular: singular,
					Kind:     kind,
					ListKind: kind + "List",
				},
				Scope: apiextensionsv1.NamespaceScoped,
				Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
					{Name: "v1", Served: true, Storage: false, Schema: structuralSchema()},
					{Name: "v2", Served: true, Storage: true, Schema: structuralSchema()},
				},
			},
		}
		By("installing an independent CRD with v1 and v2")
		Expect(k8sClient.Create(ctx, crd)).To(Succeed())
		DeferCleanup(func() {
			err := k8sClient.Delete(ctx, crd)
			Expect(client.IgnoreNotFound(err)).To(Succeed())
		})

		Eventually(func() error {
			current := &apiextensionsv1.CustomResourceDefinition{}
			if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(crd), current); err != nil {
				return err
			}
			for _, condition := range current.Status.Conditions {
				if condition.Type == apiextensionsv1.Established && condition.Status == apiextensionsv1.ConditionTrue {
					return nil
				}
			}
			return fmt.Errorf("CRD %s is not Established yet", crdName)
		}).WithTimeout(30 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())

		By("confirming both API versions are served and initializing their storage")
		apiClient, err := rest.HTTPClientFor(cfg)
		Expect(err).NotTo(HaveOccurred())
		apiGet := func(path string) (int, string, error) {
			requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, strings.TrimRight(cfg.Host, "/")+path, nil)
			if err != nil {
				return 0, "", err
			}
			response, err := apiClient.Do(request)
			if err != nil {
				return 0, "", err
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			return response.StatusCode, string(body), err
		}
		for _, version := range []string{"v1", "v2"} {
			path := fmt.Sprintf("/apis/%s/%s", group, version)
			Eventually(func() error {
				status, body, err := apiGet(path)
				if err != nil {
					return err
				}
				if status != http.StatusOK {
					if status == http.StatusTooManyRequests {
						return fmt.Errorf("API server is initializing %s (HTTP 429): %s", path, body)
					}
					return fmt.Errorf("GET %s returned HTTP %d: %s", path, status, body)
				}

				list := &unstructured.UnstructuredList{}
				list.SetGroupVersionKind(schema.GroupVersionKind{Group: group, Version: version, Kind: kind + "List"})
				if err := k8sClient.List(ctx, list); err != nil {
					return fmt.Errorf("initialize %s storage: %w", version, err)
				}
				return nil
			}).WithTimeout(30 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())
		}

		By("applying the v1 resource through the RenderedRelease fixture")
		f := newReleaseFixture(name, "")
		widget := &unstructured.Unstructured{Object: map[string]any{
			"spec": map[string]any{"value": "kept"},
		}}
		widget.SetAPIVersion(group + "/v1")
		widget.SetKind(kind)
		widget.SetNamespace(f.own)
		widget.SetName(resourceName)
		f.render(widget)
		f.mustPass()

		liveV1 := f.live(widget)
		Expect(liveV1).NotTo(BeNil())
		originalUID := liveV1.GetUID()
		Expect(originalUID).NotTo(BeEmpty())
		recorded := openchoreov1alpha1.AppliedKind{Group: group, Version: "v1", Kind: kind}
		Expect(fetchRelease(f.name).Status.AppliedKinds).To(ContainElement(recorded))

		if hold {
			By("holding the Widget so it stays on the plane after its deletion is accepted")
			// v2 stays served even if the spec fails after disabling v1.
			held := liveV1.DeepCopy()
			held.SetAPIVersion(group + "/v2")
			Expect(controllerutil.AddFinalizer(liveV1, widgetHold)).To(BeTrue())
			DeferCleanup(func() { removeWidgetHold(held) })
			Expect(k8sClient.Update(ctx, liveV1, client.FieldOwner("operator"))).To(Succeed())
		}

		currentCRD := &apiextensionsv1.CustomResourceDefinition{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(crd), currentCRD)).To(Succeed())
		for i := range currentCRD.Spec.Versions {
			if currentCRD.Spec.Versions[i].Name == "v1" {
				currentCRD.Spec.Versions[i].Served = false
			}
		}
		Expect(k8sClient.Update(ctx, currentCRD)).To(Succeed())

		By("confirming discovery no longer advertises v1 and still serves v2")
		Eventually(func() error {
			groupPath := fmt.Sprintf("/apis/%s", group)
			status, body, err := apiGet(groupPath)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				if status == http.StatusTooManyRequests {
					return fmt.Errorf("API server is initializing %s (HTTP 429): %s", groupPath, body)
				}
				return fmt.Errorf("GET %s returned HTTP %d: %s", groupPath, status, body)
			}
			var apiGroup metav1.APIGroup
			if err := json.Unmarshal([]byte(body), &apiGroup); err != nil {
				return fmt.Errorf("decode discovery response from %s: %w", groupPath, err)
			}
			advertised := make(map[string]bool, len(apiGroup.Versions))
			for _, version := range apiGroup.Versions {
				advertised[version.Version] = true
			}
			if advertised["v1"] {
				return fmt.Errorf("API group discovery still advertises v1: %v", apiGroup.Versions)
			}
			if !advertised["v2"] {
				return fmt.Errorf("API group discovery does not advertise v2: %v", apiGroup.Versions)
			}

			v1Path := fmt.Sprintf("/apis/%s/v1", group)
			status, body, err = apiGet(v1Path)
			if err != nil {
				return err
			}
			if status != http.StatusNotFound {
				return fmt.Errorf("GET unserved version endpoint %s returned HTTP %d: %s", v1Path, status, body)
			}

			v2Path := fmt.Sprintf("/apis/%s/v2", group)
			status, body, err = apiGet(v2Path)
			if err != nil {
				return err
			}
			if status != http.StatusOK {
				if status == http.StatusTooManyRequests {
					return fmt.Errorf("API server is initializing %s (HTTP 429): %s", v2Path, body)
				}
				return fmt.Errorf("GET %s returned HTTP %d: %s", v2Path, status, body)
			}
			var apiResources metav1.APIResourceList
			if err := json.Unmarshal([]byte(body), &apiResources); err != nil {
				return fmt.Errorf("decode discovery response from %s: %w", v2Path, err)
			}
			if apiResources.GroupVersion != group+"/v2" {
				return fmt.Errorf("v2 discovery returned groupVersion %q", apiResources.GroupVersion)
			}
			for _, resource := range apiResources.APIResources {
				if resource.Name == plural && resource.Kind == kind && resource.Namespaced {
					return nil
				}
			}
			return fmt.Errorf("v2 discovery does not advertise namespaced %s resource %q", kind, plural)
		}).WithTimeout(30 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())

		unservedPath := fmt.Sprintf("/apis/%s/v1/namespaces/%s/%s/%s", group, f.own, plural, resourceName)
		Eventually(func() error {
			status, body, err := apiGet(unservedPath)
			if err != nil {
				return err
			}
			if status == http.StatusNotFound {
				return nil
			}
			return fmt.Errorf("API server still responds HTTP %d for unserved v1 resource endpoint %s: %s", status, unservedPath, body)
		}).WithTimeout(30 * time.Second).WithPolling(200 * time.Millisecond).Should(Succeed())

		By("confirming v2 still serves the same resource UID")
		widgetV2 := &unstructured.Unstructured{}
		widgetV2.SetAPIVersion(group + "/v2")
		widgetV2.SetKind(kind)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(widget), widgetV2)).To(Succeed())
		Expect(widgetV2.GetUID()).To(Equal(originalUID))
		return versionTransition{releaseFixture: f, crd: crd, widget: widgetV2, recorded: recorded}
	}

	finishTransition := func(f versionTransition) {
		GinkgoHelper()
		var finalizationErr error
		releaseIsGone := func() bool {
			release := &openchoreov1alpha1.RenderedRelease{}
			err := k8sClient.Get(ctx, f.key(), release)
			if apierrors.IsNotFound(err) {
				return true
			}
			if err != nil {
				finalizationErr = err
			}
			return false
		}
		Eventually(func() bool {
			if releaseIsGone() {
				return true
			}
			_, finalizationErr = f.pass()
			return releaseIsGone()
		}).WithTimeout(30*time.Second).WithPolling(200*time.Millisecond).Should(BeTrue(), func() string {
			return fmt.Sprintf("RenderedRelease was not finalized; last pass returned: %v", finalizationErr)
		})

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(f.crd), &apiextensionsv1.CustomResourceDefinition{})).To(Succeed(),
			"the independent CRD must remain installed through the cleanup assertion")
		remainingV2 := &unstructured.Unstructured{}
		remainingV2.SetGroupVersionKind(f.widget.GroupVersionKind())
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(f.widget), remainingV2)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(),
			"resource with UID %s remains accessible through v2 after the RenderedRelease finalized; got %v",
			f.widget.GetUID(), err)
	}

	It("cleans up an applied resource after its API version is no longer served", func() {
		f := prepareTransition("cleanup-unserved-version", "renderedrelease-cleanup-regression.openchoreo.dev", false)
		By("finalizing the release while leaving the independent CRD installed")
		f.deleteRelease()
		finishTransition(f)
	})

	It("keeps tracking a terminating resource found through another API version until finalization completes", func() {
		f := prepareTransition("cleanup-held-version", "renderedrelease-cleanup-held.openchoreo.dev", true)

		By("dropping the Widget from the spec and letting ordinary cleanup request its deletion")
		f.render()
		f.mustPass()
		Expect(f.deletes()).To(HaveLen(1))
		held := f.live(f.widget)
		Expect(held).NotTo(BeNil())
		Expect(held.GetUID()).To(Equal(f.widget.GetUID()))
		Expect(held.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(held.GetFinalizers()).To(ContainElement(widgetHold))

		// Observe the next finalization pass before asserting on the saved inventory.
		// The first pass in deleteRelease only marks the release as finalizing.
		afterCleanup := fetchRelease(f.name)
		By("deleting the release while the Widget is still terminating")
		f.deleteRelease()
		Expect(f.deletes()).To(BeEmpty())
		result := f.mustPass()
		pending := &openchoreov1alpha1.RenderedRelease{}
		err := k8sClient.Get(ctx, f.key(), pending)
		Expect(client.IgnoreNotFound(err)).To(Succeed())
		Expect(f.deletes()).To(BeEmpty(), "the terminating Widget must not be deleted twice")
		held = f.live(f.widget)
		Expect(held).NotTo(BeNil())
		Expect(held.GetUID()).To(Equal(f.widget.GetUID()))
		Expect(held.GetDeletionTimestamp()).NotTo(BeNil())
		Expect(held.GetFinalizers()).To(ContainElement(widgetHold))
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(f.crd), &apiextensionsv1.CustomResourceDefinition{})).To(Succeed())
		Expect(apierrors.IsNotFound(err)).To(BeFalse(),
			"release disappeared while Widget %s was held, appliedKinds after ordinary cleanup: %v",
			f.widget.GetUID(), afterCleanup.Status.AppliedKinds)
		Expect(pending.DeletionTimestamp).NotTo(BeNil())
		Expect(pending.Finalizers).To(ContainElement(DataPlaneCleanupFinalizer))
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		Expect(afterCleanup.Status.Resources).To(BeEmpty())
		Expect(afterCleanup.Status.AppliedKinds).To(ContainElement(f.recorded))

		By("releasing the Widget hold and waiting for cleanup to finish")
		removeWidgetHold(f.widget)
		finishTransition(f)
	})
})
